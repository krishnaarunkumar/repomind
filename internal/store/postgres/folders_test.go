package postgres_test

import (
	"context"
	"reflect"
	"testing"

	"repomind/internal/domain"
	"repomind/internal/testkit"
)

func TestFolderMap(t *testing.T) {
	ctx := context.Background()
	s := testkit.Store(t)
	repo := newRepo(t, s, "r")
	id := func(n int64) *int64 { return &n }
	file := func(n int64, path, language string) domain.FileMeta {
		return domain.FileMeta{ID: n, RelPath: path, Language: language, LineCount: 10, ParseStatus: domain.ParseStatusParsed}
	}
	symbol := func(n, fileID int64, name string, kind domain.SymbolKind) domain.Symbol {
		return domain.Symbol{ID: n, Key: "sym_" + name, FileID: fileID, Kind: kind, Name: name, QualifiedName: name, StartLine: 1, EndLine: 1}
	}
	call := func(n int64, src *int64, dst, fileID int64, confidence domain.Confidence) domain.Edge {
		return domain.Edge{ID: n, Kind: domain.RelationCalls, Confidence: confidence, Reason: "test", SrcSymbolID: src, DstSymbolID: id(dst), FileID: fileID, Line: int(n)}
	}
	rev, err := s.SaveSnapshot(ctx, domain.Revision{RepoID: repo.ID, Commit: "c"}, domain.Snapshot{
		Files: []domain.FileMeta{file(1, "main.go", "go"), file(2, "a/b/one.go", "go"), file(3, "a/b/two.py", "python"), file(4, "a/c.go", "go")},
		Symbols: []domain.Symbol{
			symbol(1, 1, "main", domain.KindFunction), symbol(2, 2, "One", domain.KindMethod),
			symbol(3, 2, "Thing", domain.KindStruct), symbol(4, 4, "C", domain.KindFunction),
		},
		Imports: []domain.ImportRecord{{ID: 1, FileID: 1, RawPath: "m/a/b", ResolvedFileID: id(2), Line: 3}, {ID: 2, FileID: 1, RawPath: "fmt", Line: 4}},
		Edges: []domain.Edge{
			call(1, id(1), 2, 1, domain.ConfidenceConfirmed),
			call(2, nil, 2, 1, domain.ConfidenceProbable), // At file scope.
			call(3, id(4), 2, 4, domain.ConfidenceProbable),
			call(4, id(2), 2, 2, domain.ConfidenceConfirmed), // Inside one folder.
		},
	}, 5)
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.FolderMap(ctx, rev.ID)
	if err != nil {
		t.Fatal(err)
	}
	want := domain.FolderMap{
		Folders: []domain.Folder{
			{Path: "", Files: 1, Lines: 10, Functions: 1, Languages: []string{"go"}},
			{Path: "a", Files: 1, Lines: 10, Functions: 1, Languages: []string{"go"}},
			{Path: "a/b", Files: 2, Lines: 20, Functions: 1, Types: 1, Languages: []string{"go", "python"}},
		},
		Links: []domain.FolderLink{
			{Source: "", Target: "a/b", Imports: 1, ConfirmedCalls: 1, ProbableCalls: 1},
			{Source: "a", Target: "a/b", ProbableCalls: 1},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}

	evidence, err := s.FolderEvidence(ctx, rev.ID, "", "a/b", 2)
	if err != nil {
		t.Fatal(err)
	}
	if evidence.Total != 3 || len(evidence.Uses) != 2 {
		t.Fatalf("evidence: %+v", evidence)
	}
	for _, use := range evidence.Uses {
		if use.Confidence != domain.ConfidenceConfirmed || use.File != "main.go" {
			t.Errorf("confirmed evidence must come first: %+v", use)
		}
	}
	if none, err := s.FolderEvidence(ctx, rev.ID, "a/b", "a", 2); err != nil || none.Total != 0 || none.Uses == nil {
		t.Fatalf("the reverse direction: %+v, %v", none, err)
	}
}
