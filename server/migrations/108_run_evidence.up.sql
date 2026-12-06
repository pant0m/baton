SET LOCAL lock_timeout = '10s';
-- Evidence is computed once when a run finishes; older runs keep an empty level.
ALTER TABLE runs
    ADD COLUMN evidence text NOT NULL DEFAULT '',
    ADD COLUMN evidence_checks integer NOT NULL DEFAULT 0,
    ADD COLUMN failed_changed_files jsonb NOT NULL DEFAULT '[]'::jsonb;
