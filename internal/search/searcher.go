package search

import (
	"context"
	"sort"
	"strings"
	"unicode"

	"repomind/internal/domain"
)

type Store interface {
	SearchText(ctx context.Context, revisionID int64, tsquery string, limit int) ([]domain.SearchResult, error)
	SearchSubstring(ctx context.Context, revisionID int64, query string, limit int) ([]domain.SearchResult, error)
}

// Searcher ranks symbols by name, qualified name, signature and documentation.
// It is lexical; nothing here understands meaning.
type Searcher struct {
	store Store
}

func New(store Store) *Searcher { return &Searcher{store: store} }

func (s *Searcher) Search(ctx context.Context, revisionID int64, query string, limit int) ([]domain.SearchResult, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return []domain.SearchResult{}, nil
	}
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	merged := make(map[int64]domain.SearchResult)
	if words := queryWords(query); len(words) > 0 {
		// Require every word first, then fall back to any of them.
		for _, operator := range []string{" & ", " | "} {
			results, err := s.store.SearchText(ctx, revisionID, strings.Join(words, operator), limit*2)
			if err != nil {
				return nil, err
			}
			for _, r := range results {
				mergeResult(merged, r)
			}
			if len(merged) >= limit || len(words) == 1 {
				break
			}
		}
	}
	substring, err := s.store.SearchSubstring(ctx, revisionID, query, limit*2)
	if err != nil {
		return nil, err
	}
	for _, r := range substring {
		mergeResult(merged, r)
	}

	out := make([]domain.SearchResult, 0, len(merged))
	lowerQuery := strings.ToLower(query)
	for _, r := range merged {
		nameLower := strings.ToLower(r.Symbol.Name)
		qnLower := strings.ToLower(r.Symbol.QualifiedName)
		switch {
		case nameLower == lowerQuery:
			r.Score += 1000
			r.MatchReason = "exact_symbol_name"
		case strings.HasPrefix(nameLower, lowerQuery):
			r.Score += 300
			r.MatchReason = "symbol_name_prefix"
		case strings.Contains(nameLower, lowerQuery):
			r.Score += 120
			r.MatchReason = "symbol_name"
		case strings.Contains(qnLower, lowerQuery):
			r.Score += 60
			r.MatchReason = "qualified_name"
		}
		snippet := r.Symbol.Doc
		if snippet == "" {
			snippet = r.Symbol.Signature
		}
		snippet = strings.Join(strings.Fields(snippet), " ")
		if runes := []rune(snippet); len(runes) > 180 {
			snippet = string(runes[:180]) + "…"
		}
		r.Snippet = snippet
		out = append(out, r)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		return out[i].Symbol.ID < out[j].Symbol.ID
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func mergeResult(merged map[int64]domain.SearchResult, r domain.SearchResult) {
	if existing, ok := merged[r.Symbol.ID]; ok {
		if r.Score > existing.Score {
			merged[r.Symbol.ID] = r
		}
		return
	}
	merged[r.Symbol.ID] = r
}

// queryWords splits a query the way the index splits text, and lets each word
// match as a prefix. Words are alphanumeric, so they need no quoting.
func queryWords(query string) []string {
	seen := make(map[string]bool)
	var words []string
	for _, w := range strings.FieldsFunc(strings.ToLower(query), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}) {
		if !seen[w] && len(words) < 12 {
			seen[w] = true
			words = append(words, w+":*")
		}
	}
	return words
}
