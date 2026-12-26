// Package config reads settings from the environment. Values are checked at
// startup, so a mistake stops the process instead of being ignored.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"time"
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
}

const (
	SandboxBubblewrap = "bubblewrap"
	SandboxContainer  = "container"
)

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
