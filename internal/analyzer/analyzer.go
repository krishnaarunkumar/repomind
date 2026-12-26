// Package analyzer defines the contract every language analyzer implements.
package analyzer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"

	"repomind/internal/domain"
)

// Level says how far an analyzer can be trusted for one capability. Languages
// are not equal, and the API reports the differences.
type Level string

const (
	LevelNone      Level = "none"
	LevelSyntactic Level = "syntactic" // Read from syntax, with no name resolution.
	LevelPartial   Level = "partial"   // Resolved when the evidence is in the source; gaps are reported.
	LevelSemantic  Level = "semantic"  // Backed by a complete type checker.
)

type Capabilities struct {
	Symbols     Level `json:"symbols"`
	Imports     Level `json:"imports"`
	Calls       Level `json:"calls"`
	Inheritance Level `json:"inheritance"`
	References  Level `json:"references"`
	Tests       Level `json:"tests"`
}

type Descriptor struct {
	Language   string   `json:"language"`
	Extensions []string `json:"extensions"`
	// Version changes whenever output for the same source could change, which
	// invalidates cached analyses.
	Version      string       `json:"version"`
	Capabilities Capabilities `json:"capabilities"`
	Limitations  []string     `json:"limitations"`
}

// Analyzer extracts records from one file. It must not execute the file or
// anything it refers to.
type Analyzer interface {
	Descriptor() Descriptor
	Parse(ctx context.Context, input domain.FileInput) (*domain.ParseResult, error)
}

type Registry struct {
	byLanguage map[string]Analyzer
}

func NewRegistry(analyzers ...Analyzer) *Registry {
	r := &Registry{byLanguage: make(map[string]Analyzer)}
	for _, a := range analyzers {
		r.byLanguage[a.Descriptor().Language] = a
	}
	return r
}

func (r *Registry) Descriptors() []Descriptor {
	out := make([]Descriptor, 0, len(r.byLanguage))
	for _, a := range r.byLanguage {
		out = append(out, a.Descriptor())
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Language < out[j].Language })
	return out
}

func (r *Registry) Extensions() map[string]string {
	out := make(map[string]string)
	for _, d := range r.Descriptors() {
		for _, ext := range d.Extensions {
			out[ext] = d.Language
		}
	}
	return out
}

// Analyze parses one file and normalises the result for storage.
func (r *Registry) Analyze(ctx context.Context, input domain.FileInput) (*domain.ParseResult, error) {
	a, ok := r.byLanguage[input.Language]
	if !ok {
		return nil, fmt.Errorf("no analyzer for language %q", input.Language)
	}
	result, err := a.Parse(ctx, input)
	if err != nil {
		return nil, err
	}
	lines := strings.SplitAfter(string(input.Content), "\n")
	for i := range result.Symbols {
		s := &result.Symbols[i]
		if s.StartLine >= 1 && s.StartLine <= s.EndLine && s.EndLine <= len(lines) {
			sum := sha256.Sum256([]byte(strings.Join(lines[s.StartLine-1:s.EndLine], "")))
			s.ContentHash = hex.EncodeToString(sum[:])
		}
	}
	return result, nil
}
