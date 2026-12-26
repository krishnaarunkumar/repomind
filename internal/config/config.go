// Package config reads settings from the environment. Values are checked at
// startup, so a mistake stops the process instead of being ignored.
package config

import (
	"crypto/rsa"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"repomind/internal/github"
)

const Version = "0.2.0"

type Config struct {
	// DatabaseURL may be empty, in which case PGHOST and the other standard
	// PostgreSQL variables apply.
	DatabaseURL    string
	Addr           string
	WebDir         string
	LocalRoots     []string
	Sandbox        string
	AnalyzerSocket string
	MaxFileBytes   int64
	Workers        int
	KeepRevisions  int
	StartupTimeout time.Duration
	// DownloadDir receives source code from GitHub during a job.
	DownloadDir string
	// PublicURL is the address people open in the browser.
	PublicURL string
	// GitHub is nil when no GitHub App is configured. There is no sign-in then.
	GitHub *GitHub
	// Embeddings is nil without a key. No code leaves the server then.
	Embeddings *Embeddings
}

type Embeddings struct {
	Key, Model    string
	MonthlyTokens int
}

type GitHub struct {
	AppID, ClientID, ClientSecret string
	Key                           *rsa.PrivateKey
	WebhookSecret                 string
}

const (
	SandboxBubblewrap = "bubblewrap"
	SandboxContainer  = "container"
)

var embeddingModel = regexp.MustCompile(`^voyage-[a-z0-9.-]{1,40}$`)

func Load() (Config, error) {
	var problems []error
	number := func(key string, fallback, low, high int) int {
		raw := os.Getenv(key)
		if raw == "" {
			return fallback
		}
		n, err := strconv.Atoi(raw)
		if err != nil || n < low || n > high {
			problems = append(problems, fmt.Errorf("%s must be a whole number from %d to %d", key, low, high))
			return fallback
		}
		return n
	}
	cfg := Config{
		DatabaseURL:    os.Getenv("REPOMIND_DATABASE_URL"),
		Addr:           env("REPOMIND_ADDR", "127.0.0.1:8080"),
		WebDir:         env("REPOMIND_WEB_DIR", filepath.Join("web", "dist")),
		Sandbox:        env("REPOMIND_SANDBOX", SandboxBubblewrap),
		AnalyzerSocket: os.Getenv("REPOMIND_ANALYZER_SOCKET"),
		MaxFileBytes:   int64(number("REPOMIND_MAX_FILE_BYTES", 2<<20, 1, 16<<20)),
		Workers:        number("REPOMIND_WORKERS", 4, 1, 16),
		KeepRevisions:  number("REPOMIND_KEEP_REVISIONS", 5, 1, 100),
		StartupTimeout: time.Duration(number("REPOMIND_STARTUP_TIMEOUT_SECONDS", 30, 1, 600)) * time.Second,
	}
	// The separator is the platform's own: a colon, or a semicolon on Windows.
	for _, root := range filepath.SplitList(os.Getenv("REPOMIND_LOCAL_ROOTS")) {
		if root == "" {
			continue
		}
		abs, err := filepath.Abs(root)
		if err != nil {
			problems = append(problems, fmt.Errorf("REPOMIND_LOCAL_ROOTS: %w", err))
			continue
		}
		cfg.LocalRoots = append(cfg.LocalRoots, abs)
	}
	cfg.DownloadDir = env("REPOMIND_DOWNLOAD_DIR", os.TempDir())
	cfg.PublicURL = strings.TrimSuffix(env("REPOMIND_PUBLIC_URL", "http://localhost:8080"), "/")
	if u, err := url.Parse(cfg.PublicURL); err != nil || u.Host == "" || u.Path != "" || (u.Scheme != "http" && u.Scheme != "https") {
		problems = append(problems, errors.New("REPOMIND_PUBLIC_URL must be an address such as http://localhost:8080, without a path"))
	}
	var err error
	if cfg.GitHub, err = loadGitHub(); err != nil {
		problems = append(problems, err)
	}
	monthly := number("REPOMIND_EMBEDDING_MONTHLY_TOKENS", 10_000_000, 1000, 2_000_000_000)
	if key := os.Getenv("REPOMIND_VOYAGE_API_KEY"); key != "" {
		cfg.Embeddings = &Embeddings{Key: key, Model: env("REPOMIND_EMBEDDING_MODEL", "voyage-code-4"), MonthlyTokens: monthly}
		if !embeddingModel.MatchString(cfg.Embeddings.Model) {
			problems = append(problems, errors.New("REPOMIND_EMBEDDING_MODEL must be the name of a Voyage model, such as voyage-code-4"))
		}
	}
	switch cfg.Sandbox {
	case SandboxBubblewrap:
	case SandboxContainer:
		if cfg.AnalyzerSocket == "" {
			problems = append(problems, errors.New("REPOMIND_ANALYZER_SOCKET is required when REPOMIND_SANDBOX is container"))
		}
	default:
		problems = append(problems, fmt.Errorf("REPOMIND_SANDBOX must be %s or %s; analysis never runs without a sandbox", SandboxBubblewrap, SandboxContainer))
	}
	return cfg, errors.Join(problems...)
}

// loadGitHub needs all of the settings or none. A server that was meant to have
// sign-in must not start without it because of one missing value.
func loadGitHub() (*GitHub, error) {
	g := &GitHub{
		AppID: os.Getenv("REPOMIND_GITHUB_APP_ID"), ClientID: os.Getenv("REPOMIND_GITHUB_CLIENT_ID"),
		ClientSecret: os.Getenv("REPOMIND_GITHUB_CLIENT_SECRET"), WebhookSecret: os.Getenv("REPOMIND_GITHUB_WEBHOOK_SECRET"),
	}
	keyFile := os.Getenv("REPOMIND_GITHUB_PRIVATE_KEY_FILE")
	if g.AppID == "" && g.ClientID == "" && g.ClientSecret == "" && keyFile == "" && g.WebhookSecret == "" {
		return nil, nil
	}
	if g.AppID == "" || g.ClientID == "" || g.ClientSecret == "" || keyFile == "" {
		return nil, errors.New("GitHub needs REPOMIND_GITHUB_APP_ID, REPOMIND_GITHUB_CLIENT_ID, REPOMIND_GITHUB_CLIENT_SECRET and REPOMIND_GITHUB_PRIVATE_KEY_FILE; set all of them or none")
	}
	key, err := github.ReadKey(keyFile)
	if err != nil {
		return nil, fmt.Errorf("REPOMIND_GITHUB_PRIVATE_KEY_FILE: %w", err)
	}
	g.Key = key
	return g, nil
}

// RequireDatabase reports a missing database setting before a connection
// attempt would fail with something less clear.
func (c Config) RequireDatabase() error {
	if c.DatabaseURL == "" && os.Getenv("PGHOST") == "" {
		return errors.New("set REPOMIND_DATABASE_URL, or PGHOST and the other PG* variables")
	}
	return nil
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
