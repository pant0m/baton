-- name: CreateWakeup :one
INSERT INTO wakeups (
    workspace_id, issue_id, chat_id, agent_id, created_by_type, created_by_id,
    prompt, fire_at, status, created_at, updated_at
) VALUES (
    @workspace_id, sqlc.narg(issue_id), sqlc.narg(chat_id), @agent_id, @created_by_type, @created_by_id,
    @prompt, @fire_at, 'pending', @now, @now
)
RETURNING *;

-- name: ListIssueWakeups :many
SELECT * FROM wakeups
WHERE workspace_id = @workspace_id AND issue_id = @issue_id::uuid
ORDER BY CASE WHEN status = 'pending' THEN 0 ELSE 1 END, fire_at ASC, created_at DESC, id DESC;

-- name: ListChatWakeups :many
SELECT * FROM wakeups
WHERE workspace_id = @workspace_id AND chat_id = @chat_id::uuid
ORDER BY CASE WHEN status = 'pending' THEN 0 ELSE 1 END, fire_at ASC, created_at DESC, id DESC;

-- name: CountPendingIssueWakeups :one
SELECT count(*) FROM wakeups
WHERE workspace_id = @workspace_id AND issue_id = @issue_id::uuid AND status = 'pending';

-- name: CountPendingChatWakeups :one
SELECT count(*) FROM wakeups
WHERE workspace_id = @workspace_id AND chat_id = @chat_id::uuid AND status = 'pending';

-- name: LockWakeupForUpdate :one
SELECT * FROM wakeups
WHERE workspace_id = @workspace_id AND id = @id
FOR UPDATE;

-- name: UpdatePendingWakeup :one
UPDATE wakeups
SET fire_at = @fire_at,
    prompt = @prompt,
    status = @status,
    updated_at = @updated_at
WHERE workspace_id = @workspace_id AND id = @id AND status = 'pending'
RETURNING *;

-- name: DeleteWakeup :execrows
DELETE FROM wakeups
WHERE workspace_id = @workspace_id AND id = @id;

-- name: LockNextDueWakeup :one
SELECT * FROM wakeups
WHERE status = 'pending' AND fire_at <= @now
ORDER BY fire_at ASC, id ASC
LIMIT 1
FOR UPDATE SKIP LOCKED;

-- name: MarkWakeupFired :one
UPDATE wakeups
SET status = 'fired',
    fired_run_id = @fired_run_id::uuid,
    failure_reason = '',
    updated_at = @updated_at
WHERE workspace_id = @workspace_id AND id = @id
RETURNING *;

-- name: MarkWakeupFailed :one
UPDATE wakeups
SET status = 'failed',
    failure_reason = @failure_reason,
    updated_at = @updated_at
WHERE workspace_id = @workspace_id AND id = @id
RETURNING *;

-- name: DeleteWakeupsByIssue :exec
DELETE FROM wakeups
WHERE workspace_id = @workspace_id AND issue_id = @issue_id::uuid;

-- name: DeleteWakeupsByChat :exec
DELETE FROM wakeups
WHERE workspace_id = @workspace_id AND chat_id = @chat_id::uuid;

-- name: CancelPendingWakeupsByAgent :many
UPDATE wakeups
SET status = 'cancelled',
    failure_reason = 'agent archived',
    updated_at = @updated_at
WHERE workspace_id = @workspace_id AND agent_id = @agent_id AND status = 'pending'
RETURNING *;
