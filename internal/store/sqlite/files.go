package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"repomind/internal/domain"
)

func (s *Store) ListFiles(ctx context.Context, repoID int64) ([]domain.FileMeta, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, repo_id, rel_path, language, content_hash, size_bytes, parse_status, line_count, updated_at
		FROM files WHERE repo_id = ? ORDER BY rel_path`, repoID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	files := make([]domain.FileMeta, 0)
	for rows.Next() {
		var f domain.FileMeta
		var updated string
		if err := rows.Scan(&f.ID, &f.RepoID, &f.RelPath, &f.Language, &f.ContentHash, &f.SizeBytes, &f.ParseStatus, &f.LineCount, &updated); err != nil {
			return nil, err
		}
		f.UpdatedAt = parseTime(updated)
		files = append(files, f)
	}
	return files, rows.Err()
}

func (s *Store) DeleteFile(ctx context.Context, fileID int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM files WHERE id = ?`, fileID)
	return err
}

// SaveFileAnalysis persists one file and its extracted symbols, imports and call
// sites atomically. Existing data for that file is replaced.
func (s *Store) SaveFileAnalysis(ctx context.Context, repoID int64, meta domain.FileMeta, result *domain.ParseResult) (int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	status := meta.ParseStatus
	if status == "" {
		status = "parsed"
	}
	now := dbTime(time.Now())
	var fileID int64
	err = tx.QueryRowContext(ctx, `
		INSERT INTO files(repo_id, rel_path, language, content_hash, size_bytes, parse_status, line_count, updated_at)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(repo_id, rel_path) DO UPDATE SET
		  language = excluded.language, content_hash = excluded.content_hash, size_bytes = excluded.size_bytes,
		  parse_status = excluded.parse_status, line_count = excluded.line_count, updated_at = excluded.updated_at
		RETURNING id`,
		repoID, meta.RelPath, meta.Language, meta.ContentHash, meta.SizeBytes, status, meta.LineCount, now).Scan(&fileID)
	if err != nil {
		return 0, err
	}

	// Edges owned by the old file go first; deleting symbols cascades dependent edges.
	if _, err := tx.ExecContext(ctx, `DELETE FROM edges WHERE file_id = ?`, fileID); err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM call_sites WHERE file_id = ?`, fileID); err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM imports WHERE file_id = ?`, fileID); err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM symbols WHERE file_id = ?`, fileID); err != nil {
		return 0, err
	}
	if result == nil {
		return fileID, tx.Commit()
	}

	symbols := append([]domain.Symbol(nil), result.Symbols...)
	sort.SliceStable(symbols, func(i, j int) bool {
		if symbols[i].StartLine != symbols[j].StartLine {
			return symbols[i].StartLine < symbols[j].StartLine
		}
		return symbols[i].QualifiedName < symbols[j].QualifiedName
	})
	declared := make(map[string][]declaration, len(symbols))
	ordinals := make(map[string]int, len(symbols))
	ids := make([]int64, len(symbols))
	for i, sym := range symbols {
		if sym.Kind == "" {
			sym.Kind = domain.KindFunction
		}
		identity := string(sym.Kind) + "\x00" + sym.QualifiedName
		ordinal := ordinals[identity]
		ordinals[identity]++
		err := tx.QueryRowContext(ctx, `
			INSERT INTO symbols(repo_id, file_id, kind, name, qualified_name, ordinal, parent_qualified_name, start_line, end_line, signature, doc, bases, assigned_attributes, rebound)
			VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			RETURNING id`,
			repoID, fileID, sym.Kind, sym.Name, sym.QualifiedName, ordinal, sym.ParentQualifiedName, sym.StartLine, sym.EndLine, sym.Signature, sym.Doc,
			encodeList(sym.Bases), encodeList(sym.AssignedAttributes), boolInt(sym.Rebound)).Scan(&ids[i])
		if err != nil {
			return 0, err
		}
		declared[sym.QualifiedName] = append(declared[sym.QualifiedName], declaration{id: ids[i], start: sym.StartLine, end: sym.EndLine})
	}
	for i, sym := range symbols {
		if sym.ParentQualifiedName == "" {
			continue
		}
		parentID, ok := enclosingDeclaration(declared[sym.ParentQualifiedName], sym.StartLine)
		if !ok {
			err := tx.QueryRowContext(ctx, `
				SELECT id FROM symbols
				WHERE repo_id = ? AND qualified_name = ? AND kind IN (?, ?)
				ORDER BY id LIMIT 1`,
				repoID, sym.ParentQualifiedName, domain.KindType, domain.KindClass).Scan(&parentID)
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			if err != nil {
				return 0, err
			}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE symbols SET parent_symbol_id = ? WHERE id = ?`, parentID, ids[i]); err != nil {
			return 0, err
		}
	}
	for _, imp := range result.Imports {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO imports(file_id, raw_path, imported_name, alias, line) VALUES(?, ?, ?, ?, ?)`,
			fileID, imp.RawPath, imp.ImportedName, imp.Alias, imp.Line); err != nil {
			return 0, err
		}
	}
	for _, call := range result.Calls {
		// Calls at file scope have no enclosing symbol but are still kept.
		var enclosing any
		if call.EnclosingQN != "" {
			id, ok := enclosingDeclaration(declared[call.EnclosingQN], call.Line)
			if !ok {
				return 0, fmt.Errorf("call at %s:%d names unknown enclosing symbol %q", meta.RelPath, call.Line, call.EnclosingQN)
			}
			enclosing = id
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO call_sites(repo_id, file_id, enclosing_symbol_id, callee, local, line, col, hint, binding)
			VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			repoID, fileID, enclosing, call.Callee, boolInt(call.Local), call.Line, call.Col, call.Hint, call.Binding); err != nil {
			return 0, err
		}
	}
	return fileID, tx.Commit()
}

type declaration struct {
	id         int64
	start, end int
}

// enclosingDeclaration picks the declaration whose lines contain line. The
// innermost match wins; the first declaration is used when none contains it,
// as happens for Go methods, which sit outside their receiver type.
func enclosingDeclaration(candidates []declaration, line int) (int64, bool) {
	if len(candidates) == 0 {
		return 0, false
	}
	best := candidates[0]
	found := false
	for _, c := range candidates {
		if line < c.start || line > c.end {
			continue
		}
		if !found || c.end-c.start < best.end-best.start {
			best, found = c, true
		}
	}
	return best.id, true
}

func encodeList(items []string) string {
	if len(items) == 0 {
		return "[]"
	}
	raw, _ := json.Marshal(items) // A string slice always marshals.
	return string(raw)
}

func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

// LinkParents resolves parent_symbol_id for symbols whose parent was declared
// in a file persisted after the child (for example methods split across files
// in the same package).
func (s *Store) LinkParents(ctx context.Context, repoID int64) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE symbols AS child
		SET parent_symbol_id = (
			SELECT parent.id FROM symbols AS parent
			WHERE parent.repo_id = child.repo_id
			  AND parent.qualified_name = child.parent_qualified_name
			  AND parent.kind IN ('type', 'class')
			ORDER BY parent.id LIMIT 1
		)
		WHERE child.repo_id = ? AND child.parent_symbol_id IS NULL AND child.parent_qualified_name != ''
		  AND EXISTS (
			SELECT 1 FROM symbols AS parent
			WHERE parent.repo_id = child.repo_id
			  AND parent.qualified_name = child.parent_qualified_name
			  AND parent.kind IN ('type', 'class')
		  )`, repoID)
	return err
}

