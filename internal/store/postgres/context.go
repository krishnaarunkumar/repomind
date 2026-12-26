package postgres

import (
	"context"

	"repomind/internal/domain"
)

// WordsInCode returns which of the given stems the code of each symbol of a
// revision has, and the lines of each file outside any symbol.
func (s *Store) WordsInCode(ctx context.Context, rev int64, stems []string) (symbols, files map[int64][]string, err error) {
	read := func(table string) (map[int64][]string, error) {
		rows, err := s.pool.Query(ctx, `
			SELECT id, ARRAY(SELECT unnest(words) INTERSECT SELECT unnest($2::text[]))
			FROM `+table+` WHERE revision_id = $1 AND words && $2::text[]`, rev, stems)
		type row struct {
			id    int64
			words []string
		}
		list, err := collect(rows, err, func(r *row) []any { return []any{&r.id, &r.words} })
		out := make(map[int64][]string, len(list))
		for _, r := range list {
			out[r.id] = r.words
		}
		return out, err
	}
	if symbols, err = read("symbols"); err != nil {
		return nil, nil, err
	}
	files, err = read("files")
	return symbols, files, err
}

// RecordContextPack keeps the size of a pack for later evaluation. The task is
// private and is not stored.
func (s *Store) RecordContextPack(ctx context.Context, repoID int64, p domain.ContextPack) error {
	sources := 0
	for _, i := range p.Items {
		if i.Section == "source" {
			sources++
		}
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO context_packs(repository_id, budget, tokens, sources, omitted, duration_ms) VALUES ($1, $2, $3, $4, $5, $6)`,
		repoID, p.Budget, p.Tokens, sources, p.OmittedTotal, p.DurationMS)
	return err
}
