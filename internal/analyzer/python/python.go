package python

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"time"

	"repomind/internal/analyzer"
	"repomind/internal/domain"
)

//go:embed parse.py
var parseScript string

type Analyzer struct {
	pythonBin string
	timeout   time.Duration
}

type response struct {
	Symbols []domain.Symbol       `json:"symbols"`
	Imports []domain.ImportRecord `json:"imports"`
	Calls   []domain.CallSite     `json:"calls"`
	Error   string                `json:"error"`
}

func New() *Analyzer {
	return &Analyzer{pythonBin: interpreter(), timeout: 20 * time.Second}
}

// interpreter allows for systems, such as most Windows installs, that have no
// command named python3.
func interpreter() string {
	if configured := os.Getenv("REPOMIND_PYTHON"); configured != "" {
		return configured
	}
	if _, err := exec.LookPath("python3"); err != nil {
		if _, err := exec.LookPath("python"); err == nil {
			return "python"
		}
	}
	return "python3"
}

// bootstrap reads the analyzer script from stdin with the request, because the
// length of a command line is limited, most tightly on Windows.
const bootstrap = `import sys, json
payload = json.load(sys.stdin)
exec(compile(payload.pop("script"), "parse.py", "exec"), {"__name__": "parse", "payload": payload})`

func (a *Analyzer) Descriptor() analyzer.Descriptor {
	return analyzer.Descriptor{
		Language: "python", Extensions: []string{".py"}, Version: "2",
		Capabilities: analyzer.Capabilities{
			Symbols: analyzer.LevelSyntactic, Imports: analyzer.LevelPartial, Calls: analyzer.LevelPartial,
			Inheritance: analyzer.LevelPartial, References: analyzer.LevelNone, Tests: analyzer.LevelNone,
		},
		Limitations: []string{
			"Types are not inferred, so calls on parameters and attributes are usually unresolved.",
			"Source must parse with the Python version that RepoMind runs.",
		},
	}
}

func (a *Analyzer) Parse(ctx context.Context, input domain.FileInput) (*domain.ParseResult, error) {
	ctx, cancel := context.WithTimeout(ctx, a.timeout)
	defer cancel()

	payload, err := json.Marshal(map[string]string{"script": parseScript, "path": input.RelPath, "content": string(input.Content)})
	if err != nil {
		return nil, err
	}
	// -I isolates from user site configuration and target paths; -S skips site.
	// The bundled script only imports Python's own ast/json/sys modules.
	cmd := exec.CommandContext(ctx, a.pythonBin, "-I", "-S", "-c", bootstrap)
	cmd.Stdin = bytes.NewReader(payload)
	cmd.WaitDelay = 2 * time.Second
	out, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("parse Python file %s: %w", input.RelPath, ctx.Err())
		}
		if exitErr, ok := err.(*exec.ExitError); ok {
			return nil, fmt.Errorf("parse Python file %s: %v: %s", input.RelPath, err, string(exitErr.Stderr))
		}
		return nil, fmt.Errorf("parse Python file %s: %w", input.RelPath, err)
	}
	var resp response
	if err := json.Unmarshal(out, &resp); err != nil {
		return nil, fmt.Errorf("decode Python analyzer output for %s: %w", input.RelPath, err)
	}
	if resp.Error != "" {
		return nil, fmt.Errorf("parse Python file %s: %s", input.RelPath, resp.Error)
	}
	if resp.Symbols == nil {
		resp.Symbols = []domain.Symbol{}
	}
	if resp.Imports == nil {
		resp.Imports = []domain.ImportRecord{}
	}
	if resp.Calls == nil {
		resp.Calls = []domain.CallSite{}
	}
	return &domain.ParseResult{Symbols: resp.Symbols, Imports: resp.Imports, Calls: resp.Calls}, nil
}
