-- Requires PostgreSQL 15 or later with the pgvector extension. Embedding tables
-- arrive with semantic search; the extension is created now so that a server
-- without it is rejected at installation time.
CREATE EXTENSION IF NOT EXISTS vector;

CREATE TABLE workspaces (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Everything belongs to this workspace until accounts are added.
INSERT INTO workspaces(name) VALUES ('Default');

CREATE TABLE repositories (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    workspace_id BIGINT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    provider TEXT NOT NULL CHECK (provider IN ('local')),
    location TEXT NOT NULL,
    name TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'registered' CHECK (status IN ('registered', 'indexing', 'ready', 'error')),
    current_revision_id BIGINT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (workspace_id, provider, location)
);

-- A revision is a complete, immutable snapshot. It is written in one
-- transaction, so queries never see a partial index.
CREATE TABLE revisions (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    repository_id BIGINT NOT NULL REFERENCES repositories(id) ON DELETE CASCADE,
    commit_sha TEXT NOT NULL,
    tree_hash TEXT NOT NULL,
    languages TEXT[] NOT NULL,
    files INTEGER NOT NULL,
    symbols INTEGER NOT NULL,
    edges INTEGER NOT NULL,
    confirmed_edges INTEGER NOT NULL,
    probable_edges INTEGER NOT NULL,
    unresolved_calls INTEGER NOT NULL,
    external_calls INTEGER NOT NULL,
    diagnostics INTEGER NOT NULL,
    indexed_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (repository_id, id)
);

ALTER TABLE repositories ADD CONSTRAINT repositories_current_revision
    FOREIGN KEY (id, current_revision_id) REFERENCES revisions(repository_id, id)
    ON DELETE SET NULL (current_revision_id);

-- Identifiers below are numbered within their revision. symbols.key is the
-- identity that stays the same across revisions.
CREATE TABLE files (
    revision_id BIGINT NOT NULL REFERENCES revisions(id) ON DELETE CASCADE,
    id INTEGER NOT NULL,
    path TEXT NOT NULL,
    language TEXT NOT NULL,
    content_hash TEXT NOT NULL,
    size_bytes BIGINT NOT NULL,
    line_count INTEGER NOT NULL,
    parse_status TEXT NOT NULL CHECK (parse_status IN ('parsed', 'error')),
    PRIMARY KEY (revision_id, id),
    UNIQUE (revision_id, path)
);

-- Splits identifiers into words and keeps the originals, so both "FormFile"
-- and "file" match formFile.
CREATE FUNCTION repomind_words(value TEXT) RETURNS TEXT
    LANGUAGE sql IMMUTABLE PARALLEL SAFE
    RETURN regexp_replace(value || ' ' || regexp_replace(value, '([[:lower:][:digit:]])([[:upper:]])', '\1 \2', 'g'),
                          '[^[:alnum:]]+', ' ', 'g');

CREATE TABLE symbols (
    revision_id BIGINT NOT NULL,
    id INTEGER NOT NULL,
    key TEXT NOT NULL,
    file_id INTEGER NOT NULL,
    parent_id INTEGER,
    kind TEXT NOT NULL,
    name TEXT NOT NULL,
    qualified_name TEXT NOT NULL,
    ordinal INTEGER NOT NULL,
    start_line INTEGER NOT NULL,
    end_line INTEGER NOT NULL,
    signature TEXT NOT NULL,
    doc TEXT NOT NULL,
    content_hash TEXT NOT NULL,
    search TSVECTOR NOT NULL GENERATED ALWAYS AS (
        setweight(to_tsvector('simple', repomind_words(name)), 'A') ||
        setweight(to_tsvector('simple', repomind_words(qualified_name)), 'B') ||
        setweight(to_tsvector('simple', repomind_words(signature)), 'C') ||
        setweight(to_tsvector('simple', repomind_words(doc)), 'D')
    ) STORED,
    PRIMARY KEY (revision_id, id),
    UNIQUE (revision_id, key),
    FOREIGN KEY (revision_id, file_id) REFERENCES files(revision_id, id) ON DELETE CASCADE
);
CREATE INDEX symbols_search ON symbols USING gin (search);

CREATE TABLE imports (
    revision_id BIGINT NOT NULL,
    id INTEGER NOT NULL,
    file_id INTEGER NOT NULL,
    raw_path TEXT NOT NULL,
    imported_name TEXT NOT NULL,
    alias TEXT NOT NULL,
    resolved_file_id INTEGER,
    line INTEGER NOT NULL,
    PRIMARY KEY (revision_id, id),
    FOREIGN KEY (revision_id, file_id) REFERENCES files(revision_id, id) ON DELETE CASCADE
);
CREATE INDEX imports_file ON imports(revision_id, file_id);

-- Every call site is kept with what became of it, so calls that could not be
-- linked can be reported.
CREATE TABLE call_sites (
    revision_id BIGINT NOT NULL,
    id INTEGER NOT NULL,
    file_id INTEGER NOT NULL,
    enclosing_symbol_id INTEGER,
    callee TEXT NOT NULL,
    line INTEGER NOT NULL,
    col INTEGER NOT NULL,
    hint TEXT NOT NULL,
    binding TEXT NOT NULL,
    resolution TEXT NOT NULL CHECK (resolution IN ('resolved', 'unresolved', 'external', 'builtin')),
    resolution_reason TEXT NOT NULL,
    PRIMARY KEY (revision_id, id),
    FOREIGN KEY (revision_id, file_id) REFERENCES files(revision_id, id) ON DELETE CASCADE
);
CREATE INDEX call_sites_unresolved ON call_sites(revision_id) WHERE resolution = 'unresolved';

CREATE TABLE edges (
    revision_id BIGINT NOT NULL,
    id INTEGER NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('imports', 'calls', 'inherits', 'implements', 'references', 'tests')),
    confidence TEXT NOT NULL CHECK (confidence IN ('confirmed', 'probable')),
    reason TEXT NOT NULL,
    src_symbol_id INTEGER,
    dst_symbol_id INTEGER,
    dst_external TEXT,
    file_id INTEGER NOT NULL,
    line INTEGER NOT NULL,
    col INTEGER NOT NULL,
    PRIMARY KEY (revision_id, id),
    FOREIGN KEY (revision_id, file_id) REFERENCES files(revision_id, id) ON DELETE CASCADE,
    FOREIGN KEY (revision_id, src_symbol_id) REFERENCES symbols(revision_id, id) ON DELETE CASCADE,
    FOREIGN KEY (revision_id, dst_symbol_id) REFERENCES symbols(revision_id, id) ON DELETE CASCADE,
    CHECK (dst_symbol_id IS NOT NULL OR dst_external IS NOT NULL)
);
CREATE INDEX edges_src ON edges(revision_id, src_symbol_id);
CREATE INDEX edges_dst ON edges(revision_id, dst_symbol_id);

