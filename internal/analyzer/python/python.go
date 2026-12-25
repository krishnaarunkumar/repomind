package python

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"os/exec"
	"time"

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
	return &Analyzer{pythonBin: "python3", timeout: 20 * time.Second}
}

func (a *Analyzer) Languages() []string { return []string{"python"} }

func (a *Analyzer) Parse(ctx context.Context, input domain.FileInput) (*domain.ParseResult, error) {
	ctx, cancel := context.WithTimeout(ctx, a.timeout)
	defer cancel()

	payload, err := json.Marshal(map[string]string{"path": input.RelPath, "content": string(input.Content)})
	if err != nil {
		return nil, err
	}
	// -I isolates from user site configuration and target paths; -S skips site.
	// The bundled script only imports Python's own ast/json/sys modules.
	cmd := exec.CommandContext(ctx, a.pythonBin, "-I", "-S", "-c", parseScript)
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
