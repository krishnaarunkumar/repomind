// Command repomind runs every part of RepoMind.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"repomind/internal/analyzer"
	"repomind/internal/analyzer/clang"
	goanalyzer "repomind/internal/analyzer/golang"
	"repomind/internal/analyzer/java"
	"repomind/internal/analyzer/javascript"
	pythonanalyzer "repomind/internal/analyzer/python"
	"repomind/internal/analyzer/rust"
	"repomind/internal/api"
	"repomind/internal/config"
	"repomind/internal/domain"
	"repomind/internal/embed"
	"repomind/internal/github"
	"repomind/internal/indexer"
	"repomind/internal/jobs"
	"repomind/internal/sandbox"
	"repomind/internal/service"
	"repomind/internal/store/postgres"
)

const usage = `RepoMind: codebase intelligence for AI coding agents

Usage:
  repomind migrate                    Create or update the database schema
  repomind serve [--with-worker]      Serve the API and dashboard
  repomind worker                     Run index jobs from the queue
  repomind index --repo PATH [--full] Index a local repository now
  repomind analyzer                   Serve isolated analyzers (analyzer container)
  repomind healthcheck URL|SOCKET     Exit with 0 when a service is healthy
  repomind version

Settings come from environment variables; see .env.example.
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	commands := map[string]func(context.Context, *slog.Logger, []string) error{
		"migrate": runMigrate, "serve": runServe, "worker": runWorker, "index": runIndex,
		"analyzer": runAnalyzer, "analyze": runAnalyze, "healthcheck": runHealthcheck,
	}
	name, args := os.Args[1], os.Args[2:]
	switch name {
	case "version", "--version", "-v":
		fmt.Println("repomind " + config.Version)
		return
	case "help", "--help", "-h":
		fmt.Print(usage)
		return
	}
	run, ok := commands[name]
	if !ok {
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n%s", name, usage)
		os.Exit(2)
	}
	if err := run(ctx, log, args); err != nil && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, "error:", err)
		stop()
		os.Exit(1)
	}
}

func newRegistry() *analyzer.Registry {
	return analyzer.NewRegistry(append(append(javascript.New(), clang.New()...), java.New(), rust.New(), goanalyzer.New(), pythonanalyzer.New())...)
}

func openStore(ctx context.Context) (config.Config, *postgres.Store, error) {
	cfg, err := config.Load()
	if err != nil {
		return cfg, nil, err
	}
	if err := cfg.RequireDatabase(); err != nil {
		return cfg, nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, cfg.StartupTimeout)
	defer cancel()
	store, err := postgres.Open(ctx, cfg.DatabaseURL)
	return cfg, store, err
}

// openReadyStore also requires the schema to match this build.
func openReadyStore(ctx context.Context) (config.Config, *postgres.Store, error) {
	cfg, store, err := openStore(ctx)
	if err != nil {
		return cfg, nil, err
	}
	if err := store.Ready(ctx); err != nil {
		store.Close()
		return cfg, nil, err
	}
	return cfg, store, nil
}

func runMigrate(ctx context.Context, log *slog.Logger, _ []string) error {
	_, store, err := openStore(ctx)
	if err != nil {
		return err
	}
	defer store.Close()
	if err := store.Migrate(ctx); err != nil {
		return err
	}
	log.Info("the database schema is up to date")
	return nil
}

func newWorker(ctx context.Context, cfg config.Config, store *postgres.Store, log *slog.Logger) (*jobs.Worker, error) {
	var box sandbox.Sandbox = sandbox.Bubblewrap{}
	if cfg.Sandbox == config.SandboxContainer {
		box = sandbox.Container{Socket: cfg.AnalyzerSocket}
	}
	if err := sandbox.Verify(ctx, box); err != nil {
		return nil, err
	}
	log.Info("analysis sandbox verified", "sandbox", box.Name())
	worker := jobs.NewWorker(store, indexer.New(indexer.Options{
		Store: store, Registry: newRegistry(), Sandbox: box,
		MaxFileBytes: cfg.MaxFileBytes, Workers: cfg.Workers, KeepRevisions: cfg.KeepRevisions,
	}), log)
	if cfg.GitHub != nil {
		worker.UseGitHub(newGitHub(cfg.GitHub), github.DefaultLimits(cfg.MaxFileBytes), cfg.DownloadDir)
	}
	if cfg.Embeddings != nil {
		worker.UseEmbeddings(newEmbeddings(cfg.Embeddings, store))
	}
	return worker, nil
}

func newEmbeddings(cfg *config.Embeddings, store *postgres.Store) *embed.Meter {
	return embed.NewMeter(embed.NewVoyage(cfg.Key, cfg.Model), store, cfg.MonthlyTokens)
}

func newGitHub(cfg *config.GitHub) *github.Client {
	return github.New(github.Config{AppID: cfg.AppID, ClientID: cfg.ClientID, ClientSecret: cfg.ClientSecret, Key: cfg.Key})
}

func runServe(ctx context.Context, log *slog.Logger, args []string) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	withWorker := fs.Bool("with-worker", false, "also run index jobs in this process")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, store, err := openReadyStore(ctx)
	if err != nil {
		return err
	}
	defer store.Close()
	ctx, cancel := context.WithCancel(ctx)
	var background sync.WaitGroup
	defer background.Wait()
	defer cancel()
	if *withWorker {
		worker, err := newWorker(ctx, cfg, store, log)
		if err != nil {
			return err
		}
		background.Go(func() { _ = worker.Run(ctx) })
	}
	svc := service.New(store, newRegistry(), cfg.LocalRoots)
	if cfg.Embeddings != nil {
		svc.EnableEmbeddings(newEmbeddings(cfg.Embeddings, store))
		log.Info("search by meaning can be turned on for a repository", "model", cfg.Embeddings.Model, "monthly_tokens", cfg.Embeddings.MonthlyTokens)
	}
	signIn := api.SignIn{PublicURL: cfg.PublicURL}
	if cfg.GitHub == nil {
		log.Warn("GitHub is not configured: there is no sign-in, and anyone who can reach this server can use it")
	} else {
		if err := svc.EnableGitHub(newGitHub(cfg.GitHub), cfg.GitHub.Key); err != nil {
			return err
		}
		signIn.WebhookSecret = cfg.GitHub.WebhookSecret
		log.Info("sign-in with GitHub is on", "address", cfg.PublicURL, "webhook", signIn.WebhookSecret != "")
	}
	return listen(ctx, log, cfg.Addr, api.New(svc, cfg.WebDir, config.Version, log, signIn).Router())
}

func runWorker(ctx context.Context, log *slog.Logger, _ []string) error {
	cfg, store, err := openReadyStore(ctx)
	if err != nil {
		return err
	}
	defer store.Close()
	worker, err := newWorker(ctx, cfg, store, log)
	if err != nil {
		return err
	}
	return worker.Run(ctx)
}

func listen(ctx context.Context, log *slog.Logger, addr string, handler http.Handler) error {
	srv := &http.Server{
		Addr: addr, Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second,
		WriteTimeout: 60 * time.Second, IdleTimeout: 120 * time.Second,
	}
	failed := make(chan error, 1)
	go func() { failed <- srv.ListenAndServe() }()
	log.Info("listening", "address", addr, "version", config.Version)
	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	log.Info("shutting down")
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return srv.Shutdown(shutdown)
}

func runIndex(ctx context.Context, log *slog.Logger, args []string) error {
	fs := flag.NewFlagSet("index", flag.ContinueOnError)
	path := fs.String("repo", "", "local Git repository")
	full := fs.Bool("full", false, "analyse every file again")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *path == "" {
		return errors.New("--repo is required")
	}
	abs, err := filepath.Abs(*path)
	if err != nil {
		return err
	}
	cfg, store, err := openReadyStore(ctx)
	if err != nil {
		return err
	}
	defer store.Close()
	worker, err := newWorker(ctx, cfg, store, log)
	if err != nil {
		return err
	}
	// Whoever runs this command chose the directory, so it is the allowed root.
	repo, err := service.New(store, newRegistry(), []string{abs}).AddLocalRepository(ctx, service.Owner(), abs)
	var known *service.Error
	if errors.As(err, &known) && known.Code == "repo_exists" {
		resolved, linkErr := filepath.EvalSymlinks(abs)
		if linkErr != nil {
			return linkErr
		}
		repo, err = store.FindRepo(ctx, postgres.DefaultWorkspace, domain.ProviderLocal, resolved)
	}
	if err != nil {
		return err
	}
	mode := domain.IndexIncremental
	if *full {
		mode = domain.IndexFull
	}
	summary, err := worker.RunNow(ctx, repo.ID, mode)
	if err != nil {
		return err
	}
	out := json.NewEncoder(os.Stdout)
	out.SetIndent("", "  ")
	return out.Encode(summary)
}

func runAnalyzer(ctx context.Context, log *slog.Logger, _ []string) error {
	socket := os.Getenv("REPOMIND_ANALYZER_SOCKET")
	if socket == "" {
		return errors.New("REPOMIND_ANALYZER_SOCKET is required")
	}
	log.Info("serving analyzers", "socket", socket)
	return sandbox.ListenAndServe(ctx, socket)
}

// runAnalyze is the process inside the sandbox. It is started by RepoMind, not
// by people, so it is left out of the usage text.
func runAnalyze(ctx context.Context, _ *slog.Logger, _ []string) error {
	return sandbox.Serve(ctx, newRegistry(), os.Stdin, os.Stdout)
}

// runHealthcheck lets containers check themselves without curl or a shell.
func runHealthcheck(ctx context.Context, _ *slog.Logger, args []string) error {
	if len(args) != 1 {
		return errors.New("give one URL or socket path")
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	if !strings.HasPrefix(args[0], "http://") {
		conn, err := (&net.Dialer{}).DialContext(ctx, "unix", args[0])
		if err != nil {
			return err
		}
		return conn.Close()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, args[0], nil)
	if err != nil {
		return err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 1<<16))
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("unhealthy: %s", res.Status)
	}
	return nil
}
