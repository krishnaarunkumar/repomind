// Package java analyses Java with the Eclipse compiler, which reads a file
// without building the project. The program is in analyzers/java.
package java

import (
	"context"
	"os/exec"
	"path/filepath"

	"repomind/internal/analyzer"
	"repomind/internal/analyzer/helper"
	"repomind/internal/domain"
)

type Analyzer struct{ process *helper.Process }

func New() *Analyzer {
	return &Analyzer{helper.New(func() (*exec.Cmd, error) {
		runtime, err := helper.Installed("java", "runtime", "bin", "java")
		if err != nil {
			return nil, err
		}
		jar, err := helper.Installed("java", "lib", "analyzer.jar")
		if err != nil {
			return nil, err
		}
		cmd := exec.Command(runtime, "-Xmx512m", "-Xss4m", "-XX:+UseSerialGC", "-XX:TieredStopAtLevel=1", "-XX:-UsePerfData",
			"-XX:ReservedCodeCacheSize=64m", "-cp", filepath.Join(filepath.Dir(jar), "*"), "Main")
		cmd.Dir = "/"
		return cmd, nil
	})}
}

func (a *Analyzer) Descriptor() analyzer.Descriptor {
	return analyzer.Descriptor{
		Language: "java", Extensions: []string{".java"}, Version: "1",
		Capabilities: analyzer.Capabilities{
			Symbols: analyzer.LevelSyntactic, Imports: analyzer.LevelPartial, Calls: analyzer.LevelPartial,
			Inheritance: analyzer.LevelSemantic, References: analyzer.LevelNone, Tests: analyzer.LevelNone,
		},
		Limitations: []string{
			"Code that a build generates, such as Lombok getters, is not in the source and stays unresolved.",
			"A method reference such as Order::total is not a call.",
			"A lambda is not listed as an implementation of its interface.",
			"Calls made by a framework through annotations or reflection are not seen.",
		},
	}
}

func (a *Analyzer) Parse(ctx context.Context, input domain.FileInput) (*domain.ParseResult, error) {
	return a.process.Parse(ctx, input)
}
