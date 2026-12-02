-- name: CreateAttachment :exec
INSERT INTO attachments (id, workspace_id, uploader_type, uploader_id, filename, storage_key, created_at)
VALUES (@id, @workspace_id, @uploader_type, @uploader_id, @filename, @storage_key, @created_at);

-- name: FinishAttachmentUpload :one
UPDATE attachments SET size = @size, content_type = @content_type
WHERE workspace_id = @workspace_id AND id = @id AND size = 0 AND issue_id IS NULL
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
    SELECT DISTINCT r.workspace_id, r.doc_id FROM doc_revisions r
    WHERE doc_attachment_ids(r.content) @> ARRAY[(@id::uuid)::text]
)
SELECT a.* FROM attachments a
LEFT JOIN members m ON m.workspace_id = a.workspace_id AND m.user_id = @user_id::uuid
WHERE a.id = @id AND a.size > 0
  AND (m.user_id IS NOT NULL OR a.workspace_id = sqlc.narg(run_workspace_id)::uuid)
  AND (
    NOT EXISTS (SELECT 1 FROM document_refs r WHERE r.workspace_id = a.workspace_id)
    OR EXISTS (
        SELECT 1 FROM document_refs r JOIN doc_readers dr USING (workspace_id, doc_id)
        WHERE r.workspace_id = a.workspace_id AND dr.user_id = @user_id
    )
    OR EXISTS (
        SELECT 1 FROM issues i LEFT JOIN projects p ON p.workspace_id = i.workspace_id AND p.id = i.project_id
        WHERE i.workspace_id = a.workspace_id
          AND (i.id = a.issue_id OR i.id IN (
              SELECT v.issue_id FROM issue_deliverable_versions v
              WHERE v.workspace_id = a.workspace_id AND v.attachment_id = a.id
          ))
          AND (i.project_id IS NULL OR m.role = 'owner' OR i.id = sqlc.narg(run_issue_id)::uuid
              OR p.visibility = 'workspace' OR (p.creator_type = 'member' AND p.creator_id = m.user_id)
              OR (p.lead_type = 'member' AND p.lead_id = m.user_id)
              OR EXISTS (SELECT 1 FROM project_members pm
                  WHERE pm.workspace_id = i.workspace_id AND pm.project_id = i.project_id AND pm.user_id = m.user_id))
    )
  );

-- name: ListDocumentAttachmentReferences :many
SELECT a.id FROM attachments a
WHERE a.workspace_id = @workspace_id AND a.id = ANY(doc_attachment_ids(@content::text)::uuid[]);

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

-- name: DeleteAttachmentsAndQueueFiles :exec
WITH locked AS MATERIALIZED (
    SELECT a.id FROM attachments a
    WHERE a.workspace_id = @workspace_id
      AND (a.id = ANY(@ids::uuid[]) OR a.issue_id = sqlc.narg(issue_id) OR a.comment_id = sqlc.narg(comment_id))
    ORDER BY a.id FOR UPDATE
), removed AS (
    DELETE FROM attachments a
    WHERE a.workspace_id = @workspace_id AND a.id IN (SELECT locked.id FROM locked)
    RETURNING a.id, a.workspace_id, a.storage_key
)
INSERT INTO attachment_file_deletions (id, workspace_id, storage_key, created_at)
SELECT removed.id, removed.workspace_id, removed.storage_key, @created_at FROM removed;

-- name: SweepOrphanAttachments :execrows
WITH locked AS MATERIALIZED (
    SELECT a.id FROM attachments a
    WHERE a.workspace_id = @workspace_id AND a.issue_id IS NULL AND a.created_at < @cutoff
      AND NOT EXISTS (
          SELECT 1 FROM doc_revisions r WHERE r.workspace_id = a.workspace_id
          AND doc_attachment_ids(r.content) @> ARRAY[a.id::text]
      )
      AND NOT EXISTS (
          SELECT 1 FROM issue_deliverable_versions v
          WHERE v.workspace_id = a.workspace_id AND v.attachment_id = a.id
      )
    ORDER BY a.id LIMIT @batch_size FOR UPDATE SKIP LOCKED
), removed AS (
    DELETE FROM attachments a
    WHERE a.workspace_id = @workspace_id AND a.id IN (SELECT locked.id FROM locked)
    RETURNING a.id, a.workspace_id, a.storage_key
)
INSERT INTO attachment_file_deletions (id, workspace_id, storage_key, created_at)
SELECT removed.id, removed.workspace_id, removed.storage_key, @created_at FROM removed;

-- name: ListOrphanAttachmentWorkspaces :many
SELECT DISTINCT a.workspace_id FROM attachments a
WHERE a.issue_id IS NULL AND a.created_at < @cutoff
  AND NOT EXISTS (
          SELECT 1 FROM doc_revisions r WHERE r.workspace_id = a.workspace_id
          AND doc_attachment_ids(r.content) @> ARRAY[a.id::text]
      )
      AND NOT EXISTS (
      SELECT 1 FROM issue_deliverable_versions v
      WHERE v.workspace_id = a.workspace_id AND v.attachment_id = a.id
  )
ORDER BY a.workspace_id;

-- name: ListAttachmentDeletionWorkspaces :many
SELECT DISTINCT workspace_id FROM attachment_file_deletions ORDER BY workspace_id;

-- name: ListAttachmentFileDeletions :many
SELECT * FROM attachment_file_deletions
WHERE workspace_id = @workspace_id AND (sqlc.narg(after_id)::uuid IS NULL OR id > sqlc.narg(after_id))
ORDER BY id LIMIT @batch_size;

-- name: CompleteAttachmentFileDeletion :exec
DELETE FROM attachment_file_deletions WHERE workspace_id = @workspace_id AND id = @id;

-- name: ListDescriptionAttachmentsForIssues :many
SELECT * FROM attachments
WHERE workspace_id = @workspace_id AND issue_id = ANY(@issue_ids::uuid[]) AND comment_id IS NULL
ORDER BY created_at, id;
