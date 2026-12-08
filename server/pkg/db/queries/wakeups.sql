-- name: CreateWakeup :one
INSERT INTO wakeups (
    workspace_id, issue_id, chat_id, agent_id, created_by_type, created_by_id,
    prompt, summary, fire_at, status, created_at, updated_at,
    kind, condition_type, watched_issue_id, watched_issue_identifier, watched_issue_title,
    watched_statuses, watched_pr_states, watched_run_id, watched_member_id, created_run_id, creator_user_id,
    mode, max_fires, deadline_action, next_fire_at, interval_minutes, daily_time, time_zone,
    watched_assignee_type, watched_assignee_id, watched_label_id, watched_agent_id, watched_outcomes
) VALUES (
    @workspace_id, sqlc.narg(issue_id), sqlc.narg(chat_id), @agent_id, @created_by_type, @created_by_id,
    @prompt, @summary, @fire_at, 'pending', @now, @now,
    @kind, @condition_type, sqlc.narg(watched_issue_id), @watched_issue_identifier, @watched_issue_title,
    COALESCE(@watched_statuses::text[], '{}'), COALESCE(@watched_pr_states::text[], '{}'),
    sqlc.narg(watched_run_id), sqlc.narg(watched_member_id), sqlc.narg(created_run_id), sqlc.narg(creator_user_id),
    @mode, @max_fires, @deadline_action, sqlc.narg(next_fire_at), @interval_minutes, @daily_time, @time_zone,
    @watched_assignee_type, sqlc.narg(watched_assignee_id), sqlc.narg(watched_label_id), sqlc.narg(watched_agent_id), COALESCE(@watched_outcomes::text[], '{}')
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

-- name: ListPendingChatConditionWakeups :many
SELECT * FROM wakeups
WHERE workspace_id = @workspace_id AND chat_id = @chat_id::uuid AND kind = 'condition' AND status = 'pending'
ORDER BY id;

-- name: RescheduleChatWakeup :one
UPDATE wakeups
SET fire_at = @fire_at, prompt = @prompt, summary = @summary, next_fire_at = sqlc.narg(next_fire_at),
    mode = @mode, max_fires = @max_fires, deadline_action = @deadline_action,
    watched_issue_identifier = @watched_issue_identifier, watched_issue_title = @watched_issue_title,
    updated_at = @updated_at
WHERE workspace_id = @workspace_id AND chat_id = @chat_id::uuid AND id = @id AND status = 'pending'
RETURNING *;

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
WHERE wakeups.workspace_id = @workspace_id AND wakeups.id = @id
    AND EXISTS (SELECT 1 FROM workspaces WHERE workspaces.id = wakeups.workspace_id AND deleted_at IS NULL)
FOR UPDATE;

-- name: UpdateWakeup :one
UPDATE wakeups
SET fire_at = @fire_at,
    prompt = @prompt,
    next_fire_at = sqlc.narg(next_fire_at),
    interval_minutes = @interval_minutes,
    status = @status,
    failure_reason = '',
    updated_at = @updated_at
WHERE workspace_id = @workspace_id AND id = @id
RETURNING *;

-- name: DeleteWakeup :execrows
DELETE FROM wakeups
WHERE workspace_id = @workspace_id AND id = @id;

-- name: ListWakeupCandidates :many
SELECT w.* FROM workspaces ws JOIN wakeups w ON w.workspace_id = ws.id
WHERE ws.deleted_at IS NULL AND w.status = 'pending' AND (w.fire_at <= @now OR w.next_fire_at <= @now OR (w.kind = 'condition' AND w.condition_type <> 'periodic'))
ORDER BY w.fire_at ASC, w.id ASC;

-- name: MarkWakeupFired :one
UPDATE wakeups
SET status = @status,
    fired_run_id = @fired_run_id::uuid,
    fire_count = fire_count + 1,
    next_fire_at = sqlc.narg(next_fire_at),
    event_at = sqlc.narg(event_at),
    event_id = sqlc.narg(event_id),
    matched_keys = COALESCE(@matched_keys::text[], '{}'),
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

-- name: CancelPendingWakeupsForProjectUser :many
WITH locked AS (
    SELECT w.id FROM wakeups w
    JOIN issues i ON i.workspace_id = w.workspace_id AND i.id = w.issue_id
    WHERE w.workspace_id = @workspace_id
      AND i.project_id = @project_id::uuid
      AND w.status = 'pending'
      AND (w.creator_user_id = @user_id::uuid OR (w.created_by_type = 'member' AND w.created_by_id = @user_id::uuid))
    ORDER BY w.id FOR UPDATE OF w
)
UPDATE wakeups
SET status = 'cancelled',
    next_fire_at = NULL,
    updated_at = @updated_at
WHERE wakeups.workspace_id = @workspace_id AND wakeups.id IN (SELECT id FROM locked)
RETURNING wakeups.*;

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

-- name: ExpireWakeup :one
UPDATE wakeups
SET status = 'expired', fired_reason = 'deadline', observed = @observed, next_fire_at = NULL, updated_at = @updated_at
WHERE workspace_id = @workspace_id AND id = @id
RETURNING *;

-- name: SetWakeupMatches :exec
UPDATE wakeups SET matched_keys = @matched_keys
WHERE workspace_id = @workspace_id AND id = @id;

-- name: IssuesWithPendingWakeups :many
SELECT DISTINCT issue_id::uuid AS issue_id FROM wakeups
WHERE workspace_id = @workspace_id AND issue_id = ANY(@issue_ids::uuid[]) AND status = 'pending';

-- name: ListQueuedWakeupRunIDs :many
SELECT id FROM runs
WHERE workspace_id = @workspace_id AND wakeup_id = @wakeup_id AND status = 'queued'
ORDER BY id;

-- name: ListLocalMemberCommentWakeups :many
SELECT * FROM wakeups
WHERE workspace_id = @workspace_id AND issue_id = @issue_id
  AND watched_issue_id = issue_id AND condition_type = 'member_comment' AND status = 'pending'
  AND fire_at > @now AND (watched_member_id IS NULL OR watched_member_id = @member_id)
ORDER BY id;

-- name: WatchWakeupMemberComment :one
SELECT c.id, c.created_at FROM comments c
JOIN members m ON m.workspace_id = c.workspace_id AND m.user_id = c.author_id
WHERE c.workspace_id = @workspace_id AND c.issue_id = @issue_id
    AND c.author_type = 'member' AND c.deleted_at IS NULL AND NOT c.is_note
    AND (c.created_at > @after OR (c.created_at = @after AND c.id > sqlc.narg(after_id)::uuid))
    AND (sqlc.narg(member_id)::uuid IS NULL OR c.author_id = sqlc.narg(member_id))
    AND NOT EXISTS (
        SELECT 1 FROM run_inputs i
        JOIN runs r ON r.workspace_id = i.workspace_id AND r.id = i.run_id
        WHERE i.workspace_id = c.workspace_id AND i.source_comment_id = c.id AND r.wakeup_id IS NOT NULL
    )
ORDER BY c.created_at, c.id LIMIT 1;

-- name: WatchWakeupIssueRun :one
SELECT id, status, finished_at FROM runs
WHERE workspace_id = @workspace_id AND issue_id = @issue_id
    AND status = ANY(@outcomes::text[])
    AND (finished_at > @after OR (finished_at = @after AND id > sqlc.narg(after_id)::uuid))
    AND (sqlc.narg(agent_id)::uuid IS NULL OR agent_id = sqlc.narg(agent_id))
    AND wakeup_id IS DISTINCT FROM @wakeup_id::uuid
ORDER BY finished_at, id LIMIT 1;

-- name: WatchWakeupField :one
SELECT public_id, created_at, details, action FROM issue_activities
WHERE workspace_id = @workspace_id AND issue_id = @issue_id
    AND (created_at > @after OR (created_at = @after AND public_id > sqlc.narg(after_id)::uuid))
    AND source_wakeup_id IS DISTINCT FROM @wakeup_id::uuid
    AND (
        (@field::text = 'issue_status' AND action = 'status_changed' AND details->>'to' = ANY(@statuses::text[]))
        OR (@field = 'issue_assignee' AND (
            (action = 'assignee_changed' AND details->'to'->>'type' = @assignee_type::text AND details->'to'->>'id' = @assignee_id::text)
            OR (action = 'status_changed' AND details->'handoff'->>'type' = @assignee_type AND details->'handoff'->>'id' = @assignee_id)))
        OR (@field = 'issue_label' AND action = 'labels_added' AND jsonb_exists(details->'ids', @label_id::text))
        OR (@field = 'review_decided' AND
            (action IN ('review_approved', 'review_returned') OR (action = 'review_cancelled' AND actor_type = 'member')))
    )
ORDER BY created_at, public_id LIMIT 1;

-- name: LatestChildWakeupOrigin :one
SELECT a.source_wakeup_id FROM issue_activities a
LEFT JOIN issues c ON c.workspace_id = a.workspace_id AND c.id = a.issue_id
WHERE a.workspace_id = @workspace_id AND (
    (a.action IN ('created', 'status_changed', 'parent_changed') AND c.parent_id = @parent_id::uuid)
    OR (a.action = 'parent_changed' AND a.details->>'from' = CAST(@parent_id::uuid AS text))
)
ORDER BY a.created_at DESC, a.id DESC LIMIT 1;

-- name: RecordWakeupSilentCheckin :one
UPDATE wakeups
SET last_checkin_at = @checked_in_at, last_checkin_note = @note, updated_at = @checked_in_at
WHERE workspace_id = @workspace_id AND id = @id
RETURNING *;
