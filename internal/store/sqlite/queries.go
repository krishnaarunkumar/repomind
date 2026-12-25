package sqlite

import (
	"context"
	"database/sql"
	"encoding/base64"
	"strconv"
	"strings"

	"repomind/internal/domain"
)

func encodeCursor(id int64) string {
	return base64.RawURLEncoding.EncodeToString([]byte(strconv.FormatInt(id, 10)))
}

func DecodeCursor(token string) (int64, error) {
	if token == "" {
		return 0, nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return 0, err
	}
	return strconv.ParseInt(string(raw), 10, 64)
}

func scanSymbolRows(rows *sql.Rows) (domain.Symbol, error) {
	var sym domain.Symbol
	var kind string
	var parentID sql.NullInt64
	err := rows.Scan(&sym.ID, &sym.RepoID, &sym.FileID, &kind, &sym.Name, &sym.QualifiedName, &sym.Ordinal,
		&sym.ParentQualifiedName, &parentID, &sym.StartLine, &sym.EndLine,
		&sym.Signature, &sym.Doc, &sym.File, &sym.Language)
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

func (s *Store) SearchFTS(ctx context.Context, repoID int64, match string, limit int) ([]domain.SearchResult, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT s.id, s.repo_id, s.file_id, s.kind, s.name, s.qualified_name, s.ordinal,
		  COALESCE(p.qualified_name, ''), s.parent_symbol_id, s.start_line, s.end_line,
		  s.signature, s.doc, f.rel_path, f.language,
		  bm25(symbols_fts, 0.0, 8.0) AS rank
		FROM symbols_fts
		JOIN symbols s ON s.id = CAST(symbols_fts.symbol_id AS INTEGER)
		JOIN files f ON f.id = s.file_id
		LEFT JOIN symbols p ON p.id = s.parent_symbol_id
		WHERE symbols_fts MATCH ? AND s.repo_id = ?
		ORDER BY rank, s.id
		LIMIT ?`, match, repoID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]domain.SearchResult, 0)
	for rows.Next() {
		var sym domain.Symbol
		var kind string
		var parentID sql.NullInt64
		var rank float64
		if err := rows.Scan(&sym.ID, &sym.RepoID, &sym.FileID, &kind, &sym.Name, &sym.QualifiedName, &sym.Ordinal,
			&sym.ParentQualifiedName, &parentID, &sym.StartLine, &sym.EndLine,
			&sym.Signature, &sym.Doc, &sym.File, &sym.Language, &rank); err != nil {
			return nil, err
		}
		sym.Kind = domain.SymbolKind(kind)
		if parentID.Valid {
			v := parentID.Int64
			sym.ParentSymbolID = &v
		}
		out = append(out, domain.SearchResult{Symbol: sym, Score: -rank, MatchReason: "full_text"})
	}
	return out, rows.Err()
}

func (s *Store) SearchLike(ctx context.Context, repoID int64, query string, limit int) ([]domain.SearchResult, error) {
	lower := strings.ToLower(strings.TrimSpace(query))
	pattern := "%" + escapeLike(lower) + "%"
	prefix := escapeLike(lower) + "%"
	rows, err := s.db.QueryContext(ctx, `
		SELECT s.id, s.repo_id, s.file_id, s.kind, s.name, s.qualified_name, s.ordinal,
		  COALESCE(p.qualified_name, ''), s.parent_symbol_id, s.start_line, s.end_line,
		  s.signature, s.doc, f.rel_path, f.language
		FROM symbols s
		JOIN files f ON f.id = s.file_id
		LEFT JOIN symbols p ON p.id = s.parent_symbol_id
		WHERE s.repo_id = ? AND (
		  lower(s.name) LIKE ? ESCAPE '\' OR lower(s.qualified_name) LIKE ? ESCAPE '\' OR
		  lower(s.signature) LIKE ? ESCAPE '\' OR lower(s.doc) LIKE ? ESCAPE '\'
		)
		ORDER BY
		  CASE
		    WHEN lower(s.name) = ? THEN 0
		    WHEN lower(s.name) LIKE ? ESCAPE '\' THEN 1
		    WHEN lower(s.name) LIKE ? ESCAPE '\' THEN 2
		    WHEN lower(s.qualified_name) LIKE ? ESCAPE '\' THEN 3
		    ELSE 4
		  END,
		  s.id
		LIMIT ?`, repoID, pattern, pattern, pattern, pattern, lower, prefix, pattern, pattern, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]domain.SearchResult, 0)
	for rows.Next() {
		sym, err := scanSymbolRows(rows)
		if err != nil {
			return nil, err
		}
		reason := "name_match"
		if !strings.Contains(strings.ToLower(sym.Name), lower) {
			reason = "signature_or_doc_match"
		}
		out = append(out, domain.SearchResult{Symbol: sym, Score: 1, MatchReason: reason})
	}
	return out, rows.Err()
}

func (s *Store) Callers(ctx context.Context, symbolID int64) ([]domain.RelatedSymbol, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT s.id, s.repo_id, s.file_id, s.kind, s.name, s.qualified_name, s.ordinal,
		  COALESCE(p.qualified_name, ''), s.parent_symbol_id, s.start_line, s.end_line,
		  s.signature, s.doc, f.rel_path, f.language, e.confidence, e.reason, e.line
		FROM edges e
		JOIN symbols s ON s.id = e.src_symbol_id
		JOIN files f ON f.id = s.file_id
		LEFT JOIN symbols p ON p.id = s.parent_symbol_id
		WHERE e.dst_symbol_id = ? AND e.kind = 'calls'
		ORDER BY CASE e.confidence WHEN 'confirmed' THEN 0 ELSE 1 END, e.file_id, e.line, s.id`, symbolID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]domain.RelatedSymbol, 0)
	for rows.Next() {
		var sym domain.Symbol
		var kind, conf, reason string
		var parentID sql.NullInt64
		var callLine int
		if err := rows.Scan(&sym.ID, &sym.RepoID, &sym.FileID, &kind, &sym.Name, &sym.QualifiedName, &sym.Ordinal,
			&sym.ParentQualifiedName, &parentID, &sym.StartLine, &sym.EndLine,
			&sym.Signature, &sym.Doc, &sym.File, &sym.Language, &conf, &reason, &callLine); err != nil {
			return nil, err
		}
		sym.Kind = domain.SymbolKind(kind)
		if parentID.Valid {
			v := parentID.Int64
			sym.ParentSymbolID = &v
		}
		out = append(out, domain.RelatedSymbol{Symbol: sym, Confidence: domain.Confidence(conf), Reason: reason, File: sym.File, Line: sym.StartLine, CallFile: sym.File, CallLine: callLine})
	}
	return out, rows.Err()
}

