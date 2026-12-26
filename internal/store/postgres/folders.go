package postgres

import (
	"context"

	"repomind/internal/domain"
)

// folderOf is the directory of a path, or an empty text for the root.
const folderOf = `CASE WHEN strpos(path, '/') = 0 THEN '' ELSE regexp_replace(path, '/[^/]*$', '') END`

// folderUses lists every import and call that crosses from one folder to
// another. A Go import names a package, which is one folder, so the file it
// resolves to always gives the right folder.
var folderUses = usesBetween(folderOf, "true")

// fileUses does the same for files. A Go import does not say which file of the
// package is used, so it is no evidence for a link to one of them.
var fileUses = usesBetween("path", "b.language <> 'go'")

func usesBetween(place, imports string) string {
	return `WITH place AS (
		SELECT id, path, language, ` + place + ` AS name, ` + folderOf + ` AS folder FROM files WHERE revision_id = $1
	), uses AS (
		SELECT a.name AS source, b.name AS target, a.folder AS source_folder, b.folder AS target_folder,
		  'imports' AS kind, 'confirmed' AS confidence, 'explicit_import' AS reason,
		  '' AS caller, b.path AS callee, '' AS callee_id, a.path AS file, i.line
		FROM imports i JOIN place a ON a.id = i.file_id JOIN place b ON b.id = i.resolved_file_id
		WHERE i.revision_id = $1 AND a.name <> b.name AND ` + imports + `
		UNION ALL
		SELECT a.name, b.name, a.folder, b.folder, e.kind, e.confidence, e.reason,
		  COALESCE(c.qualified_name, ''), s.qualified_name, s.key, a.path, e.line
		FROM edges e
		JOIN place a ON a.id = e.file_id
		JOIN symbols s ON s.revision_id = e.revision_id AND s.id = e.dst_symbol_id
		JOIN place b ON b.id = s.file_id
		LEFT JOIN symbols c ON c.revision_id = e.revision_id AND c.id = e.src_symbol_id
		WHERE e.revision_id = $1 AND e.kind = 'calls' AND a.name <> b.name
	) `
}

// The parts of a query that counts links. Both maps count the same way.
const (
	linkCounts = `SELECT source, target, count(*) FILTER (WHERE kind = 'imports'),
	count(*) FILTER (WHERE kind = 'calls' AND confidence = 'confirmed'),
	count(*) FILTER (WHERE kind = 'calls' AND confidence = 'probable') FROM uses `
	perLink = ` GROUP BY source, target ORDER BY source, target`
)

func linkFields(l *domain.FolderLink) []any {
	return []any{&l.Source, &l.Target, &l.Imports, &l.ConfirmedCalls, &l.ProbableCalls}
}

// declared counts the functions and types of each file.
const declared = `(
	SELECT file_id, count(*) FILTER (WHERE kind IN ('function', 'method')) AS functions,
	  count(*) FILTER (WHERE kind IN ('class', 'interface', 'struct', 'enum', 'type')) AS types
	FROM symbols WHERE revision_id = $1 GROUP BY file_id)`

// FolderMap summarises a revision by folder.
func (s *Store) FolderMap(ctx context.Context, rev int64) (domain.FolderMap, error) {
	var out domain.FolderMap
	rows, err := s.pool.Query(ctx, `
		SELECT `+folderOf+` AS folder, count(*), sum(f.line_count), COALESCE(sum(n.functions), 0), COALESCE(sum(n.types), 0),
		  array_agg(DISTINCT f.language ORDER BY f.language)
		FROM files f LEFT JOIN `+declared+` n ON n.file_id = f.id
		WHERE f.revision_id = $1 GROUP BY folder ORDER BY folder`, rev)
	out.Folders, err = collect(rows, err, func(f *domain.Folder) []any {
		return []any{&f.Path, &f.Files, &f.Lines, &f.Functions, &f.Types, &f.Languages}
	})
	if err != nil {
		return out, err
	}
	rows, err = s.pool.Query(ctx, folderUses+linkCounts+perLink, rev)
	out.Links, err = collect(rows, err, linkFields)
	return out, err
}

