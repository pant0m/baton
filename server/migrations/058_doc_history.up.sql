SET LOCAL lock_timeout = '3s';
SET LOCAL statement_timeout = '30s';

ALTER TABLE doc_revisions
    ADD COLUMN block_authors jsonb,
    ADD COLUMN run_id uuid,
    ADD COLUMN source jsonb,
    ADD COLUMN group_revision integer NOT NULL DEFAULT 0,
    ADD COLUMN group_started_at timestamptz;
ALTER TABLE chats ADD COLUMN doc_id uuid, ADD COLUMN doc_thread_id uuid;
