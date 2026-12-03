SET LOCAL lock_timeout = '3s';
SET LOCAL statement_timeout = '30s';

ALTER TABLE attachments ADD COLUMN chat_id uuid, ADD COLUMN chat_message_id uuid,
    ADD CONSTRAINT attachments_chat_scope_check CHECK (chat_id IS NULL OR issue_id IS NULL),
    ADD CONSTRAINT attachments_chat_message_check CHECK (chat_message_id IS NULL OR chat_id IS NOT NULL);

CREATE INDEX attachments_chat_idx ON attachments (workspace_id, chat_id, chat_message_id) WHERE chat_id IS NOT NULL;
CREATE INDEX attachments_storage_idx ON attachments (workspace_id, storage_key);
DROP INDEX attachments_orphan_idx;
CREATE INDEX attachments_orphan_idx ON attachments (workspace_id, created_at) WHERE issue_id IS NULL AND chat_id IS NULL;