// FileMap summarises the files directly inside a folder. Users are counted in
// the whole revision, links only between these files.
func (s *Store) FileMap(ctx context.Context, rev int64, folder string) (domain.FileMap, error) {
	var out domain.FileMap
	rows, err := s.pool.Query(ctx, fileUses+`, users AS (
			SELECT target, count(DISTINCT source) AS everywhere,
			  count(DISTINCT source) FILTER (WHERE source_folder <> $2) AS outside
			FROM uses WHERE target_folder = $2 AND confidence = 'confirmed' GROUP BY target)
		SELECT f.path, f.language, f.parse_status = 'parsed', f.line_count, COALESCE(n.functions, 0), COALESCE(n.types, 0),
		  COALESCE(u.everywhere, 0), COALESCE(u.outside, 0)
		FROM files f JOIN place p ON p.id = f.id
		LEFT JOIN `+declared+` n ON n.file_id = f.id
		LEFT JOIN users u ON u.target = f.path
		WHERE f.revision_id = $1 AND p.folder = $2 ORDER BY f.path`, rev, folder)
	out.Files, err = collect(rows, err, func(f *domain.SourceFile) []any {
		return []any{&f.Path, &f.Language, &f.Parsed, &f.Lines, &f.Functions, &f.Types, &f.Users, &f.OutsideUsers}
	})
	if err != nil {
		return out, err
	}
	rows, err = s.pool.Query(ctx, fileUses+linkCounts+`WHERE source_folder = $2 AND target_folder = $2`+perLink, rev, folder)
	out.Links, err = collect(rows, err, linkFields)
	return out, err
}

// FileSymbols lists the declarations of a file from top to bottom, with the
// number of calls to each. A function that calls itself does not count.
func (s *Store) FileSymbols(ctx context.Context, rev int64, path string, limit int) (domain.FileSymbols, error) {
	var out domain.FileSymbols
	var file int64
	err := s.pool.QueryRow(ctx, `
		SELECT f.id, (SELECT count(*) FROM symbols s WHERE s.revision_id = $1 AND s.file_id = f.id)
		FROM files f WHERE f.revision_id = $1 AND f.path = $2`, rev, path).Scan(&file, &out.Total)
	if err != nil {
		return out, notFound(err)
	}
	rows, err := s.pool.Query(ctx, `
		SELECT `+symbolColumns+`, COALESCE(c.confirmed, 0), COALESCE(c.probable, 0)
		FROM symbols s `+symbolJoins+`
		LEFT JOIN (
			SELECT dst_symbol_id, count(*) FILTER (WHERE confidence = 'confirmed') AS confirmed,
			  count(*) FILTER (WHERE confidence = 'probable') AS probable
			FROM edges WHERE revision_id = $1 AND kind = 'calls' AND src_symbol_id IS DISTINCT FROM dst_symbol_id
			GROUP BY dst_symbol_id
		) c ON c.dst_symbol_id = s.id
		WHERE s.revision_id = $1 AND s.file_id = $2 ORDER BY s.start_line, s.id LIMIT $3`, rev, file, limit)
	out.Symbols, err = collect(rows, err, func(f *domain.FileSymbol) []any {
		return append(symbolFields(&f.Symbol), &f.ConfirmedCalls, &f.ProbableCalls)
	})
	return out, err
}

// FolderEvidence lists what links two folders, confirmed evidence first, with
// the total before the limit.
func (s *Store) FolderEvidence(ctx context.Context, rev int64, source, target string, limit int) (domain.FolderEvidence, error) {
	return s.evidence(ctx, folderUses, rev, source, target, limit)
}

// FileEvidence does the same for two files.
func (s *Store) FileEvidence(ctx context.Context, rev int64, source, target string, limit int) (domain.FolderEvidence, error) {
	return s.evidence(ctx, fileUses, rev, source, target, limit)
}

func (s *Store) evidence(ctx context.Context, uses string, rev int64, source, target string, limit int) (domain.FolderEvidence, error) {
	var out domain.FolderEvidence
	if err := s.pool.QueryRow(ctx, uses+`SELECT count(*) FROM uses WHERE source = $2 AND target = $3`,
		rev, source, target).Scan(&out.Total); err != nil {
		return out, err
	}
	rows, err := s.pool.Query(ctx, uses+`
		SELECT kind, confidence, reason, caller, callee, callee_id, file, line FROM uses
		WHERE source = $2 AND target = $3
		ORDER BY confidence, kind, file, line, callee LIMIT $4`, rev, source, target, limit)
	out.Uses, err = collect(rows, err, func(u *domain.FolderUse) []any {
		return []any{&u.Kind, &u.Confidence, &u.Reason, &u.Caller, &u.Callee, &u.CalleeID, &u.File, &u.Line}
	})
	return out, err
}
