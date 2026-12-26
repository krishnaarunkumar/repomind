// Package rust analyses Rust with the parser of rust-analyzer. The rest of
// rust-analyzer is not used, because it runs build scripts and macros of the
// project. The program is in analyzers/rust.
package rust

import (
	"context"
	"os/exec"

	"repomind/internal/analyzer"
	"repomind/internal/analyzer/helper"
	"repomind/internal/domain"
)

type Analyzer struct{ process *helper.Process }

func New() *Analyzer {
	return &Analyzer{helper.New(func() (*exec.Cmd, error) {
		program, err := helper.Installed("rust", "analyzer")
		if err != nil {
			return nil, err
		}
		cmd := exec.Command(program)
		cmd.Dir = "/"
		return cmd, nil
	})}
}

func (a *Analyzer) Descriptor() analyzer.Descriptor {
	return analyzer.Descriptor{
		Language: "rust", Extensions: []string{".rs"}, Version: "1",
		Capabilities: analyzer.Capabilities{
			Symbols: analyzer.LevelSyntactic, Imports: analyzer.LevelPartial, Calls: analyzer.LevelPartial,
			Inheritance: analyzer.LevelPartial, References: analyzer.LevelNone, Tests: analyzer.LevelNone,
		},
		Limitations: []string{
			"There is no type checker, so a value whose type is not written nearby stays unknown.",
			"Code that a macro generates is not seen. Calls in the input of an unknown macro are at most probable.",
			"Code for every feature and platform is read as if all were active.",
			"Operators, Drop and conversions that are not written as calls are not followed.",
		},
	}
}

func (a *Analyzer) Parse(ctx context.Context, input domain.FileInput) (*domain.ParseResult, error) {
	return a.process.Parse(ctx, input)
}
