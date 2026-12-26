package indexer_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"repomind/internal/domain"
	"repomind/internal/graph"
)

func impactOf(t *testing.T, files map[string]string, qn, direction string) domain.ImpactReport {
	t.Helper()
	ctx := context.Background()
	store, repo, symbols, edges := indexFiles(t, files)
	calls, err := store.UnresolvedCalls(ctx, repo.Revision.ID)
	if err != nil {
		t.Fatalf("UnresolvedCalls: %v", err)
	}
	target, ok := findSymbol(symbols, qn)
	if !ok {
		t.Fatalf("missing symbol %s", qn)
	}
	report, err := graph.Build(symbols, edges).WithCallSites(calls, 0).Impact(ctx, target.ID, direction, 5, 100)
	if err != nil {
		t.Fatalf("Impact: %v", err)
	}
	if len(report.Limitations) == 0 {
		t.Fatal("a report must always state what the analysis cannot see")
	}
	return report
}

func sites(calls []domain.ImpactCallSite) string {
	var out []string
	for _, c := range calls {
		out = append(out, fmt.Sprintf("%s:%d %s", c.File, c.Line, c.Callee))
	}
	return strings.Join(out, ", ")
}

// The audit found that this reported zero callers and no warning, although
// both a constructed instance and super() call Database.save.
func TestImpactFindsInstanceAndSuperCallers(t *testing.T) {
	report := impactOf(t, map[string]string{"app.py": `class Database:
    def save(self): pass
class Service(Database):
    def save(self):
        super().save()
    def run(self):
        other = Database()
        other.save()
`}, "app.Database.save", "downstream")
	got := map[string]bool{}
	for _, item := range report.Direct {
		got[item.Symbol.QualifiedName] = true
	}
	if !got["app.Service.save"] || !got["app.Service.run"] || report.Outcome != domain.ImpactFound {
		t.Fatalf("missing direct callers: outcome=%s direct=%v", report.Outcome, got)
	}
}

func TestImpactReportsCallsThatMayReachTheTarget(t *testing.T) {
	report := impactOf(t, map[string]string{"app.py": `class Database:
    def save(self): pass
class Cache:
    def save(self): pass
def run(thing):
    thing.save()
`}, "app.Database.save", "downstream")
	if report.Outcome != domain.ImpactPossible || report.UnresolvedTotal != 1 {
		t.Fatalf("outcome=%s unresolved=%d", report.Outcome, report.UnresolvedTotal)
	}
	call := report.UnresolvedCalls[0]
	if call.Line != 6 || call.Reason != "unknown_receiver_type" || call.Caller == nil || call.Caller.QualifiedName != "app.run" ||
		call.MayCall == nil || call.MayCall.QualifiedName != "app.Database.save" {
		t.Fatalf("unresolved call lacks evidence: %+v", call)
	}
}

func TestImpactReportsInterfaceDispatch(t *testing.T) {
	report := impactOf(t, map[string]string{
		"go.mod": "module ex.com/i\n\ngo 1.22\n",
		"a.go": `package i

type Saver interface{ Save() }

type A struct{}

func (A) Save() {}

type B struct{}

func (B) Save() {}

func run(s Saver) { s.Save() }
`}, "ex.com/i.A.Save", "downstream")
	if report.Outcome != domain.ImpactPossible || len(report.ProbablePaths) != 1 || report.ProbablePaths[0].Reason != "implementing_method" {
		t.Fatalf("outcome=%s probable=%+v", report.Outcome, report.ProbablePaths)
	}
}

func TestImpactReportsFileScopeCallers(t *testing.T) {
	report := impactOf(t, map[string]string{"app.py": `def setup(): pass
def main(): setup()
main()
`}, "app.setup", "downstream")
	if sites(report.FileScopeCallers) != "app.py:3 main" || report.FileScopeCallers[0].Confidence != domain.ConfidenceConfirmed {
		t.Fatalf("file scope callers: %+v", report.FileScopeCallers)
	}
	direct := impactOf(t, map[string]string{"app.py": "def main(): pass\nmain()\n"}, "app.main", "downstream")
	if direct.Outcome != domain.ImpactFound {
		t.Fatalf("a file-scope call is an impact, got %s", direct.Outcome)
	}
}

func TestImpactWithoutCallersIsNotPresentedAsSafe(t *testing.T) {
	report := impactOf(t, map[string]string{
		"go.mod": "module ex.com/h\n\ngo 1.22\n",
		"a.go":   "package h\n\nfunc handler() {}\n\nfunc routes(add func(func())) { add(handler) }\n",
	}, "ex.com/h.handler", "downstream")
	if report.Outcome != domain.ImpactNoneFound {
		t.Fatalf("outcome=%s", report.Outcome)
	}
	if text := strings.Join(report.Limitations, " "); !strings.Contains(text, "callbacks") || !strings.Contains(text, "not proof") {
		t.Fatalf("limitations do not explain the empty result: %s", text)
	}
}

func TestImpactUpstreamReportsUnresolvedDependencies(t *testing.T) {
	report := impactOf(t, map[string]string{"app.py": `def run(callback):
    callback()
    len([])
`}, "app.run", "upstream")
	if sites(report.UnresolvedCalls) != "app.py:2 callback" {
		t.Fatalf("unresolved=%s", sites(report.UnresolvedCalls))
	}
}
