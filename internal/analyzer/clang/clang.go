// Package clang analyses C and C++ with Clang, used as a library that reads
// code and never compiles it. The program is in analyzers/cpp.
package clang

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"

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
		script, err := helper.Installed("cpp", "analyze.py")
		if err != nil {
			return nil, err
		}
		library, err := helper.Installed("cpp", "lib", "libclang.so")
		if err != nil {
			return nil, err
		}
		python := os.Getenv("REPOMIND_PYTHON")
		if python == "" {
			python = "python3"
		}
		cmd := exec.Command(python, "-I", "-S", "-B", script)
		cmd.Dir = "/"
		cmd.Env = append(os.Environ(), "LD_LIBRARY_PATH="+filepath.Dir(library))
		return cmd, nil
	})
	return []analyzer.Analyzer{
		&language{"c", []string{".c", ".h"}, process},
		&language{"cpp", []string{".cc", ".cpp", ".cxx", ".hpp", ".hh", ".hxx", ".ipp", ".inl"}, process},
	}
}

func (l *language) Descriptor() analyzer.Descriptor {
	return analyzer.Descriptor{
		Language: l.name, Extensions: l.extensions, Version: "1",
		Capabilities: analyzer.Capabilities{
			Symbols: analyzer.LevelSyntactic, Imports: analyzer.LevelPartial, Calls: analyzer.LevelPartial,
			Inheritance: analyzer.LevelSemantic, References: analyzer.LevelNone, Tests: analyzer.LevelNone,
		},
		Limitations: []string{
			"The settings of the build are not read, so code behind an #if that needs them is skipped.",
			"Types of libraries that are not in the repository are replaced by stand-ins, and calls on them are not followed.",
			"A call through a function pointer is unresolved.",
			"Macros are not listed as symbols. A call inside a macro belongs to the place where the macro is used.",
			"Destructors run without being written, so they are not calls.",
		},
	}
}

func (l *language) Parse(ctx context.Context, input domain.FileInput) (*domain.ParseResult, error) {
	return l.process.Parse(ctx, input)
}
