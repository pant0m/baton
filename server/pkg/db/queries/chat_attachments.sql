-- name: ListChatMessageAttachments :many
SELECT * FROM attachments
WHERE workspace_id = @workspace_id AND chat_id = @chat_id AND chat_message_id = ANY(@message_ids::uuid[])
ORDER BY created_at, id;

-- name: ListChatDraftAttachments :many
SELECT * FROM attachments
WHERE workspace_id = @workspace_id AND chat_id = @chat_id AND chat_message_id IS NULL
  AND uploader_type = 'member' AND uploader_id = @uploader_id
ORDER BY created_at, id;

-- name: BindChatAttachments :exec
UPDATE attachments SET chat_id = @chat_id, chat_message_id = @chat_message_id
WHERE workspace_id = @workspace_id AND id = ANY(@ids::uuid[]);

-- name: LockChatAttachmentCandidates :many
SELECT a.* FROM attachments a
WHERE a.workspace_id = @workspace_id AND a.chat_id = @chat_id
  AND (sqlc.narg(run_id)::uuid IS NULL OR a.chat_message_id IN (
    SELECT m.id FROM chat_messages m
    WHERE m.workspace_id = a.workspace_id AND m.chat_id = a.chat_id AND m.withdrawn_at IS NULL
      AND (m.run_id = sqlc.narg(run_id) OR (m.run_id IS NULL AND m.steered_run_id = sqlc.narg(run_id)))
  ))
ORDER BY a.id FOR UPDATE;

-- name: DetachChatAttachments :exec
UPDATE attachments SET chat_message_id = NULL, chat_id = CASE WHEN @recover::boolean THEN chat_id ELSE NULL END
WHERE workspace_id = @workspace_id AND id = ANY(@ids::uuid[]);

-- name: GetChatDownloadableAttachment :one
SELECT a.* FROM attachments a
JOIN chats c ON c.workspace_id = a.workspace_id AND c.id = a.chat_id
WHERE a.id = @id AND a.size > 0 AND c.doc_id IS NULL
  AND (
    (sqlc.narg(run_workspace_id)::uuid IS NOT NULL
      AND a.workspace_id = sqlc.narg(run_workspace_id)
      AND a.chat_id = sqlc.narg(run_chat_id)::uuid AND a.chat_message_id IS NOT NULL)
    OR (sqlc.narg(run_workspace_id)::uuid IS NULL
      AND (c.visibility = 'workspace' OR c.owner_user_id = @user_id::uuid)
      AND EXISTS (SELECT 1 FROM members m WHERE m.workspace_id = c.workspace_id AND m.user_id = @user_id)
      AND (a.chat_message_id IS NOT NULL OR (a.uploader_type = 'member' AND a.uploader_id = @user_id)))
  );

-- name: CopyChatAttachmentsToIssue :many
INSERT INTO attachments (id, workspace_id, uploader_type, uploader_id, issue_id,
    filename, content_type, size, storage_key, created_at, bound_at)
SELECT gen_random_uuid(), a.workspace_id, @uploader_type, @uploader_id, @issue_id,
       a.filename, a.content_type, a.size, a.storage_key, a.created_at, @bound_at
FROM attachments a
WHERE a.workspace_id = @workspace_id AND a.id = ANY(@ids::uuid[]) AND a.chat_message_id IS NOT NULL
ORDER BY a.created_at, a.id
RETURNING *;
