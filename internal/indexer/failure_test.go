package indexer_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"repomind/internal/domain"
	"repomind/internal/indexer"
	"repomind/internal/sandbox"
	"repomind/internal/store/postgres"
	"repomind/internal/testkit"
)

// fragile is a sandbox whose process dies on files named in kill.
type fragile struct {
	testkit.InProcess
	kill   string
	opened *int
}

type fragileSession struct {
	fragile
	dead bool
}

func (f fragile) Open(context.Context) (sandbox.Session, error) {
	*f.opened++
	return &fragileSession{fragile: f}, nil
}

func (s *fragileSession) Analyze(ctx context.Context, in domain.FileInput) (*domain.ParseResult, error) {
	if s.dead {
		return nil, fmt.Errorf("a dead session was used for %s", in.RelPath)
	}
	if strings.Contains(in.RelPath, s.kill) {
		s.dead = true
		return nil, fmt.Errorf("%w: killed", sandbox.ErrSession)
	}
	return s.InProcess.Analyze(ctx, in)
}

func TestFileThatKillsItsAnalyzerIsReportedAndSkipped(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	writeFile(t, dir, "a.py", "def a(): pass\n")
	writeFile(t, dir, "b_evil.py", "def b(): pass\n")
	writeFile(t, dir, "c.py", "def c(): pass\n")
	writeFile(t, dir, "huge.py", strings.Repeat("#", 200))
	store := testkit.Store(t)
	repo, err := store.CreateRepo(ctx, postgres.DefaultWorkspace, domain.ProviderLocal, dir, "fragile")
	if err != nil {
		t.Fatal(err)
	}
	opened := 0
	reg := testkit.Registry()
	svc := indexer.New(indexer.Options{
		Store: store, Registry: reg, Workers: 1, MaxFileBytes: 100,
		Sandbox: fragile{InProcess: testkit.InProcess{Registry: reg}, kill: "evil", opened: &opened},
	})
	summary := index(t, store, svc, &repo, domain.IndexIncremental)
	if summary.FilesFailed != 1 || summary.Symbols != 2 || opened != 2 {
		t.Fatalf("summary=%+v opened=%d", summary, opened)
	}
	diagnostics, err := store.Diagnostics(ctx, repo.Revision.ID)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, d := range diagnostics {
		got[d.File] = d.Code
	}
	if len(got) != 2 || got["b_evil.py"] != "parse_failed" || got["huge.py"] != "file_too_large" {
		t.Fatalf("diagnostics: %v", got)
	}
	// Failures are not cached, so the next run tries the file again.
	if again := index(t, store, svc, &repo, domain.IndexIncremental); again.FilesChanged != 1 || again.FilesSkipped != 2 {
		t.Fatalf("second run: %+v", again)
	}
}

// Source can hold bytes that PostgreSQL does not accept as text.
func TestUnstorableTextIsReplaced(t *testing.T) {
	_, _, symbols, _ := indexFiles(t, map[string]string{
		"m.py":   "def f():\n    \"nul \\x00 and lone surrogate \\ud800\"\n",
		"go.mod": "module ex.com/m\n",
		"a.go":   "package m\n\n// " + strings.Repeat("é", 400) + "\nfunc G() {}\n",
	})
	if len(symbols) != 2 {
		t.Fatalf("symbols: %+v", symbols)
	}
}
