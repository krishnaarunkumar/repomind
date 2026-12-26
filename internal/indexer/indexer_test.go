package indexer_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"repomind/internal/domain"
	"repomind/internal/graph"
	"repomind/internal/indexer"
	"repomind/internal/search"
	"repomind/internal/store/postgres"
	"repomind/internal/testkit"
)

func writeFile(t *testing.T, root, rel, content string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", rel, err)
	}
}

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
}

func setupRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	writeFile(t, dir, "go.mod", "module example.com/sample\n\ngo 1.22\n")
	writeFile(t, dir, "pkg/lib/lib.go", `package lib

type Engine struct{}

func NewEngine() *Engine { return &Engine{} }

func (e *Engine) Run() string { return helper() }
`)
	writeFile(t, dir, "pkg/lib/extra.go", `package lib

func helper() string { return "ok" }

func (e *Engine) Stop() string { return helper() }

func Start() string {
	e := NewEngine()
	return e.Run()
}
`)
	writeFile(t, dir, "cmd/main.go", `package main

import "example.com/sample/pkg/lib"

func main() { lib.Start() }
`)
	writeFile(t, dir, "py/helpers.py", `def normalize(value):
    return value.strip()
`)
	writeFile(t, dir, "py/app.py", `from helpers import normalize

class Greeter:
    def greet(self):
        return normalize(self.name)

def run(g):
    return g.greet()
`)
	if err := os.MkdirAll(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatalf("mkdir .git: %v", err)
	}
	git(t, dir, "init", "-q")
	git(t, dir, "add", "-A")
	git(t, dir, "-c", "user.email=test@example.com", "-c", "user.name=Test", "commit", "-q", "-m", "init")
	return dir
}

func newHarness(t *testing.T) (*postgres.Store, *indexer.Service) {
	t.Helper()
	store := testkit.Store(t)
	return store, testkit.Indexer(store)
}

// index runs the indexer and returns the repository with its new revision.
func index(t *testing.T, store *postgres.Store, svc *indexer.Service, repo *domain.Repo, mode domain.IndexMode) domain.IndexSummary {
	t.Helper()
	ctx := context.Background()
	summary, err := svc.Index(ctx, *repo, mode, nil)
	if err != nil {
		t.Fatalf("index: %v", err)
	}
	if *repo, err = store.GetRepo(ctx, postgres.DefaultWorkspace, repo.ID); err != nil {
		t.Fatalf("reload repository: %v", err)
	}
	if repo.Revision == nil || repo.Revision.ID != summary.RevisionID {
		t.Fatalf("the new revision is not current: %+v", repo)
	}
	return summary
}

func findSymbol(symbols []domain.Symbol, qn string) (domain.Symbol, bool) {
	for _, s := range symbols {
		if s.QualifiedName == qn {
			return s, true
		}
	}
	return domain.Symbol{}, false
}

