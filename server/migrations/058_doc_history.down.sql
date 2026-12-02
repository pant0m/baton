SET LOCAL lock_timeout = '3s';
SET LOCAL statement_timeout = '30s';

ALTER TABLE chats DROP COLUMN doc_thread_id, DROP COLUMN doc_id;
ALTER TABLE doc_revisions DROP COLUMN block_authors, DROP COLUMN run_id, DROP COLUMN source,
    DROP COLUMN group_revision, DROP COLUMN group_started_at;
