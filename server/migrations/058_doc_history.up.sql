ALTER TABLE doc_revisions
    ADD COLUMN block_authors jsonb,
    ADD COLUMN run_id uuid,
    ADD COLUMN source jsonb,
    ADD COLUMN group_revision integer NOT NULL DEFAULT 0,
    ADD COLUMN group_started_at timestamptz;
