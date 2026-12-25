package analyzer

import (
	"context"
	"sort"

	"repomind/internal/domain"
)

type Analyzer interface {
	Languages() []string
	Parse(ctx context.Context, input domain.FileInput) (*domain.ParseResult, error)
}

type Registry struct {
	byLanguage map[string]Analyzer
}

func NewRegistry(analyzers ...Analyzer) *Registry {
	r := &Registry{byLanguage: make(map[string]Analyzer)}
	for _, a := range analyzers {
		r.Register(a)
	}
	return r
}

func (r *Registry) Register(a Analyzer) {
	for _, lang := range a.Languages() {
		r.byLanguage[lang] = a
	}
}

func (r *Registry) AnalyzerFor(language string) (Analyzer, bool) {
	a, ok := r.byLanguage[language]
	return a, ok
}

func (r *Registry) Languages() []string {
	out := make([]string, 0, len(r.byLanguage))
	for lang := range r.byLanguage {
		out = append(out, lang)
	}
	sort.Strings(out)
	return out
}
