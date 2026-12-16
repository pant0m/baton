-- name: CreateAttachment :exec
INSERT INTO attachments (id, workspace_id, uploader_type, uploader_id, filename, storage_key, created_at)
VALUES (@id, @workspace_id, @uploader_type, @uploader_id, @filename, @storage_key, @created_at);

-- name: FinishAttachmentUpload :one
UPDATE attachments SET size = @size, content_type = @content_type
WHERE workspace_id = @workspace_id AND id = @id AND size = 0 AND issue_id IS NULL AND chat_id IS NULL
RETURNING *;

-- name: QueueLateAttachmentFile :exec
INSERT INTO attachment_file_deletions (id, workspace_id, storage_key, created_at)
VALUES ($1, $2, $3, $4)
ON CONFLICT (id) DO NOTHING;

-- name: GetAttachment :one
SELECT * FROM attachments WHERE workspace_id = @workspace_id AND id = @id;

-- name: LockAttachments :many
SELECT * FROM attachments
WHERE workspace_id = @workspace_id
  AND (id = ANY(@ids::uuid[]) OR (issue_id = sqlc.narg(description_issue_id) AND comment_id IS NULL))
ORDER BY id FOR UPDATE;

-- name: BindAttachments :exec
UPDATE attachments SET issue_id = @issue_id, comment_id = @comment_id, bound_at = @bound_at
WHERE workspace_id = @workspace_id AND id = ANY(@ids::uuid[]);

-- name: GetDownloadableAttachment :one
WITH document_refs AS (
    SELECT g.workspace_id, g.doc_id, d.visibility
    FROM doc_attachment_grants g
    JOIN docs d ON d.workspace_id = g.workspace_id AND d.id = g.doc_id AND d.purge_pending_at IS NULL
    WHERE g.attachment_id = @id
      AND (doc_attachment_ids(d.content) @> ARRAY[g.attachment_id::text]
        OR EXISTS (SELECT FROM doc_revisions r WHERE r.workspace_id = g.workspace_id AND r.doc_id = g.doc_id
                   AND doc_attachment_ids(r.content) @> ARRAY[g.attachment_id::text]))

)
SELECT a.* FROM attachments a
LEFT JOIN members m ON m.workspace_id = a.workspace_id AND m.user_id = @user_id::uuid
JOIN workspaces w ON w.id = a.workspace_id AND w.deleted_at IS NULL
WHERE a.id = @id AND a.size > 0 AND a.chat_id IS NULL
  AND (sqlc.narg(run_workspace_id)::uuid IS NULL OR a.workspace_id = sqlc.narg(run_workspace_id))
  AND (m.user_id IS NOT NULL OR a.workspace_id = sqlc.narg(run_workspace_id))
  AND (
    ((m.user_id IS NOT NULL AND a.uploader_type = 'member' AND a.uploader_id = m.user_id)
      OR (a.uploader_type = 'agent' AND a.uploader_id = sqlc.narg(run_agent_id)::uuid))
      AND a.issue_id IS NULL AND NOT a.used_in_document
      AND NOT EXISTS (SELECT 1 FROM document_refs r WHERE r.workspace_id = a.workspace_id)
      AND NOT EXISTS (SELECT 1 FROM issue_deliverable_versions v WHERE v.workspace_id = a.workspace_id AND v.attachment_id = a.id)
    OR EXISTS (
        SELECT 1 FROM document_refs r
        WHERE r.workspace_id = a.workspace_id
          AND (r.visibility = 'workspace'
               OR sqlc.narg(run_workspace_id)::uuid IS NULL
               OR r.doc_id = sqlc.narg(run_private_doc_id)::uuid
               OR @run_allow_private_docs::boolean)
          AND doc_readable_by(r.workspace_id, r.doc_id, @user_id::uuid)
    )
    OR EXISTS (
        SELECT 1 FROM issues i LEFT JOIN projects p ON p.workspace_id = i.workspace_id AND p.id = i.project_id
        WHERE i.workspace_id = a.workspace_id
          AND (i.id = a.issue_id OR i.id IN (
              SELECT v.issue_id FROM issue_deliverable_versions v
              WHERE v.workspace_id = a.workspace_id AND v.attachment_id = a.id
          ))
          AND (i.id = sqlc.narg(run_issue_id)::uuid
              OR (m.role <> 'guest' AND (i.project_id IS NULL OR m.role = 'owner'
                  OR p.visibility = 'workspace' OR (p.creator_type = 'member' AND p.creator_id = m.user_id)
                  OR (p.lead_type = 'member' AND p.lead_id = m.user_id)))
              OR (p.id IS NOT NULL AND EXISTS (SELECT 1 FROM project_members pm
                  WHERE pm.workspace_id = i.workspace_id AND pm.project_id = i.project_id AND pm.user_id = m.user_id)))
    )
  );

