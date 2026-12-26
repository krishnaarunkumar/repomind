CREATE TABLE users (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    github_id BIGINT NOT NULL UNIQUE,
    login TEXT NOT NULL,
    name TEXT NOT NULL,
    workspace_id BIGINT NOT NULL UNIQUE REFERENCES workspaces(id),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- The cookie holds a random value and only its hash is stored, so a copy of
-- this table cannot be used to sign in. The GitHub token is encrypted.
CREATE TABLE sessions (
    token_hash BYTEA PRIMARY KEY,
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    github_token BYTEA NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX sessions_expiry ON sessions(expires_at);

ALTER TABLE repositories DROP CONSTRAINT repositories_provider_check;
ALTER TABLE repositories
    ADD CONSTRAINT repositories_provider_check CHECK (provider IN ('local', 'github')),
    -- GitHub's own number. It survives renames, and a new repository that takes
    -- over an old name has a different one.
    ADD COLUMN github_id BIGINT,
    -- The branch or commit that index runs read.
    ADD COLUMN ref TEXT NOT NULL DEFAULT '',
    ADD COLUMN private BOOLEAN NOT NULL DEFAULT false,
    -- Set when GitHub reports a push. A worker turns it into a job as soon as
    -- no other job is active, so a push during a run is not lost.
    ADD COLUMN update_pending BOOLEAN NOT NULL DEFAULT false,
    ADD CONSTRAINT repositories_github CHECK ((provider = 'github') = (github_id IS NOT NULL)),
    ADD CONSTRAINT repositories_github_once UNIQUE (workspace_id, github_id);
CREATE INDEX repositories_update_pending ON repositories(id) WHERE update_pending;
