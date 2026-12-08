-- name: PurgeWorkspaceAttachments :execrows
WITH locked AS MATERIALIZED (
    SELECT id FROM attachments WHERE attachments.workspace_id = @workspace_id
    ORDER BY id LIMIT 500 FOR UPDATE
), queued AS (
    INSERT INTO attachment_file_deletions (id, workspace_id, storage_key, created_at)
    SELECT a.id, a.workspace_id, a.storage_key, @now FROM attachments a JOIN locked USING (id)
    WHERE a.workspace_id = @workspace_id
    RETURNING id
)
DELETE FROM attachments WHERE attachments.workspace_id = @workspace_id AND id IN (SELECT id FROM queued);
