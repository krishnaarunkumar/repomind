package postgres

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5"

	"repomind/internal/domain"
)

const symbolColumns = `s.id, s.key, s.file_id, s.kind, s.name, s.qualified_name, s.ordinal, COALESCE(p.qualified_name, ''),
	s.parent_id, s.content_hash, s.start_line, s.end_line, s.signature, s.doc, f.path, f.language`

const symbolJoins = `JOIN files f ON f.revision_id = s.revision_id AND f.id = s.file_id
	LEFT JOIN symbols p ON p.revision_id = s.revision_id AND p.id = s.parent_id`

func symbolFields(s *domain.Symbol) []any {
	return []any{&s.ID, &s.Key, &s.FileID, &s.Kind, &s.Name, &s.QualifiedName, &s.Ordinal, &s.ParentQualifiedName,
		&s.ParentSymbolID, &s.ContentHash, &s.StartLine, &s.EndLine, &s.Signature, &s.Doc, &s.File, &s.Language}
}

// collect scans every row, always returning a non-nil slice.
func collect[T any](rows pgx.Rows, err error, fields func(*T) []any) ([]T, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]T, 0)
	for rows.Next() {
		var item T
		if err := rows.Scan(fields(&item)...); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) Files(ctx context.Context, rev int64) ([]domain.FileMeta, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, path, language, content_hash, size_bytes, line_count, parse_status
		FROM files WHERE revision_id = $1 ORDER BY id`, rev)
	return collect(rows, err, func(f *domain.FileMeta) []any {
		return []any{&f.ID, &f.RelPath, &f.Language, &f.ContentHash, &f.SizeBytes, &f.LineCount, &f.ParseStatus}
	})
}

func (s *Store) Symbols(ctx context.Context, rev int64) ([]domain.Symbol, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+symbolColumns+` FROM symbols s `+symbolJoins+` WHERE s.revision_id = $1 ORDER BY s.id`, rev)
	return collect(rows, err, symbolFields)
}

func (s *Store) Symbol(ctx context.Context, rev int64, key string) (domain.Symbol, error) {
	var sym domain.Symbol
	err := s.pool.QueryRow(ctx, `SELECT `+symbolColumns+` FROM symbols s `+symbolJoins+` WHERE s.revision_id = $1 AND s.key = $2`, rev, key).
		Scan(symbolFields(&sym)...)
	return sym, notFound(err)
}

// SymbolPage lists symbols whose id is above after, with the total match count.
func (s *Store) SymbolPage(ctx context.Context, rev int64, kind domain.SymbolKind, query string, limit int, after int64) ([]domain.Symbol, int, error) {
	const filter = `s.revision_id = $1 AND ($2 = '' OR s.kind = $2)
		AND ($3 = '' OR lower(s.name) LIKE $3 OR lower(s.qualified_name) LIKE $3)`
	pattern := ""
	if query != "" {
		pattern = "%" + escapeLike(strings.ToLower(query)) + "%"
	}
	var total int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM symbols s WHERE `+filter, rev, kind, pattern).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.pool.Query(ctx, `SELECT `+symbolColumns+` FROM symbols s `+symbolJoins+`
		WHERE `+filter+` AND s.id > $4 ORDER BY s.id LIMIT $5`, rev, kind, pattern, after, limit)
	symbols, err := collect(rows, err, symbolFields)
	return symbols, total, err
}

func (s *Store) Edges(ctx context.Context, rev int64) ([]domain.Edge, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT e.id, e.kind, e.confidence, e.reason, e.src_symbol_id, e.dst_symbol_id, e.dst_external, e.file_id, e.line, e.col,
		  COALESCE(ss.qualified_name, ''), COALESCE(ds.qualified_name, ''), f.path, COALESCE(df.path, '')
		FROM edges e
		JOIN files f ON f.revision_id = e.revision_id AND f.id = e.file_id
		LEFT JOIN symbols ss ON ss.revision_id = e.revision_id AND ss.id = e.src_symbol_id
		LEFT JOIN symbols ds ON ds.revision_id = e.revision_id AND ds.id = e.dst_symbol_id
		LEFT JOIN files df ON df.revision_id = ds.revision_id AND df.id = ds.file_id
		WHERE e.revision_id = $1 ORDER BY e.id`, rev)
	return collect(rows, err, func(e *domain.Edge) []any {
		return []any{&e.ID, &e.Kind, &e.Confidence, &e.Reason, &e.SrcSymbolID, &e.DstSymbolID, &e.DstExternal, &e.FileID, &e.Line, &e.Col,
			&e.SrcQN, &e.DstQN, &e.SrcFile, &e.DstFile}
	})
}

func (s *Store) UnresolvedCalls(ctx context.Context, rev int64) ([]domain.CallSite, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT c.id, c.file_id, c.enclosing_symbol_id, c.callee, c.line, c.col, c.resolution, c.resolution_reason, f.path, f.language
		FROM call_sites c JOIN files f ON f.revision_id = c.revision_id AND f.id = c.file_id
		WHERE c.revision_id = $1 AND c.resolution = 'unresolved' ORDER BY c.id`, rev)
	return collect(rows, err, func(c *domain.CallSite) []any {
		return []any{&c.ID, &c.FileID, &c.EnclosingSymbolID, &c.Callee, &c.Line, &c.Col, &c.Resolution, &c.ResolutionReason, &c.File, &c.Language}
	})
}

