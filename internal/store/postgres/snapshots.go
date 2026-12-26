package postgres

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"

	"repomind/internal/domain"
)

// cacheTTL is how long an unused parse result is kept.
const cacheTTL = 30 * 24 * time.Hour

// SaveSnapshot writes a complete revision and makes it the repository's
// current one, all or nothing. An older snapshot of the same commit is
// replaced, and only the newest keep snapshots are retained.
func (s *Store) SaveSnapshot(ctx context.Context, v domain.Revision, snap domain.Snapshot, keep int) (domain.Revision, error) {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		c := v.Counts
		languages := v.Languages
		if languages == nil {
			languages = []string{}
		}
		if err := tx.QueryRow(ctx, `
			INSERT INTO revisions(repository_id, commit_sha, tree_hash, languages, files, symbols, edges,
			  confirmed_edges, probable_edges, unresolved_calls, external_calls, diagnostics)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12) RETURNING id, indexed_at`,
			v.RepoID, v.Commit, v.TreeHash, languages, c.Files, c.Symbols, c.Edges,
			c.ConfirmedEdges, c.ProbableEdges, c.UnresolvedCalls, c.ExternalCalls, c.Diagnostics,
		).Scan(&v.ID, &v.IndexedAt); err != nil {
			return err
		}
		if err := copySnapshot(ctx, tx, v.ID, snap); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE repositories SET current_revision_id = $2, status = 'ready' WHERE id = $1`, v.RepoID, v.ID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			DELETE FROM revisions WHERE repository_id = $1 AND id != $2 AND (commit_sha = $3 OR id NOT IN (
				SELECT id FROM revisions WHERE repository_id = $1 AND (commit_sha != $3 OR id = $2) ORDER BY id DESC LIMIT $4))`,
			v.RepoID, v.ID, v.Commit, max(keep, 1)); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `DELETE FROM analysis_cache WHERE repository_id = $1 AND used_at < now() - $2::interval`, v.RepoID, cacheTTL)
		return err
	})
	if err != nil {
		return v, err
	}
	// Without fresh statistics PostgreSQL expects the new rows not to exist, and
	// reads them in a way that takes seconds.
	_, err = s.pool.Exec(ctx, `ANALYZE files, symbols, edges, call_sites, imports`)
	return v, err
}

func copySnapshot(ctx context.Context, tx pgx.Tx, rev int64, snap domain.Snapshot) error {
	tables := []struct {
		name    string
		columns []string
		rows    pgx.CopyFromSource
	}{
		{"files", []string{"revision_id", "id", "path", "language", "content_hash", "size_bytes", "line_count", "parse_status", "words"},
			source(snap.Files, func(f domain.FileMeta) []any {
				return []any{rev, f.ID, f.RelPath, f.Language, f.ContentHash, f.SizeBytes, f.LineCount, f.ParseStatus, list(f.Words)}
			})},
		{"symbols", []string{"revision_id", "id", "key", "file_id", "parent_id", "kind", "name", "qualified_name", "ordinal",
			"start_line", "end_line", "signature", "doc", "content_hash", "words", "text_hash"},
			source(snap.Symbols, func(y domain.Symbol) []any {
				return []any{rev, y.ID, y.Key, y.FileID, y.ParentSymbolID, y.Kind, y.Name, y.QualifiedName, y.Ordinal,
					y.StartLine, y.EndLine, y.Signature, y.Doc, y.ContentHash, list(y.Words), y.TextHash}
			})},
		{"imports", []string{"revision_id", "id", "file_id", "raw_path", "imported_name", "alias", "resolved_file_id", "line"},
			source(snap.Imports, func(i domain.ImportRecord) []any {
				return []any{rev, i.ID, i.FileID, i.RawPath, i.ImportedName, i.Alias, i.ResolvedFileID, i.Line}
			})},
		{"call_sites", []string{"revision_id", "id", "file_id", "enclosing_symbol_id", "callee", "line", "col", "hint", "binding",
			"resolution", "resolution_reason"},
			source(snap.Calls, func(c domain.CallSite) []any {
				return []any{rev, c.ID, c.FileID, c.EnclosingSymbolID, c.Callee, c.Line, c.Col, c.Hint, c.Binding,
					c.Resolution, c.ResolutionReason}
			})},
		{"edges", []string{"revision_id", "id", "kind", "confidence", "reason", "src_symbol_id", "dst_symbol_id", "dst_external",
			"file_id", "line", "col"},
			source(snap.Edges, func(e domain.Edge) []any {
				return []any{rev, e.ID, e.Kind, e.Confidence, e.Reason, e.SrcSymbolID, e.DstSymbolID, e.DstExternal,
					e.FileID, e.Line, e.Col}
			})},
		{"diagnostics", []string{"revision_id", "id", "file", "severity", "code", "message"},
			numbered(snap.Diagnostics, func(n int, d domain.Diagnostic) []any {
				return []any{rev, n, d.File, d.Severity, d.Code, d.Message}
			})},
	}
	for _, t := range tables {
		if _, err := tx.CopyFrom(ctx, pgx.Identifier{t.name}, t.columns, t.rows); err != nil {
			return err
		}
	}
	return nil
}

func list(words []string) []string {
	if words == nil {
		return []string{}
	}
	return words
}

func source[T any](items []T, row func(T) []any) pgx.CopyFromSource {
	return numbered(items, func(_ int, item T) []any { return row(item) })
}

func numbered[T any](items []T, row func(int, T) []any) pgx.CopyFromSource {
	return pgx.CopyFromSlice(len(items), func(i int) ([]any, error) { return row(i+1, items[i]), nil })
}

// CachedAnalyses returns the stored parse results among keys and marks them
// as used.
func (s *Store) CachedAnalyses(ctx context.Context, repoID int64, keys []string) (map[string]*domain.ParseResult, error) {
	rows, err := s.pool.Query(ctx, `
		UPDATE analysis_cache SET used_at = now() WHERE repository_id = $1 AND key = ANY($2) RETURNING key, result`, repoID, keys)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]*domain.ParseResult, len(keys))
	for rows.Next() {
		var key string
		var raw []byte
		if err := rows.Scan(&key, &raw); err != nil {
			return nil, err
		}
		var result domain.ParseResult
		if err := json.Unmarshal(raw, &result); err != nil {
			return nil, err
		}
		out[key] = &result
	}
	return out, rows.Err()
}

func (s *Store) CacheAnalysis(ctx context.Context, repoID int64, key string, result *domain.ParseResult) error {
	raw, err := json.Marshal(result)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `
		INSERT INTO analysis_cache(repository_id, key, result) VALUES ($1, $2, $3)
		ON CONFLICT (repository_id, key) DO UPDATE SET result = excluded.result, used_at = now()`, repoID, key, raw)
	return err
}
