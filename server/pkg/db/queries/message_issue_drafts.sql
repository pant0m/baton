-- name: InsertMessageIssueDraft :one
INSERT INTO message_issue_drafts (workspace_id, user_id, channel_id, provider, external_thread_key, reply_context_enc,
    title, description, created_at, expires_at)
VALUES (@workspace_id, @user_id, @channel_id, @provider, @external_thread_key, @reply_context_enc,
    @title, @description, @created_at, @expires_at)
RETURNING *;

-- name: GetMessageIssueDraft :one
SELECT * FROM message_issue_drafts WHERE workspace_id = @workspace_id AND user_id = @user_id AND id = @id;

-- name: LockMessageIssueDraft :one
SELECT * FROM message_issue_drafts WHERE workspace_id = @workspace_id AND user_id = @user_id AND id = @id FOR UPDATE;

-- name: FinishMessageIssueDraft :execrows
UPDATE message_issue_drafts SET status = @status, issue_id = sqlc.narg(issue_id), reply_context_enc = ''
WHERE workspace_id = @workspace_id AND user_id = @user_id AND id = @id AND status = 'pending';

-- name: DeleteMemberMessageDraftInbox :exec
DELETE FROM inbox_items WHERE inbox_items.workspace_id = ANY(@workspace_ids::uuid[]) AND id IN (
    SELECT i.id FROM inbox_items i WHERE i.workspace_id = ANY(@workspace_ids::uuid[]) AND i.user_id = @user_id
    AND i.kind = 'message_issue_draft' ORDER BY i.id FOR UPDATE
);

-- name: DeleteMemberMessageDrafts :exec
DELETE FROM message_issue_drafts WHERE message_issue_drafts.workspace_id = ANY(@workspace_ids::uuid[]) AND id IN (
    SELECT b.id FROM message_issue_drafts b WHERE b.workspace_id = ANY(@workspace_ids::uuid[]) AND b.user_id = @user_id
    ORDER BY b.id FOR UPDATE
);