CREATE TABLE diagnostics (
    revision_id BIGINT NOT NULL REFERENCES revisions(id) ON DELETE CASCADE,
    id INTEGER NOT NULL,
    file TEXT NOT NULL,
    severity TEXT NOT NULL CHECK (severity IN ('error', 'warning')),
    code TEXT NOT NULL,
    message TEXT NOT NULL,
    PRIMARY KEY (revision_id, id)
);

-- Parse results reused by incremental runs. Rows are never shared between
-- repositories, so one tenant cannot learn what another has indexed.
CREATE TABLE analysis_cache (
    repository_id BIGINT NOT NULL REFERENCES repositories(id) ON DELETE CASCADE,
    key TEXT NOT NULL,
    result JSONB NOT NULL,
    used_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (repository_id, key)
);

CREATE TABLE index_jobs (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    repository_id BIGINT NOT NULL REFERENCES repositories(id) ON DELETE CASCADE,
    mode TEXT NOT NULL CHECK (mode IN ('full', 'incremental')),
    status TEXT NOT NULL CHECK (status IN ('queued', 'running', 'succeeded', 'failed')),
    phase TEXT NOT NULL,
    attempt INTEGER NOT NULL DEFAULT 0,
    worker TEXT NOT NULL DEFAULT '',
    lease_expires_at TIMESTAMPTZ,
    files_total INTEGER NOT NULL DEFAULT 0,
    files_done INTEGER NOT NULL DEFAULT 0,
    changed_files INTEGER NOT NULL DEFAULT 0,
    error TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    started_at TIMESTAMPTZ,
    finished_at TIMESTAMPTZ
);
CREATE UNIQUE INDEX index_jobs_one_active ON index_jobs(repository_id) WHERE status IN ('queued', 'running');
CREATE INDEX index_jobs_latest ON index_jobs(repository_id, id DESC);
