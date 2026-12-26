-- The different words in the code of a symbol, reduced to stems. Order and
-- repetition are lost, so this is no copy of the source.
ALTER TABLE symbols ADD COLUMN words TEXT[] NOT NULL DEFAULT '{}';
CREATE INDEX symbols_words ON symbols USING gin (words);
-- The same for lines of a file outside any symbol.
ALTER TABLE files ADD COLUMN words TEXT[] NOT NULL DEFAULT '{}';

-- One row for each context pack that was made. The task is not stored.
CREATE TABLE context_packs (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    repository_id BIGINT NOT NULL REFERENCES repositories(id) ON DELETE CASCADE,
    budget INTEGER NOT NULL,
    tokens INTEGER NOT NULL,
    sources INTEGER NOT NULL,
    omitted INTEGER NOT NULL,
    duration_ms INTEGER NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX context_packs_repository ON context_packs(repository_id, id DESC);

-- Deleting an old revision looks these up for every file.
CREATE INDEX symbols_file ON symbols(revision_id, file_id);
CREATE INDEX call_sites_file ON call_sites(revision_id, file_id);
CREATE INDEX edges_file ON edges(revision_id, file_id);