-- name: ListDocumentAttachmentReferences :many
SELECT a.id FROM attachments a
WHERE a.workspace_id = @workspace_id AND a.id = ANY(doc_attachment_ids(@content::text)::uuid[]) ORDER BY a.id FOR UPDATE;

-- name: ListIssueAttachments :many
SELECT * FROM attachments
WHERE workspace_id = @workspace_id AND issue_id = @issue_id
  AND (NOT @description_only::boolean OR comment_id IS NULL)
ORDER BY created_at, id
LIMIT CASE WHEN @description_only THEN NULL ELSE @page_size::int END;

-- name: ListCommentAttachments :many
SELECT * FROM attachments
WHERE workspace_id = @workspace_id AND comment_id = ANY(@comment_ids::uuid[])
ORDER BY created_at, id;

-- name: LockAttachmentRemovalCandidates :many
SELECT id FROM attachments WHERE workspace_id = @workspace_id
AND (id=ANY(@ids::uuid[]) OR issue_id=sqlc.narg(issue_id) OR comment_id=sqlc.narg(comment_id))
ORDER BY id FOR UPDATE;

-- name: DetachAttachmentBindings :exec
UPDATE attachments SET issue_id=NULL, comment_id=NULL, bound_at=NULL
WHERE workspace_id = @workspace_id AND id=ANY(@ids::uuid[]) AND issue_id IS NOT NULL;

-- name: DeleteAttachmentsAndQueueFiles :exec
WITH removed AS (
    DELETE FROM attachments a WHERE a.workspace_id = @workspace_id AND a.id=ANY(@ids::uuid[])
      AND a.issue_id IS NULL AND a.comment_id IS NULL AND a.chat_id IS NULL AND NOT attachment_has_saved_reference(a.workspace_id,a.id)
    RETURNING a.id,a.workspace_id,a.storage_key
)
INSERT INTO attachment_file_deletions (id,workspace_id,storage_key,created_at)
SELECT id,workspace_id,storage_key,@created_at FROM removed;

-- name: LockOrphanAttachments :many
SELECT a.id FROM attachments a WHERE a.workspace_id = @workspace_id AND a.issue_id IS NULL AND a.chat_id IS NULL AND a.created_at < @cutoff
AND NOT attachment_has_saved_reference(a.workspace_id,a.id)
ORDER BY a.id LIMIT @batch_size FOR UPDATE SKIP LOCKED;

-- name: ListOrphanAttachmentWorkspaces :many
SELECT DISTINCT a.workspace_id FROM attachments a WHERE a.issue_id IS NULL AND a.chat_id IS NULL AND a.created_at < @cutoff
AND NOT attachment_has_saved_reference(a.workspace_id,a.id)
ORDER BY a.workspace_id;

-- name: ListAttachmentDeletionWorkspaces :many
SELECT DISTINCT workspace_id FROM attachment_file_deletions ORDER BY workspace_id;

-- name: ListAttachmentFileDeletions :many
SELECT d.*, EXISTS (SELECT 1 FROM attachments a
    WHERE a.workspace_id = d.workspace_id AND a.storage_key = d.storage_key)::boolean AS file_in_use
FROM attachment_file_deletions d
WHERE d.workspace_id = @workspace_id AND (sqlc.narg(after_id)::uuid IS NULL OR d.id > sqlc.narg(after_id))
ORDER BY d.id LIMIT @batch_size;

-- name: CompleteAttachmentFileDeletion :exec
DELETE FROM attachment_file_deletions WHERE workspace_id = @workspace_id AND id = @id;

-- name: ListDescriptionAttachmentsForIssues :many
SELECT * FROM attachments
WHERE workspace_id = @workspace_id AND issue_id = ANY(@issue_ids::uuid[]) AND comment_id IS NULL
ORDER BY created_at, id;

-- name: GrantDocumentAttachments :exec
WITH granted AS (
    INSERT INTO doc_attachment_grants (workspace_id,doc_id,attachment_id)
    SELECT @workspace_id, @doc_id, unnest(@ids::uuid[])
    ON CONFLICT DO NOTHING RETURNING attachment_id
)
UPDATE attachments SET used_in_document=true WHERE attachments.workspace_id = @workspace_id AND id IN (SELECT attachment_id FROM granted);

-- name: DeleteDocumentAttachmentGrants :exec
DELETE FROM doc_attachment_grants WHERE workspace_id = @workspace_id AND doc_id = @doc_id;
