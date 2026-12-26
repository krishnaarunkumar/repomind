package postgres

import (
	"context"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"repomind/internal/domain"
)

// SetMeaning turns search by meaning on or off for a repository. Turning it off
// deletes the vectors.
func (s *Store) SetMeaning(ctx context.Context, workspace, id int64, on bool, note string) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE repositories SET meaning = $3, meaning_note = $4 WHERE workspace_id = $1 AND id = $2`, workspace, id, on, note)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return domain.ErrNotFound
		}
		if !on {
			_, err = tx.Exec(ctx, `DELETE FROM embeddings WHERE repository_id = $1`, id)
		}
		return err
	})
}

// SetMeaningNote records what the vectors of a repository do not cover.
func (s *Store) SetMeaningNote(ctx context.Context, id int64, note string) error {
	_, err := s.pool.Exec(ctx, `UPDATE repositories SET meaning_note = $2 WHERE id = $1`, id, note)
	return err
}

// MissingVectors lists one symbol for each text of a revision without a vector.
func (s *Store) MissingVectors(ctx context.Context, repoID, rev int64, model string) ([]domain.Symbol, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT DISTINCT ON (s.text_hash) `+symbolColumns+` FROM symbols s `+symbolJoins+`
		WHERE s.revision_id = $2 AND s.text_hash != '' AND NOT EXISTS (
		  SELECT 1 FROM embeddings e WHERE e.repository_id = $1 AND e.model = $3 AND e.hash = s.text_hash)
		ORDER BY s.text_hash, s.id`, repoID, rev, model)
	return collect(rows, err, symbolFields)
}

// SaveVectors stores vectors, unless search by meaning was turned off in the
// meantime.
func (s *Store) SaveVectors(ctx context.Context, repoID int64, model string, hashes []string, vectors [][]float32) error {
	texts := make([]string, len(vectors))
	for i, v := range vectors {
		texts[i] = vectorText(v)
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var on bool
		if err := tx.QueryRow(ctx, `SELECT meaning FROM repositories WHERE id = $1 FOR SHARE`, repoID).Scan(&on); err != nil || !on {
			return notFound(err)
		}
		_, err := tx.Exec(ctx, `
			INSERT INTO embeddings(repository_id, model, hash, vector)
			SELECT $1, $2, h, v::vector FROM unnest($3::text[], $4::text[]) AS t(h, v) ON CONFLICT DO NOTHING`, repoID, model, hashes, texts)
		return err
	})
}

// DropOldVectors deletes vectors that no stored revision uses.
func (s *Store) DropOldVectors(ctx context.Context, repoID int64, model string) error {
	_, err := s.pool.Exec(ctx, `
		DELETE FROM embeddings e WHERE e.repository_id = $1 AND (e.model != $2 OR NOT EXISTS (
		  SELECT 1 FROM symbols s JOIN revisions v ON v.id = s.revision_id WHERE v.repository_id = $1 AND s.text_hash = e.hash))`, repoID, model)
	return err
}

type Near struct {
	SymbolID   int64
	Similarity float64
}

// Nearest returns the symbols whose vectors are most like the given one. It
// compares all of them, which is exact and quick enough for one repository.
func (s *Store) Nearest(ctx context.Context, repoID, rev int64, model string, vector []float32, limit int) ([]Near, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT s.id, 1 - (e.vector <=> $4::vector) FROM symbols s
		JOIN embeddings e ON e.repository_id = $1 AND e.model = $3 AND e.hash = s.text_hash
		WHERE s.revision_id = $2 ORDER BY e.vector <=> $4::vector, s.id LIMIT $5`, repoID, rev, model, vectorText(vector), limit)
	return collect(rows, err, func(n *Near) []any { return []any{&n.SymbolID, &n.Similarity} })
}

// EmbeddedTokens counts the tokens of the current month, over all repositories.
func (s *Store) EmbeddedTokens(ctx context.Context) (int, error) {
	n := 0
	err := s.pool.QueryRow(ctx, `SELECT COALESCE(sum(tokens), 0) FROM embedding_usage WHERE created_at >= date_trunc('month', now())`).Scan(&n)
	return n, err
}

func (s *Store) RecordEmbedding(ctx context.Context, repoID int64, model, kind string, tokens int) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO embedding_usage(repository_id, model, kind, tokens) VALUES ($1, $2, $3, $4)`, repoID, model, kind, tokens)
	return err
}

func vectorText(v []float32) string {
	var b strings.Builder
	b.WriteByte('[')
	for i, x := range v {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(strconv.FormatFloat(float64(x), 'g', -1, 32))
	}
	b.WriteByte(']')
	return b.String()
}
