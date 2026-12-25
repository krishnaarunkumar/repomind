-- Record what each call name is bound to and what became of every call site, so
-- unresolved calls can be reported instead of only counted. Existing records
-- lack this evidence and are rebuilt by the next index run.
DELETE FROM files;
DELETE FROM symbols_fts;

ALTER TABLE symbols ADD COLUMN bases TEXT NOT NULL DEFAULT '[]';
ALTER TABLE symbols ADD COLUMN assigned_attributes TEXT NOT NULL DEFAULT '[]';
ALTER TABLE symbols ADD COLUMN rebound INTEGER NOT NULL DEFAULT 0;
ALTER TABLE call_sites ADD COLUMN binding TEXT NOT NULL DEFAULT '';
ALTER TABLE call_sites ADD COLUMN resolution TEXT NOT NULL DEFAULT '';
ALTER TABLE call_sites ADD COLUMN resolution_reason TEXT NOT NULL DEFAULT '';

UPDATE repos SET status = 'registered', indexed_commit = '', indexed_at = NULL;
