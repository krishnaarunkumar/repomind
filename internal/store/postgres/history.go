package postgres

import (
	"context"

	"github.com/jackc/pgx/v5"

	"repomind/internal/domain"
)

// SaveHistory replaces the stored commits of a repository. note says what they
// do not cover.
func (s *Store) SaveHistory(ctx context.Context, repoID int64, commits []domain.Commit, note string) error {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE repositories SET history_note = $2 WHERE id = $1`, repoID, note); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM commits WHERE repository_id = $1`, repoID); err != nil {
			return err
		}
		if _, err := tx.CopyFrom(ctx, pgx.Identifier{"commits"}, []string{"repository_id", "hash", "position", "author", "authored_at", "subject"},
			numbered(commits, func(n int, c domain.Commit) []any { return []any{repoID, c.Hash, n, c.Author, c.Time, c.Subject} })); err != nil {
			return err
		}
		var files [][]any
		for _, c := range commits {
			seen := make(map[string]bool)
			for _, f := range c.Files {
				if seen[f.Path] {
					continue // Two names that differ only in characters that cannot be stored.
				}
				seen[f.Path] = true
				files = append(files, []any{repoID, c.Hash, f.Path, f.OldPath, f.Status})
			}
		}
		_, err := tx.CopyFrom(ctx, pgx.Identifier{"commit_files"}, []string{"repository_id", "hash", "path", "old_path", "status"}, pgx.CopyFromRows(files))
		return err
	})
	if err != nil {
		return err
	}
	// As in SaveSnapshot. Without this the first question took over a minute.
	_, err = s.pool.Exec(ctx, `ANALYZE commits, commit_files`)
	return err
}

// StoredCommits returns the commits of a repository with all their files.
func (s *Store) StoredCommits(ctx context.Context, repoID int64) (map[string]domain.Commit, error) {
	list, err := s.commits(ctx, repoID, "", 1<<30, 1<<30)
	out := make(map[string]domain.Commit, len(list))
	for _, c := range list {
		out[c.Hash] = c
	}
	return out, err
}

const (
	filesPerCommit = 50 // In an answer.
	// A commit that touches very many files, such as a reformat, says nothing
	// about which of them belong together.
	maxTogether = 30
	rankedFiles = 20
)

// History describes the stored commits, or those that changed path. Only files
// of revision rev are counted, because others are gone.
func (s *Store) History(ctx context.Context, repoID, rev int64, path string, limit int) (domain.History, error) {
	h := domain.History{}
	err := s.pool.QueryRow(ctx, `
		SELECT history_note, (SELECT count(*) FROM commits WHERE repository_id = r.id),
		  (SELECT count(*) FROM commits c WHERE c.repository_id = r.id AND ($2 = '' OR EXISTS (
		    SELECT 1 FROM commit_files f WHERE f.repository_id = r.id AND f.hash = c.hash AND f.path = $2)))
		FROM repositories r WHERE r.id = $1`, repoID, path).Scan(&h.Note, &h.Scanned, &h.Total)
	if err != nil {
		return h, err
	}
	if h.Commits, err = s.commits(ctx, repoID, path, limit, filesPerCommit); err != nil {
		return h, err
	}
	fields := func(f *domain.FileCount) []any { return []any{&f.Path, &f.Changes, &f.Together} }
	h.MostChanged, h.ChangedTogether = []domain.FileCount{}, []domain.FileCount{}
	if path == "" {
		rows, err := s.pool.Query(ctx, `
			SELECT c.path, count(*), 0 FROM commit_files c
			JOIN files f ON f.revision_id = $2 AND f.path = c.path
			WHERE c.repository_id = $1 GROUP BY c.path ORDER BY count(*) DESC, c.path LIMIT $3`, repoID, rev, rankedFiles)
		h.MostChanged, err = collect(rows, err, fields)
		return h, err
	}
	rows, err := s.pool.Query(ctx, `
		WITH mine AS (
		  SELECT hash FROM commit_files WHERE repository_id = $1 AND path = $3
		  AND (SELECT count(*) FROM commit_files n WHERE n.repository_id = $1 AND n.hash = commit_files.hash) <= $4)
		SELECT o.path, (SELECT count(*) FROM commit_files n WHERE n.repository_id = $1 AND n.path = o.path), count(*)
		FROM mine JOIN commit_files o ON o.repository_id = $1 AND o.hash = mine.hash AND o.path != $3
		JOIN files f ON f.revision_id = $2 AND f.path = o.path
		GROUP BY o.path HAVING count(*) >= 2 ORDER BY count(*) DESC, o.path LIMIT $5`, repoID, rev, path, maxTogether, rankedFiles)
	h.ChangedTogether, err = collect(rows, err, fields)
	return h, err
}

func (s *Store) commits(ctx context.Context, repoID int64, path string, limit, files int) ([]domain.Commit, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT c.hash, c.author, c.authored_at, c.subject, (SELECT count(*) FROM commit_files n WHERE n.repository_id = $1 AND n.hash = c.hash)
		FROM commits c WHERE c.repository_id = $1 AND ($2 = '' OR EXISTS (
		  SELECT 1 FROM commit_files f WHERE f.repository_id = $1 AND f.hash = c.hash AND f.path = $2))
		ORDER BY c.position LIMIT $3`, repoID, path, limit)
	out, err := collect(rows, err, func(c *domain.Commit) []any { return []any{&c.Hash, &c.Author, &c.Time, &c.Subject, &c.FilesAll} })
	if err != nil {
		return nil, err
	}
	at := make(map[string]int, len(out))
	hashes := make([]string, len(out))
	for i := range out {
		out[i].Files = []domain.CommitFile{}
		at[out[i].Hash], hashes[i] = i, out[i].Hash
	}
	rows, err = s.pool.Query(ctx, `
		SELECT hash, path, old_path, status FROM (
		  SELECT *, row_number() OVER (PARTITION BY hash ORDER BY path) n FROM commit_files WHERE repository_id = $1 AND hash = ANY($2)) f
		WHERE n <= $3 ORDER BY hash, path`, repoID, hashes, files)
	type row struct {
		hash string
		domain.CommitFile
	}
	list, err := collect(rows, err, func(r *row) []any { return []any{&r.hash, &r.Path, &r.OldPath, &r.Status} })
	for _, r := range list {
		c := &out[at[r.hash]]
		c.Files = append(c.Files, r.CommitFile)
	}
	return out, err
}
