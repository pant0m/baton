-- name: ListIssuePeerAsks :many
SELECT * FROM peer_asks
WHERE workspace_id = @workspace_id AND issue_id = @issue_id
ORDER BY created_at DESC, id DESC;

-- name: GetPeerAsk :one
SELECT * FROM peer_asks
WHERE workspace_id = @workspace_id AND id = @id;

-- name: GetPeerAskByComment :one
SELECT * FROM peer_asks
WHERE workspace_id = @workspace_id AND ask_comment_id = @ask_comment_id;

-- name: GetPeerAskByOpID :one
SELECT * FROM peer_asks
WHERE workspace_id = @workspace_id AND asker_run_id = @asker_run_id AND client_op_id = @client_op_id;

-- name: GetPendingPeerAskForTargetRun :one
SELECT * FROM peer_asks
WHERE workspace_id = @workspace_id AND target_run_id = @target_run_id AND status = 'pending'
ORDER BY created_at ASC, id ASC LIMIT 1;

-- name: LockIssuePendingPeerAsks :many
SELECT * FROM peer_asks
WHERE workspace_id = @workspace_id AND issue_id = @issue_id AND status = 'pending'
ORDER BY id ASC
FOR UPDATE;

-- name: LockPeerAsk :one
SELECT * FROM peer_asks
WHERE workspace_id = @workspace_id AND id = @id
FOR UPDATE;

-- name: LockPendingPeerAsksForTargetRun :many
SELECT * FROM peer_asks
WHERE workspace_id = @workspace_id AND target_run_id = @target_run_id AND status = 'pending'
ORDER BY id ASC
FOR UPDATE;

-- name: CountRunPeerAsks :one
SELECT count(*) FROM peer_asks
WHERE workspace_id = @workspace_id AND asker_run_id = @asker_run_id;

-- name: CountRecentIssuePeerAsks :one
SELECT count(*) FROM peer_asks
WHERE workspace_id = @workspace_id AND issue_id = @issue_id AND created_at >= @since;

-- name: CreatePeerAsk :one
INSERT INTO peer_asks (
    workspace_id, issue_id, asker_agent_id, asker_run_id, target_agent_id,
    ask_comment_id, parent_ask_id, depth, client_op_id, status, resolution,
    target_run_id, expires_at, created_at, updated_at
) VALUES (
    @workspace_id, @issue_id, @asker_agent_id, @asker_run_id, @target_agent_id,
    @ask_comment_id, sqlc.narg('parent_ask_id')::uuid, @depth, sqlc.narg('client_op_id')::text,
    'pending', '', sqlc.narg('target_run_id')::uuid, @expires_at, @created_at, @created_at
)
RETURNING *;

-- name: SetPeerAskTargetRun :one
UPDATE peer_asks
SET target_run_id = sqlc.narg('target_run_id')::uuid, updated_at = @updated_at
WHERE workspace_id = @workspace_id AND id = @id
RETURNING *;

-- name: ResolvePeerAsk :one
UPDATE peer_asks
SET status = @status,
    resolution = @resolution,
    reply_comment_id = sqlc.narg('reply_comment_id')::uuid,
    auto_reply_body = @auto_reply_body,
    resume_state = @resume_state,
    resolved_at = @resolved_at,
    updated_at = @updated_at
WHERE workspace_id = @workspace_id AND id = @id AND status = 'pending'
RETURNING *;

-- name: ListIssuesWithWakeablePeerAsks :many
SELECT DISTINCT workspace_id, issue_id
FROM peer_asks
WHERE resume_state = 'pending' OR (status = 'pending' AND expires_at <= @now::timestamptz)
ORDER BY workspace_id ASC, issue_id ASC
LIMIT 100;

-- name: LockWakeableIssuePeerAsks :many
SELECT * FROM peer_asks
WHERE workspace_id = @workspace_id
  AND issue_id = @issue_id
  AND (resume_state = 'pending' OR (status = 'pending' AND expires_at <= @now::timestamptz))
ORDER BY id ASC
FOR UPDATE;

-- name: MarkPeerAskWakeComplete :one
UPDATE peer_asks
SET reply_comment_id = COALESCE(sqlc.narg('reply_comment_id')::uuid, reply_comment_id),
    resume_state = @resume_state,
    resume_run_id = sqlc.narg('resume_run_id')::uuid,
    updated_at = @updated_at
WHERE workspace_id = @workspace_id AND id = @id
RETURNING *;

-- name: FailPeerAsksForArchivedAgent :many
WITH locked AS MATERIALIZED (
    SELECT p.id FROM peer_asks p
    WHERE p.workspace_id = @workspace_id
      AND p.status = 'pending'
      AND (p.target_agent_id = @agent_id OR p.asker_agent_id = @agent_id)
    ORDER BY p.id ASC
    FOR UPDATE
)
UPDATE peer_asks p
SET status = CASE WHEN p.asker_agent_id = @agent_id THEN 'cancelled' ELSE 'failed' END,
    resolution = CASE WHEN p.asker_agent_id = @agent_id THEN 'asker_archived' ELSE 'target_archived' END,
    resume_state = CASE WHEN p.asker_agent_id = @agent_id THEN 'skipped' ELSE 'pending' END,
    resolved_at = @now,
    updated_at = @now
WHERE p.workspace_id = @workspace_id AND p.id IN (SELECT id FROM locked)
RETURNING *;

-- name: CancelPeerAskOnCommentDelete :many
WITH locked AS MATERIALIZED (
    SELECT p.id FROM peer_asks p
    WHERE p.workspace_id = @workspace_id AND p.ask_comment_id = @ask_comment_id AND p.status = 'pending'
    ORDER BY p.id ASC
    FOR UPDATE
)
UPDATE peer_asks p
SET status = 'cancelled',
    resolution = 'ask_deleted',
    resume_state = 'pending',
    resolved_at = @now,
    updated_at = @now
WHERE p.workspace_id = @workspace_id AND p.id IN (SELECT id FROM locked)
RETURNING *;

-- name: DeleteIssuePeerAsks :exec
WITH locked AS MATERIALIZED (
    SELECT p.id FROM peer_asks p
    WHERE p.workspace_id = @workspace_id AND p.issue_id = @issue_id
    ORDER BY p.id ASC
    FOR UPDATE
)
DELETE FROM peer_asks p
WHERE p.workspace_id = @workspace_id AND p.id IN (SELECT id FROM locked);
