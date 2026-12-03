SET LOCAL lock_timeout = '3s';
SET LOCAL statement_timeout = '30s';

DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM attachments WHERE chat_id IS NULL
               GROUP BY workspace_id, storage_key HAVING count(*) > 1) THEN
        RAISE EXCEPTION 'cannot downgrade while multiple issue attachments share a stored file';
    END IF;
END $$;

WITH removed AS (
    DELETE FROM attachments WHERE chat_id IS NOT NULL RETURNING id, workspace_id, storage_key
)
INSERT INTO attachment_file_deletions (id, workspace_id, storage_key, created_at)
SELECT r.id, r.workspace_id, r.storage_key, now() FROM removed r
WHERE NOT EXISTS (SELECT 1 FROM attachments a WHERE a.workspace_id = r.workspace_id
                  AND a.storage_key = r.storage_key AND a.chat_id IS NULL)
ON CONFLICT (id) DO NOTHING;

DELETE FROM attachment_file_deletions d USING attachments a
WHERE a.workspace_id = d.workspace_id AND a.storage_key = d.storage_key;

DROP INDEX attachments_storage_idx;
DROP INDEX attachments_chat_idx;
DROP INDEX attachments_orphan_idx;
ALTER TABLE attachments DROP COLUMN chat_message_id, DROP COLUMN chat_id;
CREATE INDEX attachments_orphan_idx ON attachments (workspace_id, created_at) WHERE issue_id IS NULL;
