package python

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"repomind/internal/domain"
)

func TestParseSymbolsImportsCallsAndNoExecution(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "executed.marker")
	src := fmt.Sprintf(`import os
from helpers.util import normalize
from ..core import base as b

with open(%q, "w") as fh:
    fh.write("should never run")

class Greeter:
    def __init__(self, name):
        self.name = name

    def greet(self):
        return normalize(self.name)

def run(g):
    return g.greet()
`, marker)

	res, err := New().Parse(context.Background(), domain.FileInput{
		RelPath:  "pkg/app.py",
		Language: "python",
		Content:  []byte(src),
	})
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}

	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("target file was executed: marker %s exists (stat err: %v)", marker, err)
	}

	byQN := make(map[string]domain.Symbol)
	for _, sym := range res.Symbols {
		byQN[sym.QualifiedName] = sym
	}
	greeter, ok := byQN["pkg.app.Greeter"]
	if !ok || greeter.Kind != domain.KindClass {
		t.Fatalf("missing class symbol pkg.app.Greeter: %+v", res.Symbols)
	}
	greet, ok := byQN["pkg.app.Greeter.greet"]
	if !ok || greet.Kind != domain.KindMethod || greet.ParentQualifiedName != "pkg.app.Greeter" {
		t.Fatalf("unexpected method symbol: %+v", greet)
	}
	if _, ok := byQN["pkg.app.run"]; !ok {
		t.Fatalf("missing function pkg.app.run")
	}

	var sawNormalize, sawOS, sawAlias bool
	for _, imp := range res.Imports {
		switch {
		case imp.ImportedName == "normalize" && imp.RawPath == "helpers.util":
			sawNormalize = true
		case imp.RawPath == "os":
			sawOS = true
		case imp.Alias == "b" && imp.ImportedName == "base":
			sawAlias = true
		}
	}
	if !sawNormalize || !sawOS || !sawAlias {
		t.Fatalf("imports incomplete: %+v", res.Imports)
	}

	var sawGreetCall, sawNormalizeCall bool
	for _, call := range res.Calls {
		if call.Callee == "g.greet" && call.EnclosingQN == "pkg.app.run" {
			sawGreetCall = true
		}
		if call.Callee == "normalize" && call.EnclosingQN == "pkg.app.Greeter.greet" {
			sawNormalizeCall = true
		}
	}
	if !sawGreetCall || !sawNormalizeCall {
		t.Fatalf("calls incomplete: %+v", res.Calls)
	}
}
