-- name: LockIssueForComment :one
SELECT id FROM issues WHERE workspace_id = @workspace_id AND id = @id FOR SHARE;

-- name: GetComment :one
SELECT * FROM comments WHERE workspace_id = @workspace_id AND id = @id;

-- name: LockCommentForWrite :one
SELECT * FROM comments WHERE workspace_id = @workspace_id AND id = @id FOR UPDATE;

-- name: CreateComment :one
WITH bumped AS (
    UPDATE issues
    SET activity_seq = activity_seq + 1
    WHERE workspace_id = @workspace_id AND id = @issue_id
    RETURNING activity_seq
)
INSERT INTO comments (
    workspace_id, issue_id, root_id, reply_to_id, author_type, author_id, body, is_note, mentions, client_op_id, author_squad_id, author_is_guest, issue_seq, created_at, updated_at, source_run_id
)
VALUES (
    @workspace_id, @issue_id, @root_id, @reply_to_id, @author_type, @author_id, @body, @is_note, @mentions, @client_op_id, @author_squad_id, @author_is_guest, (SELECT activity_seq FROM bumped), @created_at, @created_at, @source_run_id
)
RETURNING *;

-- name: EditComment :one
UPDATE comments
SET body = @body, is_note = @is_note, mentions = @mentions, revision = revision + 1, updated_at = @updated_at
WHERE workspace_id = @workspace_id AND id = @id
RETURNING *;

-- name: MarkCommentDeleted :exec
UPDATE comments
SET body = '', is_note = false, mentions = '[]'::jsonb, resolved_at = NULL, resolved_by = NULL,
    pinned_at = NULL, pinned_by_type = NULL, pinned_by_id = NULL, deleted_at = @deleted_at, updated_at = @deleted_at
WHERE workspace_id = @workspace_id AND id = @id;

-- name: SetCommentResolved :one
UPDATE comments
SET resolved_at = sqlc.narg(resolved_at),
    resolved_by = sqlc.narg(resolved_by),
    updated_at = @updated_at
WHERE workspace_id = @workspace_id AND id = @id
RETURNING *;

-- name: SetCommentPinned :one
UPDATE comments
SET pinned_at = sqlc.narg(pinned_at),
    pinned_by_type = sqlc.narg(pinned_by_type),
    pinned_by_id = sqlc.narg(pinned_by_id)
WHERE workspace_id = @workspace_id AND id = @id
RETURNING *;

-- name: CountIssuePinnedComments :one
SELECT count(*) FROM comments
WHERE workspace_id = @workspace_id AND issue_id = @issue_id AND pinned_at IS NOT NULL;

-- name: DeleteComment :exec
DELETE FROM comments WHERE workspace_id = @workspace_id AND id = @id;

-- name: CommentHasReplies :one
SELECT EXISTS (
    SELECT 1 FROM comments WHERE workspace_id = @workspace_id AND issue_id = @issue_id AND root_id = @root_id
);

-- name: DeleteIssueComments :exec
WITH locked AS MATERIALIZED (
    SELECT c.id FROM comments c WHERE c.workspace_id = @workspace_id AND c.issue_id = @issue_id
    ORDER BY COALESCE(c.root_id, c.id), c.root_id IS NOT NULL, c.id
    FOR UPDATE
)
DELETE FROM comments c WHERE c.workspace_id = @workspace_id AND c.issue_id = @issue_id AND c.id IN (SELECT locked.id FROM locked);

-- name: ListIssueComments :many
SELECT * FROM comments WHERE workspace_id = @workspace_id AND issue_id = @issue_id
ORDER BY created_at DESC, id DESC
LIMIT @page_size;

-- name: ListLatestChatIssueComments :many
SELECT author_type, author_id, created_at, body
FROM comments
WHERE workspace_id = @workspace_id AND issue_id = @issue_id AND deleted_at IS NULL
ORDER BY created_at DESC, id DESC
LIMIT 5;

-- name: GetLatestIssueAgentCommentBody :one
SELECT body FROM comments
WHERE workspace_id = @workspace_id AND issue_id = @issue_id
    AND author_type = 'agent' AND author_id = @author_id AND deleted_at IS NULL
ORDER BY created_at DESC, issue_seq DESC, id DESC
LIMIT 1;

-- name: GetCommentByClientOpID :one
SELECT * FROM comments WHERE workspace_id = @workspace_id AND issue_id = @issue_id
    AND author_type = @author_type AND author_id = @author_id AND client_op_id = @client_op_id;

-- name: ListThreadAgentAuthors :many
SELECT * FROM comments WHERE workspace_id = @workspace_id AND issue_id = @issue_id
    AND (id = @thread_root_id OR root_id = @thread_root_id)
    AND author_type = 'agent' AND author_id <> @excluded_author_id AND deleted_at IS NULL AND NOT is_note
ORDER BY created_at DESC, id DESC;

-- name: ListIssueDeltaCommentsInternal :many
SELECT recent.* FROM (
    SELECT c.* FROM comments c
    LEFT JOIN runs r ON r.workspace_id = c.workspace_id AND r.id = c.source_run_id
    WHERE c.workspace_id = @workspace_id
        AND c.issue_id = @issue_id
        AND deleted_at IS NULL
        AND NOT is_note
        AND issue_seq > @after_issue_seq
        AND issue_seq <= @up_to_issue_seq
        AND (r.id IS NULL OR r.agent_id <> @agent_id OR r.runtime_id IS DISTINCT FROM sqlc.arg('runtime_id')::uuid)
    ORDER BY issue_seq DESC, c.id DESC LIMIT 30
) recent
ORDER BY issue_seq ASC, id ASC;
