// Package testkit sets up PostgreSQL and analyzers for tests.
package testkit

import (
	"context"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"crypto/rand"

	"github.com/jackc/pgx/v5"

	"repomind/internal/analyzer"
	"repomind/internal/analyzer/clang"
	"repomind/internal/analyzer/golang"
	"repomind/internal/analyzer/java"
	"repomind/internal/analyzer/javascript"
	"repomind/internal/analyzer/python"
	"repomind/internal/analyzer/rust"
	"repomind/internal/domain"
	"repomind/internal/indexer"
	"repomind/internal/jobs"
	"repomind/internal/sandbox"
	"repomind/internal/store/postgres"
)

// Store returns a migrated store in a schema of its own, removed afterwards.
// Tests fail rather than skip without a database, so a run that covered
// nothing cannot look like a success.
func Store(t *testing.T) *postgres.Store {
	t.Helper()
	base := os.Getenv("REPOMIND_TEST_DATABASE_URL")
	if base == "" {
		if testing.Short() {
			t.Skip("needs PostgreSQL")
		}
		t.Fatal("REPOMIND_TEST_DATABASE_URL is not set; see \"Running the tests\" in README.md, or use -short")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	schema := "test_" + strings.ToLower(rand.Text())
	exec := func(sql string) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		conn, err := pgx.Connect(ctx, base)
		if err != nil {
			t.Fatalf("connect to the test database: %v", err)
		}
		defer conn.Close(ctx)
		if _, err := conn.Exec(ctx, sql); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	// The extension is shared by the database, so it stays out of the
	// per-test schema.
	exec(`SELECT pg_advisory_lock(7266022); CREATE EXTENSION IF NOT EXISTS vector SCHEMA public; CREATE SCHEMA ` + schema)
	t.Cleanup(func() { exec(`DROP SCHEMA ` + schema + ` CASCADE`) })
	u, err := url.Parse(base)
	if err != nil {
		t.Fatal("REPOMIND_TEST_DATABASE_URL is not a URL")
	}
	q := u.Query()
	q.Set("search_path", schema+",public")
	q.Set("pool_max_conns", "8")
	u.RawQuery = q.Encode()
	store, err := postgres.Open(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return store
}

// Registry has every analyzer. Tests use the programs from the source tree.
func Registry() *analyzer.Registry {
	if os.Getenv("REPOMIND_ANALYZERS_DIR") == "" {
		_, file, _, _ := runtime.Caller(0)
		_ = os.Setenv("REPOMIND_ANALYZERS_DIR", filepath.Join(filepath.Dir(file), "../../analyzers"))
	}
	return analyzer.NewRegistry(append(append(javascript.New(), clang.New()...), java.New(), rust.New(), golang.New(), python.New())...)
}

// InProcess runs analyzers without isolation. It exists only for tests, which
// analyse their own fixtures; no setting can select it.
type InProcess struct{ Registry *analyzer.Registry }

func (InProcess) Name() string { return "none (tests only)" }

func (p InProcess) Open(context.Context) (sandbox.Session, error) { return p, nil }

func (p InProcess) Analyze(ctx context.Context, in domain.FileInput) (*domain.ParseResult, error) {
	return p.Registry.Analyze(ctx, in)
}

func (InProcess) Close() error { return nil }

func Indexer(store *postgres.Store) *indexer.Service {
	reg := Registry()
	return indexer.New(indexer.Options{Store: store, Registry: reg, Sandbox: InProcess{reg}, Workers: 2})
}

func Worker(store *postgres.Store) *jobs.Worker {
	return jobs.NewWorker(store, Indexer(store), slog.New(slog.DiscardHandler))
}
