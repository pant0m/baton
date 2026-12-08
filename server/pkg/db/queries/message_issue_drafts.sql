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

-- name: SettleMessageDraftInbox :exec
UPDATE inbox_items SET read_at = coalesce(read_at, @now),
    issue_id = sqlc.narg(issue_id)::uuid,
    details = details || jsonb_build_object('draft_status', @status::text)
WHERE workspace_id = @workspace_id AND user_id = @user_id AND kind = 'message_issue_draft'
    AND details->>'draft_id' = (@draft_id::uuid)::text;

-- name: GetMessageDraftIssue :one
SELECT (ws.issue_prefix || '-' || i.number::text)::text AS identifier, i.title
FROM issues i JOIN workspaces ws ON ws.id = i.workspace_id
WHERE i.workspace_id = @workspace_id AND i.id = @issue_id AND EXISTS (
    SELECT 1 FROM member_visible_issues v
    WHERE v.workspace_id = i.workspace_id AND v.issue_id = i.id AND v.user_id = @user_id
);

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

-- name: LockWorkspaceMessageDraftSecretsForRotation :many
SELECT id, reply_context_enc
FROM message_issue_drafts
WHERE workspace_id = @workspace_id AND reply_context_enc <> ''
ORDER BY id ASC
FOR UPDATE;

-- name: UpdateMessageDraftReplyContextEnc :exec
UPDATE message_issue_drafts
SET reply_context_enc = @reply_context_enc
WHERE workspace_id = @workspace_id AND id = @id;