func (s *Store) Diagnostics(ctx context.Context, rev int64) ([]domain.Diagnostic, error) {
	rows, err := s.pool.Query(ctx, `SELECT file, severity, code, message FROM diagnostics WHERE revision_id = $1 ORDER BY id`, rev)
	return collect(rows, err, func(d *domain.Diagnostic) []any { return []any{&d.File, &d.Severity, &d.Code, &d.Message} })
}

func (s *Store) FileImports(ctx context.Context, rev, fileID int64) ([]domain.ImportRecord, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT i.id, i.file_id, i.raw_path, i.imported_name, i.alias, i.resolved_file_id, COALESCE(f.path, ''), i.line
		FROM imports i LEFT JOIN files f ON f.revision_id = i.revision_id AND f.id = i.resolved_file_id
		WHERE i.revision_id = $1 AND i.file_id = $2 ORDER BY i.id`, rev, fileID)
	return collect(rows, err, func(i *domain.ImportRecord) []any {
		return []any{&i.ID, &i.FileID, &i.RawPath, &i.ImportedName, &i.Alias, &i.ResolvedFileID, &i.ResolvedFile, &i.Line}
	})
}

func (s *Store) Callers(ctx context.Context, rev, symbolID int64) ([]domain.RelatedSymbol, error) {
	return s.related(ctx, "s.id = e.src_symbol_id", "e.dst_symbol_id", rev, symbolID)
}

func (s *Store) Callees(ctx context.Context, rev, symbolID int64) ([]domain.RelatedSymbol, error) {
	return s.related(ctx, "s.id = e.dst_symbol_id", "e.src_symbol_id", rev, symbolID)
}

func (s *Store) related(ctx context.Context, join, anchor string, rev, symbolID int64) ([]domain.RelatedSymbol, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT `+symbolColumns+`, e.confidence, e.reason, cf.path, e.line
		FROM edges e
		JOIN symbols s ON s.revision_id = e.revision_id AND `+join+` `+symbolJoins+`
		JOIN files cf ON cf.revision_id = e.revision_id AND cf.id = e.file_id
		WHERE e.revision_id = $1 AND `+anchor+` = $2 AND e.kind = 'calls'
		ORDER BY e.confidence, cf.path, e.line, s.id`, rev, symbolID)
	out, err := collect(rows, err, func(r *domain.RelatedSymbol) []any {
		return append(symbolFields(&r.Symbol), &r.Confidence, &r.Reason, &r.CallFile, &r.CallLine)
	})
	for i := range out {
		out[i].File, out[i].Line = out[i].Symbol.File, out[i].Symbol.StartLine
	}
	return out, err
}

// SearchText runs a tsquery built from plain alphanumeric words.
func (s *Store) SearchText(ctx context.Context, rev int64, tsquery string, limit int) ([]domain.SearchResult, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT `+symbolColumns+`, ts_rank(s.search, q)::float8 AS rank, 'full_text'
		FROM to_tsquery('simple', $2) q, symbols s `+symbolJoins+`
		WHERE s.revision_id = $1 AND s.search @@ q ORDER BY rank DESC, s.id LIMIT $3`, rev, tsquery, limit)
	return collect(rows, err, searchFields)
}

// SearchSubstring finds text that word search misses, such as the middle of a
// name.
func (s *Store) SearchSubstring(ctx context.Context, rev int64, query string, limit int) ([]domain.SearchResult, error) {
	lower := strings.ToLower(query)
	rows, err := s.pool.Query(ctx, `
		SELECT `+symbolColumns+`, 0::float8,
		  CASE WHEN lower(s.name) LIKE $2 THEN 'name_match' ELSE 'signature_or_doc_match' END
		FROM symbols s `+symbolJoins+`
		WHERE s.revision_id = $1 AND (lower(s.name) LIKE $2 OR lower(s.qualified_name) LIKE $2
		  OR lower(s.signature) LIKE $2 OR lower(s.doc) LIKE $2)
		ORDER BY CASE WHEN lower(s.name) = $3 THEN 0 WHEN lower(s.name) LIKE $4 THEN 1 WHEN lower(s.name) LIKE $2 THEN 2
		  WHEN lower(s.qualified_name) LIKE $2 THEN 3 ELSE 4 END, s.id
		LIMIT $5`, rev, "%"+escapeLike(lower)+"%", lower, escapeLike(lower)+"%", limit)
	return collect(rows, err, searchFields)
}

func searchFields(r *domain.SearchResult) []any {
	return append(symbolFields(&r.Symbol), &r.Score, &r.MatchReason)
}

func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}
