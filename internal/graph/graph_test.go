package graph

import (
	"context"
	"strconv"
	"testing"

	"repomind/internal/domain"
)

func ids(v int64) *int64 { return &v }

func testSymbol(id int64, qn, file string, line int) domain.Symbol {
	return domain.Symbol{ID: id, Key: strconv.FormatInt(id, 10), Kind: domain.KindFunction, Name: qn, QualifiedName: qn, File: file, StartLine: line, EndLine: line + 1}
}

func testCall(src, dst int64, conf domain.Confidence, reason string) domain.Edge {
	return domain.Edge{
		SrcSymbolID: ids(src), DstSymbolID: ids(dst),
		Kind: domain.RelationCalls, Confidence: conf, Reason: reason, FileID: src, Line: 1,
	}
}

func testGraph() *Graph {
	symbols := []domain.Symbol{
		testSymbol(1, "target", "a.go", 1),
		testSymbol(2, "callerB", "b.go", 10),
		testSymbol(3, "callerA", "a.go", 20),
		testSymbol(4, "transitive", "c.go", 5),
		testSymbol(5, "probableCaller", "d.go", 5),
	}
	edges := []domain.Edge{
		testCall(2, 1, domain.ConfidenceConfirmed, "same_package"),
		testCall(3, 1, domain.ConfidenceConfirmed, "same_package"),
		testCall(4, 3, domain.ConfidenceConfirmed, "same_package"),
		testCall(5, 4, domain.ConfidenceProbable, "unique_name_match"),
	}
	return Build(symbols, edges)
}

func TestImpactDownstreamConfirmedAndUncertain(t *testing.T) {
	g := testGraph()
	report, err := g.Impact(context.Background(), 1, "downstream", 5, 100)
	if err != nil {
		t.Fatalf("Impact: %v", err)
	}
	if len(report.Direct) != 2 {
		t.Fatalf("expected 2 direct callers, got %d: %+v", len(report.Direct), report.Direct)
	}
	if report.Direct[0].Symbol.ID != 3 || report.Direct[1].Symbol.ID != 2 {
		t.Fatalf("direct callers not sorted by (file, line): %+v", report.Direct)
	}
	if len(report.Transitive) != 1 || report.Transitive[0].Symbol.ID != 4 || report.Transitive[0].Distance != 2 {
		t.Fatalf("unexpected transitive: %+v", report.Transitive)
	}
	if len(report.ProbablePaths) != 1 || report.ProbablePaths[0].Symbol.ID != 5 {
		t.Fatalf("expected probable path to node 5, got %+v", report.ProbablePaths)
	}
	path := report.Transitive[0].Path
	if len(path) != 3 || path[0].SymbolID != "1" || path[1].SymbolID != "3" || path[2].SymbolID != "4" {
		t.Fatalf("expected shortest path target -> callerA -> transitive: %+v", path)
	}
	if report.Target.SymbolID != "1" {
		t.Fatalf("unexpected target: %+v", report.Target)
	}
}

func TestImpactDepthLimitAndTruncation(t *testing.T) {
	g := testGraph()
	shallow, err := g.Impact(context.Background(), 1, "downstream", 1, 100)
	if err != nil {
		t.Fatalf("Impact: %v", err)
	}
	if len(shallow.Transitive) != 0 {
		t.Fatalf("depth 1 should not include transitive callers: %+v", shallow.Transitive)
	}
	trunc, err := g.Impact(context.Background(), 1, "downstream", 5, 1)
	if err != nil {
		t.Fatalf("Impact: %v", err)
	}
	if !trunc.Truncated {
		t.Fatalf("expected truncated report with maxNodes=1")
	}
}

func TestImpactUpstreamAndErrors(t *testing.T) {
	g := testGraph()
	report, err := g.Impact(context.Background(), 4, "upstream", 5, 100)
	if err != nil {
		t.Fatalf("Impact: %v", err)
	}
	if len(report.Direct) != 1 || report.Direct[0].Symbol.ID != 3 {
		t.Fatalf("upstream direct should be 3, got %+v", report.Direct)
	}
	if len(report.Transitive) != 1 || report.Transitive[0].Symbol.ID != 1 {
		t.Fatalf("upstream transitive should be 1, got %+v", report.Transitive)
	}
	if _, err := g.Impact(context.Background(), 999, "", 5, 100); err != ErrSymbolNotFound {
		t.Fatalf("expected ErrSymbolNotFound, got %v", err)
	}
	if _, err := g.Impact(context.Background(), 1, "sideways", 5, 100); err != ErrInvalidDirection {
		t.Fatalf("expected ErrInvalidDirection, got %v", err)
	}
}

func TestSubgraphConfidenceFilter(t *testing.T) {
	g := testGraph()
	confirmed, err := g.Subgraph(context.Background(), 1, 3, "confirmed", 50)
	if err != nil {
		t.Fatalf("Subgraph: %v", err)
	}
	if len(confirmed.Nodes) != 4 {
		t.Fatalf("expected 4 confirmed nodes, got %d: %+v", len(confirmed.Nodes), confirmed.Nodes)
	}
	for _, e := range confirmed.Edges {
		if e.Confidence != domain.ConfidenceConfirmed {
			t.Fatalf("confirmed filter leaked edge %+v", e)
		}
	}
	all, err := g.Subgraph(context.Background(), 1, 4, "all", 50)
	if err != nil {
		t.Fatalf("Subgraph: %v", err)
	}
	if len(all.Nodes) != 5 {
		t.Fatalf("expected 5 nodes with all confidence, got %d", len(all.Nodes))
	}
	limited, err := g.Subgraph(context.Background(), 1, 4, "all", 2)
	if err != nil {
		t.Fatalf("Subgraph: %v", err)
	}
	if !limited.Truncated || len(limited.Nodes) != 2 {
		t.Fatalf("expected truncated 2-node subgraph, got %+v", limited)
	}
}