func (s *Store) Callees(ctx context.Context, symbolID int64) ([]domain.RelatedSymbol, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT s.id, s.repo_id, s.file_id, s.kind, s.name, s.qualified_name, s.ordinal,
		  COALESCE(p.qualified_name, ''), s.parent_symbol_id, s.start_line, s.end_line,
		  s.signature, s.doc, f.rel_path, f.language, e.confidence, e.reason, e.line, cf.rel_path
		FROM edges e
		JOIN symbols s ON s.id = e.dst_symbol_id
		JOIN files f ON f.id = s.file_id
		JOIN files cf ON cf.id = e.file_id
		LEFT JOIN symbols p ON p.id = s.parent_symbol_id
		WHERE e.src_symbol_id = ? AND e.kind = 'calls'
		ORDER BY CASE e.confidence WHEN 'confirmed' THEN 0 ELSE 1 END, e.line, s.id`, symbolID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]domain.RelatedSymbol, 0)
	for rows.Next() {
		var sym domain.Symbol
		var kind, conf, reason, callFile string
		var parentID sql.NullInt64
		var callLine int
		if err := rows.Scan(&sym.ID, &sym.RepoID, &sym.FileID, &kind, &sym.Name, &sym.QualifiedName, &sym.Ordinal,
			&sym.ParentQualifiedName, &parentID, &sym.StartLine, &sym.EndLine,
			&sym.Signature, &sym.Doc, &sym.File, &sym.Language, &conf, &reason, &callLine, &callFile); err != nil {
			return nil, err
		}
		sym.Kind = domain.SymbolKind(kind)
		if parentID.Valid {
			v := parentID.Int64
			sym.ParentSymbolID = &v
		}
		out = append(out, domain.RelatedSymbol{Symbol: sym, Confidence: domain.Confidence(conf), Reason: reason, File: sym.File, Line: sym.StartLine, CallFile: callFile, CallLine: callLine})
	}
	return out, rows.Err()
}

func (s *Store) ImportsForFile(ctx context.Context, fileID int64) ([]domain.ImportRecord, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT i.id, f.repo_id, i.file_id, i.raw_path, i.imported_name, i.alias, i.resolved_file_id, i.line
		FROM imports i JOIN files f ON f.id = i.file_id
		WHERE i.file_id = ? ORDER BY i.line, i.id`, fileID)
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