func TestIndexResolveImpactSearchAndIncremental(t *testing.T) {
	ctx := context.Background()
	dir := setupRepo(t)
	store, svc := newHarness(t)
	repo, err := store.CreateRepo(ctx, postgres.DefaultWorkspace, domain.ProviderLocal, dir, "sample")
	if err != nil {
		t.Fatalf("CreateRepo: %v", err)
	}

	summary := index(t, store, svc, &repo, domain.IndexFull)
	if summary.FilesFailed != 0 || summary.FilesTotal != 5 || summary.FilesChanged != 5 {
		t.Fatalf("unexpected full index summary: %+v", summary)
	}
	if summary.Symbols == 0 || summary.ConfirmedEdges == 0 {
		t.Fatalf("expected symbols and confirmed edges: %+v", summary)
	}
	if summary.Commit == "" {
		t.Fatalf("expected git commit in summary")
	}

	symbols, err := store.Symbols(ctx, repo.Revision.ID)
	if err != nil {
		t.Fatalf("SymbolsByRepo: %v", err)
	}
	engine, ok := findSymbol(symbols, "example.com/sample/pkg/lib.Engine")
	if !ok {
		t.Fatalf("missing Engine symbol")
	}
	stop, ok := findSymbol(symbols, "example.com/sample/pkg/lib.Engine.Stop")
	if !ok || stop.ParentSymbolID == nil || *stop.ParentSymbolID != engine.ID {
		t.Fatalf("method Stop should be linked to Engine across files: %+v", stop)
	}
	greeter, ok := findSymbol(symbols, "py.app.Greeter")
	if !ok {
		t.Fatalf("missing Greeter class")
	}
	greet, ok := findSymbol(symbols, "py.app.Greeter.greet")
	if !ok || greet.ParentSymbolID == nil || *greet.ParentSymbolID != greeter.ID {
		t.Fatalf("Greeter.greet should be linked to Greeter: %+v", greet)
	}

	edges, err := store.Edges(ctx, repo.Revision.ID)
	if err != nil {
		t.Fatalf("EdgesByRepo: %v", err)
	}
	var sawMainToStart, sawPyNormalize, sawImportEdge bool
	start, _ := findSymbol(symbols, "example.com/sample/pkg/lib.Start")
	mainSym, _ := findSymbol(symbols, "example.com/sample/cmd.main")
	normalizeSym, _ := findSymbol(symbols, "py.helpers.normalize")
	for _, e := range edges {
		if e.Kind == domain.RelationImports && e.DstExternal != nil && *e.DstExternal == "example.com/sample/pkg/lib" {
			sawImportEdge = true
		}
		if e.Kind != domain.RelationCalls || e.SrcSymbolID == nil || e.DstSymbolID == nil {
			continue
		}
		if *e.SrcSymbolID == mainSym.ID && *e.DstSymbolID == start.ID && e.Confidence == domain.ConfidenceConfirmed {
			sawMainToStart = true
		}
		if *e.DstSymbolID == normalizeSym.ID && e.Confidence == domain.ConfidenceConfirmed {
			sawPyNormalize = true
		}
	}
	if !sawMainToStart || !sawPyNormalize || !sawImportEdge {
		t.Fatalf("missing expected edges: main->Start=%v, python normalize=%v, import=%v", sawMainToStart, sawPyNormalize, sawImportEdge)
	}

	g := graph.Build(symbols, edges)
	report, err := g.Impact(ctx, start.ID, "downstream", 5, 100)
	if err != nil {
		t.Fatalf("Impact: %v", err)
	}
	foundMain := false
	for _, item := range report.Direct {
		if item.Symbol.ID == mainSym.ID {
			foundMain = true
		}
	}
	if !foundMain {
		t.Fatalf("expected main.main in direct callers of Start: %+v", report.Direct)
	}
	helper, _ := findSymbol(symbols, "example.com/sample/pkg/lib.helper")
	helperImpact, err := g.Impact(ctx, helper.ID, "downstream", 5, 100)
	if err != nil {
		t.Fatalf("Impact helper: %v", err)
	}
	if len(helperImpact.Direct) < 2 {
		t.Fatalf("expected Run and Stop as direct callers of helper, got %+v", helperImpact.Direct)
	}

	searcher := search.New(store)
	results, err := searcher.Search(ctx, repo.Revision.ID, "normalize", 10)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(results) == 0 || results[0].Symbol.QualifiedName != "py.helpers.normalize" {
		t.Fatalf("search did not rank normalize first: %+v", results)
	}
	if results[0].MatchReason == "" || results[0].Snippet == "" {
		t.Fatalf("search result missing reason/snippet: %+v", results[0])
	}

	// No-op incremental run skips parsing and resolution.
	noop := index(t, store, svc, &repo, domain.IndexIncremental)
	if noop.FilesChanged != 0 || noop.FilesSkipped != 5 || noop.FilesFailed != 0 {
		t.Fatalf("unexpected noop summary: %+v", noop)
	}
	if noop.Edges != summary.Edges {
		t.Fatalf("noop run should preserve edges: before=%d after=%d", summary.Edges, noop.Edges)
	}
	if noop.UnresolvedCalls != summary.UnresolvedCalls || noop.ExternalCalls != summary.ExternalCalls {
		t.Fatalf("noop run should report the same call outcomes: before=%+v after=%+v", summary, noop)
	}

	// Editing a Go file also reads the files again that see its declarations: its
	// package and the packages that import it.
	writeFile(t, dir, "pkg/lib/extra.go", `package lib

func helper() string { return "ok" }

func (e *Engine) Stop() string { return helper() }

func Added() int { return 1 }

func Start() string {
	e := NewEngine()
	return e.Run()
}
`)
	edited := index(t, store, svc, &repo, domain.IndexIncremental)
	if edited.FilesChanged != 3 || edited.FilesSkipped != 2 || edited.FilesFailed != 0 {
		t.Fatalf("unexpected incremental summary: %+v", edited)
	}
	symbols, _ = store.Symbols(ctx, repo.Revision.ID)
	if _, ok := findSymbol(symbols, "example.com/sample/pkg/lib.Added"); !ok {
		t.Fatalf("new function Added missing after incremental index")
	}
	stop, _ = findSymbol(symbols, "example.com/sample/pkg/lib.Engine.Stop")
	moved, _ := findSymbol(symbols, "example.com/sample/pkg/lib.Engine")
	if moved.Key != engine.Key {
		t.Fatalf("the public ID of an unchanged symbol changed: %s, %s", engine.Key, moved.Key)
	}
	if stop.ParentSymbolID == nil || *stop.ParentSymbolID != moved.ID {
		t.Fatalf("Stop parent link lost after incremental update")
	}

	// Deleting a file removes its records and stale edges.
	if err := os.Remove(filepath.Join(dir, "py", "helpers.py")); err != nil {
		t.Fatalf("remove helpers.py: %v", err)
	}
	removed := index(t, store, svc, &repo, domain.IndexIncremental)
	if removed.FilesRemoved != 1 || removed.FilesChanged != 0 || removed.FilesFailed != 0 {
		t.Fatalf("unexpected delete summary: %+v", removed)
	}
	symbols, _ = store.Symbols(ctx, repo.Revision.ID)
	if _, ok := findSymbol(symbols, "py.helpers.normalize"); ok {
		t.Fatalf("deleted file's symbol still present")
	}
	results, err = searcher.Search(ctx, repo.Revision.ID, "normalize", 10)
	if err != nil {
		t.Fatalf("Search after delete: %v", err)
	}
	for _, r := range results {
		if strings.HasPrefix(r.Symbol.QualifiedName, "py.helpers.") {
			t.Fatalf("deleted symbol still searchable: %+v", r)
		}
	}

	// A broken file is recorded as a parse failure without aborting the run.
	writeFile(t, dir, "pkg/lib/broken.go", "package lib\nfunc (")
	broken := index(t, store, svc, &repo, domain.IndexIncremental)
	if broken.FilesFailed != 1 || broken.FilesChanged != 4 {
		t.Fatalf("expected one failed file, got %+v", broken)
	}
}
