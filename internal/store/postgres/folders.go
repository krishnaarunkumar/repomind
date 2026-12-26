package postgres

import (
	"context"

	"repomind/internal/domain"
)

// folderUses lists every import and call that crosses from one folder to
// another. A Go import names a package, which is one folder, so the file it
// resolves to always gives the right folder.
const folderUses = `WITH place AS (
		SELECT id, path, CASE WHEN strpos(path, '/') = 0 THEN '' ELSE regexp_replace(path, '/[^/]*$', '') END AS folder
		FROM files WHERE revision_id = $1
	), uses AS (
		SELECT a.folder AS source, b.folder AS target, 'imports' AS kind, 'confirmed' AS confidence, 'explicit_import' AS reason,
		  '' AS caller, b.path AS callee, '' AS callee_id, a.path AS file, i.line
		FROM imports i JOIN place a ON a.id = i.file_id JOIN place b ON b.id = i.resolved_file_id
		WHERE i.revision_id = $1 AND a.folder <> b.folder
		UNION ALL
		SELECT a.folder, b.folder, e.kind, e.confidence, e.reason,
		  COALESCE(c.qualified_name, ''), s.qualified_name, s.key, a.path, e.line
		FROM edges e
		JOIN place a ON a.id = e.file_id
		JOIN symbols s ON s.revision_id = e.revision_id AND s.id = e.dst_symbol_id
		JOIN place b ON b.id = s.file_id
		LEFT JOIN symbols c ON c.revision_id = e.revision_id AND c.id = e.src_symbol_id
		WHERE e.revision_id = $1 AND e.kind = 'calls' AND a.folder <> b.folder
	) `

// FolderMap summarises a revision by folder.
func (s *Store) FolderMap(ctx context.Context, rev int64) (domain.FolderMap, error) {
	var out domain.FolderMap
	rows, err := s.pool.Query(ctx, `
		SELECT CASE WHEN strpos(f.path, '/') = 0 THEN '' ELSE regexp_replace(f.path, '/[^/]*$', '') END AS folder,
		  count(*), sum(f.line_count), COALESCE(sum(n.functions), 0), COALESCE(sum(n.types), 0),
		  array_agg(DISTINCT f.language ORDER BY f.language)
		FROM files f
		LEFT JOIN (
			SELECT file_id, count(*) FILTER (WHERE kind IN ('function', 'method')) AS functions,
			  count(*) FILTER (WHERE kind IN ('class', 'interface', 'struct', 'enum', 'type')) AS types
			FROM symbols WHERE revision_id = $1 GROUP BY file_id
		) n ON n.file_id = f.id
		WHERE f.revision_id = $1 GROUP BY folder ORDER BY folder`, rev)
	out.Folders, err = collect(rows, err, func(f *domain.Folder) []any {
		return []any{&f.Path, &f.Files, &f.Lines, &f.Functions, &f.Types, &f.Languages}
	})
	if err != nil {
		return out, err
	}
	rows, err = s.pool.Query(ctx, folderUses+`
		SELECT source, target, count(*) FILTER (WHERE kind = 'imports'),
		  count(*) FILTER (WHERE kind = 'calls' AND confidence = 'confirmed'),
		  count(*) FILTER (WHERE kind = 'calls' AND confidence = 'probable')
		FROM uses GROUP BY source, target ORDER BY source, target`, rev)
	out.Links, err = collect(rows, err, func(l *domain.FolderLink) []any {
		return []any{&l.Source, &l.Target, &l.Imports, &l.ConfirmedCalls, &l.ProbableCalls}
	})
	return out, err
}

// FolderEvidence lists what links two folders, confirmed evidence first, with
// the total before the limit.
func (s *Store) FolderEvidence(ctx context.Context, rev int64, source, target string, limit int) (domain.FolderEvidence, error) {
	var out domain.FolderEvidence
	if err := s.pool.QueryRow(ctx, folderUses+`SELECT count(*) FROM uses WHERE source = $2 AND target = $3`,
		rev, source, target).Scan(&out.Total); err != nil {
		return out, err
	}
	rows, err := s.pool.Query(ctx, folderUses+`
		SELECT kind, confidence, reason, caller, callee, callee_id, file, line FROM uses
		WHERE source = $2 AND target = $3
		ORDER BY confidence, kind, file, line, callee LIMIT $4`, rev, source, target, limit)
	out.Uses, err = collect(rows, err, func(u *domain.FolderUse) []any {
		return []any{&u.Kind, &u.Confidence, &u.Reason, &u.Caller, &u.Callee, &u.CalleeID, &u.File, &u.Line}
	})
	return out, err
}