func (s *Store) SymbolsByRepo(ctx context.Context, repoID int64) ([]domain.Symbol, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT s.id, s.repo_id, s.file_id, s.kind, s.name, s.qualified_name, s.ordinal,
		  COALESCE(p.qualified_name, ''), s.parent_symbol_id, s.start_line, s.end_line,
		  s.signature, s.doc, f.rel_path, f.language, s.bases, s.assigned_attributes, s.rebound
		FROM symbols s
		JOIN files f ON f.id = s.file_id
		LEFT JOIN symbols p ON p.id = s.parent_symbol_id
		WHERE s.repo_id = ?
		ORDER BY f.rel_path, s.start_line, s.id`, repoID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]domain.Symbol, 0)
	for rows.Next() {
		var sym domain.Symbol
		var kind, bases, assigned string
		var parentID sql.NullInt64
		if err := rows.Scan(&sym.ID, &sym.RepoID, &sym.FileID, &kind, &sym.Name, &sym.QualifiedName, &sym.Ordinal,
			&sym.ParentQualifiedName, &parentID, &sym.StartLine, &sym.EndLine,
			&sym.Signature, &sym.Doc, &sym.File, &sym.Language, &bases, &assigned, &sym.Rebound); err != nil {
			return nil, err
		}
		sym.Kind = domain.SymbolKind(kind)
		if err := errors.Join(json.Unmarshal([]byte(bases), &sym.Bases), json.Unmarshal([]byte(assigned), &sym.AssignedAttributes)); err != nil {
			return nil, fmt.Errorf("decode class evidence for %s: %w", sym.QualifiedName, err)
		}
		if parentID.Valid {
			v := parentID.Int64
			sym.ParentSymbolID = &v
		}
		out = append(out, sym)
	}
	return out, rows.Err()
}

func (s *Store) ImportsByRepo(ctx context.Context, repoID int64) ([]domain.ImportRecord, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT i.id, f.repo_id, i.file_id, i.raw_path, i.imported_name, i.alias, i.resolved_file_id, i.line
		FROM imports i JOIN files f ON f.id = i.file_id
		WHERE f.repo_id = ?
		ORDER BY i.file_id, i.line, i.id`, repoID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]domain.ImportRecord, 0)
	for rows.Next() {
		var imp domain.ImportRecord
		var resolved sql.NullInt64
		if err := rows.Scan(&imp.ID, &imp.RepoID, &imp.FileID, &imp.RawPath, &imp.ImportedName, &imp.Alias, &resolved, &imp.Line); err != nil {
			return nil, err
		}
		if resolved.Valid {
			v := resolved.Int64
			imp.ResolvedFileID = &v
		}
		out = append(out, imp)
	}
	return out, rows.Err()
}

