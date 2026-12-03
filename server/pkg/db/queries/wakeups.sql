-- name: CreateWakeup :one
INSERT INTO wakeups (
    workspace_id, issue_id, chat_id, agent_id, created_by_type, created_by_id,
    prompt, fire_at, status, created_at, updated_at,
    kind, condition_type, watched_issue_id, watched_issue_identifier, watched_issue_title,
    watched_statuses, watched_pr_states, watched_run_id, watched_member_id, created_run_id, creator_user_id
) VALUES (
    @workspace_id, sqlc.narg(issue_id), sqlc.narg(chat_id), @agent_id, @created_by_type, @created_by_id,
    @prompt, @fire_at, 'pending', @now, @now,
    @kind, @condition_type, sqlc.narg(watched_issue_id), @watched_issue_identifier, @watched_issue_title,
    COALESCE(@watched_statuses::text[], '{}'), COALESCE(@watched_pr_states::text[], '{}'),
    sqlc.narg(watched_run_id), sqlc.narg(watched_member_id), sqlc.narg(created_run_id), sqlc.narg(creator_user_id)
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

-- name: CountPendingCreatorWakeups :one
SELECT count(*) FROM wakeups
WHERE workspace_id = @workspace_id AND created_by_type = @created_by_type
    AND created_by_id = @created_by_id AND status = 'pending';

-- name: GetWakeup :one
SELECT * FROM wakeups WHERE workspace_id = @workspace_id AND id = @id;

-- name: LockWakeupForUpdate :one
SELECT * FROM wakeups
WHERE workspace_id = @workspace_id AND id = @id
FOR UPDATE;

-- name: UpdateWakeup :one
UPDATE wakeups
SET fire_at = @fire_at,
    prompt = @prompt,
    status = @status,
    failure_reason = '',
    updated_at = @updated_at
WHERE workspace_id = @workspace_id AND id = @id AND (status = 'pending' OR (status = 'failed' AND @status = 'pending'))
RETURNING *;

-- name: DeleteWakeup :execrows
DELETE FROM wakeups
WHERE workspace_id = @workspace_id AND id = @id;

-- name: ListWakeupCandidates :many
SELECT * FROM wakeups
WHERE status = 'pending' AND (fire_at <= @now OR kind = 'condition')
ORDER BY fire_at ASC, id ASC;

-- name: MarkWakeupFired :one
UPDATE wakeups
SET status = 'fired',
    fired_run_id = @fired_run_id::uuid,
    fired_reason = @fired_reason,
    observed = @observed,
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
WITH locked AS (
    SELECT id FROM wakeups
    WHERE workspace_id = @workspace_id AND issue_id = @issue_id::uuid
    ORDER BY id FOR UPDATE
)
DELETE FROM wakeups
WHERE wakeups.workspace_id = @workspace_id AND wakeups.id IN (SELECT id FROM locked);

-- name: DeleteWakeupsByChat :exec
WITH locked AS (
    SELECT id FROM wakeups
    WHERE workspace_id = @workspace_id AND chat_id = @chat_id::uuid
    ORDER BY id FOR UPDATE
)
DELETE FROM wakeups
WHERE wakeups.workspace_id = @workspace_id AND wakeups.id IN (SELECT id FROM locked);

-- name: CancelPendingWakeupsByAgent :many
WITH locked AS (
    SELECT id FROM wakeups
    WHERE wakeups.workspace_id = @workspace_id AND wakeups.agent_id = @agent_id AND wakeups.status = 'pending'
    ORDER BY id FOR UPDATE
)
UPDATE wakeups
SET status = 'cancelled',
    failure_reason = 'agent archived',
    updated_at = @updated_at
WHERE wakeups.workspace_id = @workspace_id AND wakeups.id IN (SELECT id FROM locked)
RETURNING wakeups.*;

-- name: CancelPendingWakeupsByChat :many
WITH locked AS (
    SELECT id FROM wakeups
    WHERE workspace_id = @workspace_id AND chat_id = @chat_id::uuid AND status = 'pending'
    ORDER BY id FOR UPDATE
)
UPDATE wakeups
SET status = 'cancelled', failure_reason = 'chat archived', updated_at = @updated_at
WHERE wakeups.workspace_id = @workspace_id AND wakeups.id IN (SELECT id FROM locked)
RETURNING wakeups.id;

-- name: WatchWakeupMemberComment :one
SELECT c.author_id FROM comments c
JOIN members m ON m.workspace_id = c.workspace_id AND m.user_id = c.author_id
WHERE c.workspace_id = @workspace_id AND c.issue_id = @issue_id
    AND c.author_type = 'member' AND c.created_at > @after
    AND (sqlc.narg(member_id)::uuid IS NULL OR c.author_id = sqlc.narg(member_id))
ORDER BY c.created_at, c.id LIMIT 1;
