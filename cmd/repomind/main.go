package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"repomind/internal/analyzer"
	goanalyzer "repomind/internal/analyzer/golang"
	pythonanalyzer "repomind/internal/analyzer/python"
	"repomind/internal/api"
	"repomind/internal/config"
	"repomind/internal/domain"
	"repomind/internal/indexer"
	"repomind/internal/jobs"
	"repomind/internal/search"
	"repomind/internal/store/sqlite"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "serve":
		err = runServe(os.Args[2:])
	case "index":
		err = runIndex(os.Args[2:])
	case "version", "--version", "-v":
		fmt.Printf("repomind %s\n", config.Default().Version)
		return
	case "help", "--help", "-h":
		usage()
		return
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", os.Args[1])
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, `RepoMind — local read-only codebase intelligence

Usage:
  repomind serve [--addr :8080] [--db repomind.db] [--web web/dist]
  repomind index --repo PATH [--db repomind.db] [--full]
  repomind version`)
}

func newRegistry() *analyzer.Registry {
	return analyzer.NewRegistry(goanalyzer.New(), pythonanalyzer.New())
}

func runServe(args []string) error {
	cfg := config.Default()
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	fs.StringVar(&cfg.Addr, "addr", cfg.Addr, "HTTP listen address")
	fs.StringVar(&cfg.DBPath, "db", cfg.DBPath, "SQLite database path")
	fs.StringVar(&cfg.WebDir, "web", cfg.WebDir, "Built dashboard directory")
	fs.Int64Var(&cfg.MaxFileBytes, "max-file-bytes", cfg.MaxFileBytes, "Maximum source file size to index")
	fs.IntVar(&cfg.Workers, "workers", cfg.Workers, "Concurrent file parser workers")
	if err := fs.Parse(args); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	store, err := sqlite.Open(ctx, cfg.DBPath)
	if err != nil {
		return fmt.Errorf("open store: %w", err)
	}
	defer store.Close()
	if err := store.ResetInterruptedJobs(ctx); err != nil {
		return fmt.Errorf("recover jobs: %w", err)
	}
	ix := indexer.New(indexer.Options{
		Store: store, Registry: newRegistry(), MaxFileBytes: cfg.MaxFileBytes, Workers: cfg.Workers,
	})
	runner := jobs.New(store, ix)
	defer runner.Close()
	server := api.New(store, runner, search.New(store), cfg.WebDir, cfg.Version)
	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           server.Router(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	errCh := make(chan error, 1)
	go func() {
		log.Printf("RepoMind %s listening on %s (db: %s)", cfg.Version, cfg.Addr, cfg.DBPath)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()
	select {
	case err := <-errCh:
		if err != nil {
			return err
		}
	case <-ctx.Done():
		log.Println("shutting down RepoMind")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}
	return nil
}

func runIndex(args []string) error {
	cfg := config.Default()
	fs := flag.NewFlagSet("index", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	var repoPath string
	var full bool
	fs.StringVar(&repoPath, "repo", "", "Local Git repository path")
	fs.StringVar(&cfg.DBPath, "db", cfg.DBPath, "SQLite database path")
	fs.BoolVar(&full, "full", false, "Reparse every file")
	fs.Int64Var(&cfg.MaxFileBytes, "max-file-bytes", cfg.MaxFileBytes, "Maximum source file size to index")
	fs.IntVar(&cfg.Workers, "workers", cfg.Workers, "Concurrent file parser workers")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if repoPath == "" {
		return errors.New("--repo is required")
	}
	abs, err := filepath.Abs(repoPath)
	if err != nil {
		return err
	}
	info, err := os.Stat(abs)
	if err != nil || !info.IsDir() {
		return errors.New("repository path must be an existing directory")
	}
	if _, err := os.Stat(filepath.Join(abs, ".git")); err != nil {
		return errors.New("repository path must be a local Git repository")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	store, err := sqlite.Open(ctx, cfg.DBPath)
	if err != nil {
		return err
	}
	defer store.Close()
	repo, err := findOrCreateRepo(ctx, store, abs)
	if err != nil {
		return err
	}
	mode := domain.IndexIncremental
	if full {
		mode = domain.IndexFull
	}
	job, err := store.CreateJob(ctx, repo.ID, mode)
	if err != nil {
		return err
	}
	_ = store.StartJob(ctx, job.ID, 0)
	ix := indexer.New(indexer.Options{
		Store: store, Registry: newRegistry(), MaxFileBytes: cfg.MaxFileBytes, Workers: cfg.Workers,
	})
	last := time.Time{}
	summary, indexErr := ix.Index(ctx, repo, mode, func(phase string, done, total, changed int) {
		if phase != "done" && time.Since(last) < 120*time.Millisecond {
			return
		}
		last = time.Now()
		_ = store.UpdateJobProgress(context.Background(), job.ID, phase, done, total, changed)
	})
	if indexErr != nil {
		_ = store.FinishJob(context.Background(), job.ID, "failed", indexErr.Error())
		return indexErr
	}
	_ = store.FinishJob(context.Background(), job.ID, "succeeded", "")
	summary.JobID = job.ID
	out, _ := json.MarshalIndent(summary, "", "  ")
	fmt.Println(string(out))
	return nil
}

func findOrCreateRepo(ctx context.Context, store *sqlite.Store, abs string) (domain.Repo, error) {
	repos, err := store.ListRepos(ctx)
	if err != nil {
		return domain.Repo{}, err
	}
	for _, r := range repos {
		if r.Path == abs {
			return r, nil
		}
	}
	return store.CreateRepo(ctx, abs, filepath.Base(abs))
}