func (s *Store) CallSitesByRepo(ctx context.Context, repoID int64) ([]domain.CallSite, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT c.id, c.repo_id, c.file_id, c.enclosing_symbol_id, COALESCE(s.qualified_name, ''),
		  c.callee, c.local, c.line, c.col, c.hint, c.binding, c.resolution, c.resolution_reason, f.rel_path, f.language
		FROM call_sites c
		JOIN files f ON f.id = c.file_id
		LEFT JOIN symbols s ON s.id = c.enclosing_symbol_id
		WHERE c.repo_id = ?
		ORDER BY c.file_id, c.line, c.col, c.id`, repoID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]domain.CallSite, 0)
	for rows.Next() {
		var c domain.CallSite
		var enclosing sql.NullInt64
		var local int
		if err := rows.Scan(&c.ID, &c.RepoID, &c.FileID, &enclosing, &c.EnclosingQN,
			&c.Callee, &local, &c.Line, &c.Col, &c.Hint,
			&c.Binding, &c.Resolution, &c.ResolutionReason, &c.File, &c.Language); err != nil {
			return nil, err
		}
		if enclosing.Valid {
			v := enclosing.Int64
			c.EnclosingSymbolID = &v
		}
		c.Local = local != 0
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) EdgesByRepo(ctx context.Context, repoID int64) ([]domain.Edge, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT e.id, e.repo_id, e.src_symbol_id, e.src_file_id, e.dst_symbol_id, e.dst_external,
		  e.kind, e.confidence, e.reason, e.file_id, e.line, e.col,
		  COALESCE(ss.qualified_name, ''), COALESCE(ds.qualified_name, ''),
		  COALESCE(sf.rel_path, cf.rel_path), COALESCE(df.rel_path, ''),
		  COALESCE(ss.start_line, 0), COALESCE(ds.start_line, 0)
		FROM edges e
		JOIN files cf ON cf.id = e.file_id
		LEFT JOIN symbols ss ON ss.id = e.src_symbol_id
		LEFT JOIN symbols ds ON ds.id = e.dst_symbol_id
		LEFT JOIN files sf ON sf.id = ss.file_id
		LEFT JOIN files df ON df.id = ds.file_id
		WHERE e.repo_id = ?
		ORDER BY e.id`, repoID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]domain.Edge, 0)
	for rows.Next() {
		var e domain.Edge
		var srcID, dstID sql.NullInt64
		var dstExt sql.NullString
		var kind, conf string
		if err := rows.Scan(&e.ID, &e.RepoID, &srcID, &e.SrcFileID, &dstID, &dstExt,
			&kind, &conf, &e.Reason, &e.FileID, &e.Line, &e.Col,
			&e.SrcQN, &e.DstQN, &e.SrcFile, &e.DstFile, &e.SrcLine, &e.DstLine); err != nil {
			return nil, err
		}
		e.Kind = domain.RelationKind(kind)
		e.Confidence = domain.Confidence(conf)
		if srcID.Valid {
			v := srcID.Int64
			e.SrcSymbolID = &v
		}
		if dstID.Valid {
			v := dstID.Int64
			e.DstSymbolID = &v
		}
		if dstExt.Valid {
			v := dstExt.String
			e.DstExternal = &v
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// SaveResolution replaces derived edges for a repo, records resolved local
// imports, and refreshes the FTS index in the same transaction.
func (s *Store) SaveResolution(ctx context.Context, repoID int64, res domain.Resolution) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	for importID, fileID := range res.ImportFiles {
		if _, err := tx.ExecContext(ctx, `UPDATE imports SET resolved_file_id = ? WHERE id = ? AND file_id IN (SELECT id FROM files WHERE repo_id = ?)`, fileID, importID, repoID); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM edges WHERE repo_id = ?`, repoID); err != nil {
		return err
	}
	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO edges(repo_id, src_symbol_id, src_file_id, dst_symbol_id, dst_external, kind, confidence, reason, file_id, line, col)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, e := range res.Edges {
		var src, dst any
		if e.SrcSymbolID != nil {
			src = *e.SrcSymbolID
		}
		if e.DstSymbolID != nil {
			dst = *e.DstSymbolID
		}
		var dstExt any
		if e.DstExternal != nil {
			dstExt = *e.DstExternal
		}
		srcFileID := e.SrcFileID
		if srcFileID == 0 {
			srcFileID = e.FileID
		}
		if _, err := stmt.ExecContext(ctx, repoID, src, srcFileID, dst, dstExt, e.Kind, e.Confidence, e.Reason, e.FileID, e.Line, e.Col); err != nil {
			return err
		}
	}
	outcome, err := tx.PrepareContext(ctx, `UPDATE call_sites SET resolution = ?, resolution_reason = ? WHERE id = ? AND repo_id = ?`)
	if err != nil {
		return err
	}
	defer outcome.Close()
	for callID, o := range res.Calls {
		if _, err := outcome.ExecContext(ctx, o.Resolution, o.Reason, callID, repoID); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM symbols_fts WHERE symbol_id IN (SELECT id FROM symbols WHERE repo_id = ?)`, repoID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO symbols_fts(symbol_id, code_text)
		SELECT id, name || ' ' || qualified_name || ' ' || replace(qualified_name, '.', ' ') || ' ' || signature || ' ' || doc
		FROM symbols WHERE repo_id = ?`, repoID); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) GetSymbol(ctx context.Context, symbolID int64) (domain.Symbol, error) {
	var sym domain.Symbol
	var kind string
	var parentID sql.NullInt64
	err := s.db.QueryRowContext(ctx, `
		SELECT s.id, s.repo_id, s.file_id, s.kind, s.name, s.qualified_name, s.ordinal,
		  COALESCE(p.qualified_name, ''), s.parent_symbol_id, s.start_line, s.end_line,
		  s.signature, s.doc, f.rel_path, f.language
		FROM symbols s
		JOIN files f ON f.id = s.file_id
		LEFT JOIN symbols p ON p.id = s.parent_symbol_id
		WHERE s.id = ?`, symbolID).Scan(
		&sym.ID, &sym.RepoID, &sym.FileID, &kind, &sym.Name, &sym.QualifiedName, &sym.Ordinal,
		&sym.ParentQualifiedName, &parentID, &sym.StartLine, &sym.EndLine,
		&sym.Signature, &sym.Doc, &sym.File, &sym.Language)
	if errors.Is(err, sql.ErrNoRows) {
		return sym, ErrNotFound
	}
	if err != nil {
		return sym, err
	}
	sym.Kind = domain.SymbolKind(kind)
	if parentID.Valid {
		v := parentID.Int64
		sym.ParentSymbolID = &v
	}
	return sym, nil
}

func (s *Store) SymbolPage(ctx context.Context, repoID int64, kind, query string, limit int, cursor int64) ([]domain.Symbol, string, int, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	where := []string{"s.repo_id = ?", "s.id > ?"}
	args := []any{repoID, cursor}
	if kind != "" {
		where = append(where, "s.kind = ?")
		args = append(args, kind)
	}
	if query != "" {
		pattern := "%" + escapeLike(strings.ToLower(query)) + "%"
		where = append(where, `(lower(s.name) LIKE ? ESCAPE '\' OR lower(s.qualified_name) LIKE ? ESCAPE '\')`)
		args = append(args, pattern, pattern)
	}
	clause := strings.Join(where, " AND ")
	rows, err := s.db.QueryContext(ctx, `
		SELECT s.id, s.repo_id, s.file_id, s.kind, s.name, s.qualified_name, s.ordinal,
		  COALESCE(p.qualified_name, ''), s.parent_symbol_id, s.start_line, s.end_line,
		  s.signature, s.doc, f.rel_path, f.language
		FROM symbols s JOIN files f ON f.id = s.file_id
		LEFT JOIN symbols p ON p.id = s.parent_symbol_id
		WHERE `+clause+` ORDER BY s.id LIMIT ?`, append(args, limit+1)...)
	if err != nil {
		return nil, "", 0, err
	}
	defer rows.Close()
	out := make([]domain.Symbol, 0, limit)
	for rows.Next() {
		var sym domain.Symbol
		var k string
		var parentID sql.NullInt64
		if err := rows.Scan(&sym.ID, &sym.RepoID, &sym.FileID, &k, &sym.Name, &sym.QualifiedName, &sym.Ordinal,
			&sym.ParentQualifiedName, &parentID, &sym.StartLine, &sym.EndLine,
			&sym.Signature, &sym.Doc, &sym.File, &sym.Language); err != nil {
			return nil, "", 0, err
		}
		sym.Kind = domain.SymbolKind(k)
		if parentID.Valid {
			v := parentID.Int64
			sym.ParentSymbolID = &v
		}
		out = append(out, sym)
	}
	if err := rows.Err(); err != nil {
		return nil, "", 0, err
	}
	next := ""
	if len(out) > limit {
		out = out[:limit]
		next = encodeCursor(out[len(out)-1].ID)
	}
	countWhere := []string{"s.repo_id = ?"}
	countArgs := []any{repoID}
	if kind != "" {
		countWhere = append(countWhere, "s.kind = ?")
		countArgs = append(countArgs, kind)
	}
	if query != "" {
		pattern := "%" + escapeLike(strings.ToLower(query)) + "%"
		countWhere = append(countWhere, `(lower(s.name) LIKE ? ESCAPE '\' OR lower(s.qualified_name) LIKE ? ESCAPE '\')`)
		countArgs = append(countArgs, pattern, pattern)
	}
	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM symbols s WHERE `+strings.Join(countWhere, " AND "), countArgs...).Scan(&total); err != nil {
		return nil, "", 0, err
	}
	return out, next, total, nil
}

func escapeLike(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `%`, `\%`)
	s = strings.ReplaceAll(s, `_`, `\_`)
	return s
}
