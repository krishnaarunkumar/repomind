-- Search by meaning sends code to another company, so it is off until the owner
-- of a repository turns it on.
ALTER TABLE repositories
    ADD COLUMN meaning BOOLEAN NOT NULL DEFAULT false,
    -- What the vectors do not cover, or empty when they are complete.
    ADD COLUMN meaning_note TEXT NOT NULL DEFAULT '';

-- Names the text that stands for a symbol. Equal text has one vector.
ALTER TABLE symbols ADD COLUMN text_hash TEXT NOT NULL DEFAULT '';

-- Never shared between repositories, like the analysis cache.
CREATE TABLE embeddings (
    repository_id BIGINT NOT NULL REFERENCES repositories(id) ON DELETE CASCADE,
    model TEXT NOT NULL,
    hash TEXT NOT NULL,
    vector vector(1024) NOT NULL,
    PRIMARY KEY (repository_id, model, hash)
);

-- Tokens that were paid for. Kept when a repository is removed, because the
-- monthly limit counts them.
CREATE TABLE embedding_usage (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    repository_id BIGINT REFERENCES repositories(id) ON DELETE SET NULL,
    model TEXT NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('document', 'query')),
    tokens INTEGER NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX embedding_usage_time ON embedding_usage(created_at);
