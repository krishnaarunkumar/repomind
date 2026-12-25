-- Symbols are identified by file, kind, qualified name and an ordinal, because
-- valid code can declare the same qualified name more than once (Go init
-- functions, build-tagged files, conditionally redefined Python functions).
--
-- Index records are derived from source, so they are cleared here and rebuilt
-- by the next index run. Registered repositories are preserved.
DELETE FROM files;
DELETE FROM symbols_fts;
DROP TABLE symbols;

CREATE TABLE symbols (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    repo_id INTEGER NOT NULL REFERENCES repos(id) ON DELETE CASCADE,
    file_id INTEGER NOT NULL REFERENCES files(id) ON DELETE CASCADE,
    kind TEXT NOT NULL,
    name TEXT NOT NULL,
    qualified_name TEXT NOT NULL,
    ordinal INTEGER NOT NULL DEFAULT 0,
    parent_qualified_name TEXT NOT NULL DEFAULT '',
    parent_symbol_id INTEGER REFERENCES symbols(id) ON DELETE SET NULL,
    start_line INTEGER NOT NULL,
    end_line INTEGER NOT NULL,
    signature TEXT NOT NULL DEFAULT '',
    doc TEXT NOT NULL DEFAULT '',
    UNIQUE(file_id, kind, qualified_name, ordinal)
);

CREATE INDEX idx_symbols_repo ON symbols(repo_id);
CREATE INDEX idx_symbols_file ON symbols(file_id);
CREATE INDEX idx_symbols_qualified ON symbols(repo_id, qualified_name);
CREATE INDEX idx_symbols_name ON symbols(repo_id, name);

UPDATE repos SET status = 'registered', indexed_commit = '', indexed_at = NULL;
