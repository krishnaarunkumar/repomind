-- The newest commits that lead to the indexed one. Each index run replaces them.
CREATE TABLE commits (
    repository_id BIGINT NOT NULL REFERENCES repositories(id) ON DELETE CASCADE,
    hash TEXT NOT NULL,
    position INTEGER NOT NULL, -- 1 is the newest.
    author TEXT NOT NULL,      -- A name. Addresses are not stored.
    authored_at TIMESTAMPTZ NOT NULL,
    subject TEXT NOT NULL,
    PRIMARY KEY (repository_id, hash)
);
CREATE INDEX commits_order ON commits(repository_id, position);

CREATE TABLE commit_files (
    repository_id BIGINT NOT NULL,
    hash TEXT NOT NULL,
    path TEXT NOT NULL,
    old_path TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL CHECK (status IN ('added', 'modified', 'deleted', 'renamed')),
    PRIMARY KEY (repository_id, hash, path),
    FOREIGN KEY (repository_id, hash) REFERENCES commits(repository_id, hash) ON DELETE CASCADE
);
CREATE INDEX commit_files_path ON commit_files(repository_id, path);

-- What the stored commits do not cover, or empty when they are the whole history.
ALTER TABLE repositories ADD COLUMN history_note TEXT NOT NULL DEFAULT 'The history has not been read yet. Index the repository again.';
