package golang

import (
	"context"
	"testing"

	"repomind/internal/domain"
)

func TestParseSymbolsImportsAndCalls(t *testing.T) {
	src := `package demo

import "fmt"

type Store struct{}

func (s *Store) Save() string {
	return helper()
}

func helper() string {
	return fmt.Sprint("x")
}

func Run(s *Store) string {
	return s.Save()
}
`
	res, err := New().Parse(context.Background(), domain.FileInput{
		RelPath:    "store/store.go",
		Language:   "go",
		ModulePath: "example.com/demo",
		Content:    []byte(src),
	})
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}

	byQN := make(map[string]domain.Symbol)
	for _, sym := range res.Symbols {
		byQN[sym.QualifiedName] = sym
	}
	st, ok := byQN["example.com/demo/store.Store"]
	if !ok || st.Kind != domain.KindStruct {
		t.Fatalf("missing type symbol: %+v", res.Symbols)
	}
	save, ok := byQN["example.com/demo/store.Store.Save"]
	if !ok || save.Kind != domain.KindMethod || save.ParentQualifiedName != "example.com/demo/store.Store" {
		t.Fatalf("unexpected method: %+v", save)
	}
	if _, ok := byQN["example.com/demo/store.helper"]; !ok {
		t.Fatalf("missing helper function")
	}
	if _, ok := byQN["example.com/demo/store.Run"]; !ok {
		t.Fatalf("missing Run function")
	}

	foundFmt := false
	for _, imp := range res.Imports {
		if imp.RawPath == "fmt" {
			foundFmt = true
		}
	}
	if !foundFmt {
		t.Fatalf("fmt import missing: %+v", res.Imports)
	}

	var sawHelper, sawSave bool
	for _, call := range res.Calls {
		if call.Callee == "helper" && call.EnclosingQN == "example.com/demo/store.Store.Save" {
			sawHelper = true
		}
		if call.Callee == "s.Save" && call.EnclosingQN == "example.com/demo/store.Run" {
			sawSave = true
		}
	}
	if !sawHelper || !sawSave {
		t.Fatalf("calls incomplete: %+v", res.Calls)
	}
}

func TestParseErrorOnInvalidGo(t *testing.T) {
	_, err := New().Parse(context.Background(), domain.FileInput{
		RelPath:  "broken.go",
		Language: "go",
		Content:  []byte("package broken\nfunc ("),
	})
	if err == nil {
		t.Fatalf("expected parse error")
	}
}
