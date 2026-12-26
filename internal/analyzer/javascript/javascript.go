// Package javascript analyses JavaScript and TypeScript with the TypeScript
// compiler. The program is in analyzers/javascript.
package javascript

import (
	"context"
	"os/exec"

	"repomind/internal/analyzer"
	"repomind/internal/analyzer/helper"
	"repomind/internal/domain"
)

type language struct {
	name       string
	extensions []string
	process    *helper.Process
}

// New returns the analyzers for both languages. They share one program.
func New() []analyzer.Analyzer {
	process := helper.New(func() (*exec.Cmd, error) {
		script, err := helper.Installed("javascript", "analyze.cjs")
		if err != nil {
			return nil, err
		}
		if _, err := helper.Installed("javascript", "node_modules", "typescript"); err != nil {
			return nil, err
		}
		cmd := exec.Command("node", "--max-old-space-size=1024", script)
		cmd.Dir = "/"
		return cmd, nil
	})
	return []analyzer.Analyzer{
		&language{"javascript", []string{".js", ".jsx", ".mjs", ".cjs"}, process},
		&language{"typescript", []string{".ts", ".tsx", ".mts", ".cts"}, process},
	}
}

func (l *language) Descriptor() analyzer.Descriptor {
	return analyzer.Descriptor{
		Language: l.name, Extensions: l.extensions, Version: "2",
		Capabilities: analyzer.Capabilities{
			Symbols: analyzer.LevelSyntactic, Imports: analyzer.LevelPartial, Calls: analyzer.LevelPartial,
			Inheritance: analyzer.LevelPartial, References: analyzer.LevelNone, Tests: analyzer.LevelNone,
		},
		Limitations: []string{
			"Each file is type-checked alone, so the type of a value that another file returns is not known.",
			"A function that is passed on, such as an event handler or a route handler, is not a call.",
			"Using a component in JSX counts as a call.",
			"Import aliases are read from tsconfig.json and jsconfig.json, not from the settings of a bundler.",
		},
	}
}

func (l *language) Parse(ctx context.Context, input domain.FileInput) (*domain.ParseResult, error) {
	return l.process.Parse(ctx, input)
}
