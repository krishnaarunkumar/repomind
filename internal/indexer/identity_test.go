package indexer_test

import (
	"context"
	"testing"

	"repomind/internal/domain"
	"repomind/internal/store/postgres"
)

// indexFiles indexes an ad-hoc repository and returns its symbols and edges.
func indexFiles(t *testing.T, files map[string]string) (*postgres.Store, domain.Repo, []domain.Symbol, []domain.Edge) {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	for rel, content := range files {
		writeFile(t, dir, rel, content)
	}
	store, svc := newHarness(t)
	repo, err := store.CreateRepo(ctx, postgres.DefaultWorkspace, domain.ProviderLocal, dir, "fixture")
	if err != nil {
		t.Fatalf("CreateRepo: %v", err)
	}
	summary := index(t, store, svc, &repo, domain.IndexFull)
	if summary.FilesFailed != 0 {
		t.Fatalf("files failed to parse: %+v", summary)
	}
	symbols, err := store.Symbols(ctx, repo.Revision.ID)
	if err != nil {
		t.Fatalf("SymbolsByRepo: %v", err)
	}
	edges, err := store.Edges(ctx, repo.Revision.ID)
	if err != nil {
		t.Fatalf("EdgesByRepo: %v", err)
	}
	return store, repo, symbols, edges
}

func countSymbols(symbols []domain.Symbol, qn string) int {
	n := 0
	for _, s := range symbols {
		if s.QualifiedName == qn {
			n++
		}
	}
	return n
}

func TestDuplicateDeclarationsKeepDistinctIdentity(t *testing.T) {
	const gomod = "module ex.com/d\n\ngo 1.22\n"
	tests := []struct {
		name  string
		files map[string]string
		qn    string
		want  int
	}{
		{"init on the same line of two files", map[string]string{
			"go.mod": gomod,
			"a.go":   "package d\n\nfunc init() {}\n",
			"b.go":   "package d\n\nfunc init() {}\n",
		}, "ex.com/d.init", 2},
		{"two init functions in one file", map[string]string{
			"go.mod": gomod,
			"a.go":   "package d\n\nfunc init() {}\n\nfunc init() {}\n",
		}, "ex.com/d.init", 2},
		{"build-tagged implementations", map[string]string{
			"go.mod":       gomod,
			"os_linux.go":  "package d\n\nfunc open() {}\n",
			"os_darwin.go": "package d\n\nfunc open() {}\n",
		}, "ex.com/d.open", 2},
		{"declarations sharing one line", map[string]string{
			"go.mod": gomod,
			"a.go":   "package d\n\nfunc init() {}; func init() {}\n",
		}, "ex.com/d.init", 2},
		{"conditionally redefined python function", map[string]string{
			"m.py": "try:\n    def f(): pass\nexcept Exception:\n    def f(): pass\n",
		}, "m.f", 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, _, symbols, _ := indexFiles(t, tt.files)
			if got := countSymbols(symbols, tt.qn); got != tt.want {
				t.Fatalf("got %d symbols named %s, want %d", got, tt.qn, tt.want)
			}
			keys := map[string]bool{}
			seen := map[[3]any]bool{}
			for _, s := range symbols {
				key := [3]any{s.File, string(s.Kind) + s.QualifiedName, s.Ordinal}
				if seen[key] {
					t.Fatalf("duplicate identity %v", key)
				}
				seen[key] = true
				if keys[s.Key] {
					t.Fatalf("duplicate public ID %s", s.Key)
				}
				keys[s.Key] = true
			}
		})
	}
}

// Calls must belong to the declaration that contains them, not to the last
// declaration that happens to share its name.
func TestCallsAttachToTheEnclosingDuplicate(t *testing.T) {
	_, _, symbols, edges := indexFiles(t, map[string]string{
		"go.mod": "module ex.com/d\n\ngo 1.22\n",
		"a.go":   "package d\n\nfunc first() {}\n\nfunc second() {}\n\nfunc init() { first() }\n\nfunc init() { second() }\n",
	})
	line := map[int64]int{}
	for _, s := range symbols {
		line[s.ID] = s.StartLine
	}
	got := map[string]int{}
	for _, e := range edges {
		if e.Kind == domain.RelationCalls && e.SrcSymbolID != nil {
			got[e.DstQN] = line[*e.SrcSymbolID]
		}
	}
	if got["ex.com/d.first"] != 7 || got["ex.com/d.second"] != 9 {
		t.Fatalf("calls attached to the wrong init: %v", got)
	}
}
