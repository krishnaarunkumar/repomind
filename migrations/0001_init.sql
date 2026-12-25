CREATE TABLE repos (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    path TEXT NOT NULL UNIQUE,
    name TEXT NOT NULL,
    indexed_commit TEXT NOT NULL DEFAULT '',
    indexed_at TEXT,
    status TEXT NOT NULL DEFAULT 'registered',
    created_at TEXT NOT NULL
);

CREATE TABLE files (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    repo_id INTEGER NOT NULL REFERENCES repos(id) ON DELETE CASCADE,
    rel_path TEXT NOT NULL,
    language TEXT NOT NULL,
    content_hash TEXT NOT NULL,
    size_bytes INTEGER NOT NULL,
    parse_status TEXT NOT NULL DEFAULT 'pending',
    line_count INTEGER NOT NULL DEFAULT 0,
    updated_at TEXT NOT NULL,
    UNIQUE(repo_id, rel_path)
);

CREATE TABLE symbols (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    repo_id INTEGER NOT NULL REFERENCES repos(id) ON DELETE CASCADE,
    file_id INTEGER NOT NULL REFERENCES files(id) ON DELETE CASCADE,
    kind TEXT NOT NULL,
    name TEXT NOT NULL,
    qualified_name TEXT NOT NULL,
    parent_qualified_name TEXT NOT NULL DEFAULT '',
    parent_symbol_id INTEGER REFERENCES symbols(id) ON DELETE SET NULL,
    start_line INTEGER NOT NULL,
    end_line INTEGER NOT NULL,
    signature TEXT NOT NULL DEFAULT '',
    doc TEXT NOT NULL DEFAULT '',
    UNIQUE(repo_id, qualified_name, kind, start_line)
);

CREATE TABLE edges (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    repo_id INTEGER NOT NULL REFERENCES repos(id) ON DELETE CASCADE,
    src_symbol_id INTEGER REFERENCES symbols(id) ON DELETE CASCADE,
    src_file_id INTEGER NOT NULL REFERENCES files(id) ON DELETE CASCADE,
    dst_symbol_id INTEGER REFERENCES symbols(id) ON DELETE CASCADE,
    dst_external TEXT,
    kind TEXT NOT NULL,
    confidence TEXT NOT NULL,
    reason TEXT NOT NULL,
    file_id INTEGER NOT NULL REFERENCES files(id) ON DELETE CASCADE,
    line INTEGER NOT NULL DEFAULT 0,
    col INTEGER NOT NULL DEFAULT 0,
    CHECK (dst_symbol_id IS NOT NULL OR dst_external IS NOT NULL)
);

CREATE TABLE imports (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    file_id INTEGER NOT NULL REFERENCES files(id) ON DELETE CASCADE,
    raw_path TEXT NOT NULL,
    imported_name TEXT NOT NULL DEFAULT '',
    alias TEXT NOT NULL DEFAULT '',
    resolved_file_id INTEGER REFERENCES files(id) ON DELETE SET NULL,
    line INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE call_sites (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    repo_id INTEGER NOT NULL REFERENCES repos(id) ON DELETE CASCADE,
    file_id INTEGER NOT NULL REFERENCES files(id) ON DELETE CASCADE,
    enclosing_symbol_id INTEGER REFERENCES symbols(id) ON DELETE CASCADE,
    callee TEXT NOT NULL,
    local INTEGER NOT NULL DEFAULT 0,
    line INTEGER NOT NULL DEFAULT 0,
    col INTEGER NOT NULL DEFAULT 0,
    hint TEXT NOT NULL DEFAULT ''
);

CREATE TABLE index_jobs (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    repo_id INTEGER NOT NULL REFERENCES repos(id) ON DELETE CASCADE,
    mode TEXT NOT NULL,
    status TEXT NOT NULL,
    phase TEXT NOT NULL DEFAULT '',
    files_total INTEGER NOT NULL DEFAULT 0,
    files_done INTEGER NOT NULL DEFAULT 0,
    changed_files INTEGER NOT NULL DEFAULT 0,
    error TEXT NOT NULL DEFAULT '',
    started_at TEXT,
    finished_at TEXT,
    created_at TEXT NOT NULL
);

CREATE VIRTUAL TABLE symbols_fts USING fts5(
    symbol_id UNINDEXED,
    code_text,
    tokenize = 'unicode61 tokenchars ''_'''
);

CREATE INDEX idx_files_repo ON files(repo_id);
CREATE INDEX idx_symbols_repo ON symbols(repo_id);
CREATE INDEX idx_symbols_file ON symbols(file_id);
CREATE INDEX idx_symbols_qualified ON symbols(repo_id, qualified_name);
CREATE INDEX idx_symbols_name ON symbols(repo_id, name);
CREATE INDEX idx_edges_repo ON edges(repo_id);
CREATE INDEX idx_edges_src ON edges(repo_id, src_symbol_id);
CREATE INDEX idx_edges_dst ON edges(repo_id, dst_symbol_id);
CREATE INDEX idx_edges_file ON edges(file_id);
CREATE INDEX idx_imports_file ON imports(file_id);
CREATE INDEX idx_calls_repo ON call_sites(repo_id);
CREATE INDEX idx_calls_file ON call_sites(file_id);
CREATE INDEX idx_jobs_repo ON index_jobs(repo_id);
