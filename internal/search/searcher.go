package search

import (
	"context"
	"sort"
	"strings"
	"unicode"

	"repomind/internal/domain"
)

type Store interface {
	SearchFTS(ctx context.Context, repoID int64, match string, limit int) ([]domain.SearchResult, error)
	SearchLike(ctx context.Context, repoID int64, query string, limit int) ([]domain.SearchResult, error)
}

type Searcher interface {
	Search(ctx context.Context, repoID int64, query string, limit int) ([]domain.SearchResult, error)
}

type FTSSearcher struct {
	store Store
}

func New(store Store) *FTSSearcher { return &FTSSearcher{store: store} }

func (s *FTSSearcher) Search(ctx context.Context, repoID int64, query string, limit int) ([]domain.SearchResult, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return []domain.SearchResult{}, nil
	}
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	tokens := ftsTokens(query)
	merged := make(map[int64]domain.SearchResult)

	if len(tokens) > 0 {
		matches := []string{ftsMatch(tokens, true)}
		if len(tokens) > 1 {
			matches = append(matches, ftsMatch(tokens, false))
		}
		for _, match := range matches {
			results, err := s.store.SearchFTS(ctx, repoID, match, limit*2)
			if err != nil {
				// Malformed FTS syntax must not break search; LIKE remains available.
				continue
			}
			for _, r := range results {
				mergeResult(merged, r)
			}
			if len(merged) >= limit {
				break
			}
		}
	}
	likeResults, err := s.store.SearchLike(ctx, repoID, query, limit*2)
	if err != nil {
		return nil, err
	}
	for _, r := range likeResults {
		mergeResult(merged, r)
	}

	out := make([]domain.SearchResult, 0, len(merged))
	lowerQuery := strings.ToLower(query)
	queryTokens := strings.Fields(lowerQuery)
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
		case r.MatchReason == "full_text" && containsAll(nameLower+" "+qnLower, queryTokens):
			r.MatchReason = "full_text"
		}
		snippet := r.Symbol.Doc
		if snippet == "" {
			snippet = r.Symbol.Signature
		}
		snippet = strings.Join(strings.Fields(snippet), " ")
		if len(snippet) > 180 {
			snippet = snippet[:180] + "…"
		}
		r.Snippet = snippet
		if r.Score <= 0 {
			r.Score = 1
		}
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

func ftsTokens(query string) []string {
	seen := make(map[string]bool)
	var tokens []string
	var b strings.Builder
	flush := func() {
		if b.Len() == 0 {
			return
		}
		tok := strings.ToLower(b.String())
		b.Reset()
		if !seen[tok] {
			seen[tok] = true
			tokens = append(tokens, tok)
		}
	}
	for _, r := range query {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' {
			b.WriteRune(r)
		} else {
			flush()
		}
	}
	flush()
	if len(tokens) > 12 {
		tokens = tokens[:12]
	}
	return tokens
}

// ftsMatch quotes each token and adds prefix matching, so partial identifiers
// still match. All characters inside quotes are tokenizer-safe.
func ftsMatch(tokens []string, and bool) string {
	parts := make([]string, 0, len(tokens))
	for _, tok := range tokens {
		parts = append(parts, `"`+strings.ReplaceAll(tok, `"`, `""`)+`"*`)
	}
	if and {
		return strings.Join(parts, " AND ")
	}
	return strings.Join(parts, " OR ")
}

func containsAll(haystack string, tokens []string) bool {
	for _, tok := range tokens {
		if !strings.Contains(haystack, tok) {
			return false
		}
	}
	return len(tokens) > 0
}
