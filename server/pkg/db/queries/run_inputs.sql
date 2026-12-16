-- name: InsertRunInput :one
INSERT INTO run_inputs (
    workspace_id, run_id, kind, source_comment_id, source_chat_message_id, source_run_id, root_id,
    squad_id, squad_role, is_guest, author_type, author_id, body, status, created_at, updated_at
)
VALUES (
    @workspace_id, @run_id, @kind, @source_comment_id, @source_chat_message_id, @source_run_id, @root_id,
    @squad_id, @squad_role, @is_guest, @author_type, @author_id, @body, @status, @created_at, @created_at
)
RETURNING *;

-- name: LockRunInputs :many
SELECT * FROM run_inputs
WHERE workspace_id = @workspace_id AND id = ANY(@ids::uuid[])
ORDER BY id FOR UPDATE;

-- name: ListRunInputs :many
SELECT * FROM run_inputs WHERE workspace_id = @workspace_id AND run_id = @run_id
ORDER BY created_at ASC, id ASC;

-- name: ListPendingRunSteers :many
SELECT * FROM run_inputs
WHERE workspace_id = @workspace_id AND run_id = @run_id AND status = 'pending'
    AND kind IN ('steer_comment', 'steer_chat')
ORDER BY created_at ASC, id ASC;

-- name: ListRunInputsByComment :many
SELECT * FROM run_inputs WHERE workspace_id = @workspace_id AND source_comment_id = @source_comment_id
ORDER BY created_at ASC, id ASC;

-- name: ListCommentSteering :many
SELECT i.source_comment_id, r.agent_id, a.name AS agent_name, i.delivered_at
FROM run_inputs i
JOIN runs r ON r.workspace_id = i.workspace_id AND r.id = i.run_id AND r.issue_id = @issue_id
JOIN agents a ON a.workspace_id = r.workspace_id AND a.id = r.agent_id
WHERE i.workspace_id = @workspace_id AND i.kind = 'steer_comment'
    AND i.source_comment_id = ANY(@comment_ids::uuid[])
ORDER BY i.created_at ASC, i.id ASC;

-- name: ListIssueRunOrigins :many
SELECT r.id AS run_id, c.id AS comment_id, c.deleted_at,
    left(split_part(ltrim(c.body, E'\n\r \t'), E'\n', 1), 160)::text AS excerpt
FROM runs r
CROSS JOIN LATERAL (
    SELECT i.source_comment_id
    FROM run_inputs i
    WHERE i.workspace_id = r.workspace_id AND i.run_id = r.id
        AND i.source_comment_id IS NOT NULL
        AND i.kind IN ('initial_comment', 'followup_comment', 'restart_comment')
    ORDER BY i.created_at, i.id
    LIMIT 1
) origin
JOIN comments c ON c.workspace_id = r.workspace_id AND c.issue_id = r.issue_id AND c.id = origin.source_comment_id
WHERE r.workspace_id = @workspace_id AND r.id = ANY(@run_ids::uuid[])
    AND r.trigger_kind IN ('mention', 'reply', 'squad_dispatch', 'squad_handoff', 'squad_escalation', 'followup', 'restart', 'retry', 'failover');

-- name: ListRunInputsByChatMessage :many
SELECT * FROM run_inputs WHERE workspace_id = @workspace_id AND source_chat_message_id = @source_chat_message_id
ORDER BY created_at ASC, id ASC;

-- name: BundleRunInputs :many
WITH locked AS MATERIALIZED (
    SELECT i.id FROM run_inputs i
    WHERE i.workspace_id = @workspace_id AND i.run_id = @run_id AND status = 'pending' AND bundled_at IS NULL
        AND kind IN ('initial_comment', 'coalesced_comment', 'followup_comment', 'restart_comment')
    ORDER BY i.id FOR UPDATE
), bundled AS (
    UPDATE run_inputs i SET status = 'delivered', bundled_at = @bundled_at,
        delivered_at = @bundled_at, updated_at = @bundled_at
    WHERE i.workspace_id = @workspace_id AND i.run_id = @run_id AND i.id IN (SELECT id FROM locked)
    RETURNING i.*
)
SELECT * FROM bundled
UNION ALL
SELECT * FROM run_inputs i
WHERE i.workspace_id = @workspace_id AND i.run_id = @run_id AND i.bundled_at IS NOT NULL
ORDER BY created_at ASC, id ASC;

-- name: AckRunInput :one
UPDATE run_inputs SET status = @status, failure_reason = @failure_reason,
    delivered_at = CASE WHEN @status = 'delivered' THEN @updated_at::timestamptz ELSE NULL END, updated_at = @updated_at
WHERE workspace_id = @workspace_id AND run_id = @run_id AND id = @id AND status = 'pending'
    AND @status IN ('delivered', 'failed', 'uncertain')
RETURNING *;

-- name: TerminalizePendingRunInputs :many
WITH locked AS MATERIALIZED (
    SELECT i.id FROM run_inputs i
    WHERE i.workspace_id = @workspace_id AND i.run_id = ANY(@run_ids::uuid[]) AND status = 'pending'
    ORDER BY i.id FOR UPDATE
)
UPDATE run_inputs i SET status = @status, failure_reason = @failure_reason, updated_at = @updated_at
WHERE i.workspace_id = @workspace_id AND i.id IN (SELECT id FROM locked)
    AND @status IN ('failed', 'uncertain', 'superseded')
RETURNING *;

-- name: TerminalizeCancelledRunInputs :many
WITH locked AS MATERIALIZED (
    SELECT i.id FROM run_inputs i
    WHERE i.workspace_id = @workspace_id AND i.run_id = ANY(@run_ids::uuid[]) AND i.status = 'pending'
    ORDER BY i.id ASC FOR UPDATE
)
UPDATE run_inputs i
SET status = CASE WHEN i.run_id = ANY(@uncertain_run_ids::uuid[]) THEN 'uncertain' ELSE 'failed' END,
    failure_reason = @failure_reason,
    updated_at = @updated_at
WHERE i.workspace_id = @workspace_id AND i.id IN (SELECT id FROM locked)
RETURNING *;

-- name: MarkRunInputFallbackQueued :one
UPDATE run_inputs SET status = 'fallback_queued', fallback_run_id = @fallback_run_id, updated_at = @updated_at
WHERE workspace_id = @workspace_id AND run_id = @run_id AND id = @id AND status IN ('failed', 'uncertain')
RETURNING *;

-- name: DeleteRunInputsByIssue :exec
WITH locked AS MATERIALIZED (
    SELECT i.id FROM run_inputs i JOIN runs r ON r.workspace_id = i.workspace_id AND r.id = i.run_id
    WHERE i.workspace_id = @workspace_id AND r.issue_id = @issue_id
    ORDER BY i.id FOR UPDATE OF i
)
DELETE FROM run_inputs i WHERE i.workspace_id = @workspace_id AND i.id IN (SELECT id FROM locked);

-- name: DeleteRunInputsByChat :exec
WITH locked AS MATERIALIZED (
    SELECT i.id FROM run_inputs i JOIN runs r ON r.workspace_id = i.workspace_id AND r.id = i.run_id
    WHERE i.workspace_id = @workspace_id AND r.chat_id = @chat_id
    ORDER BY i.id FOR UPDATE OF i
)
DELETE FROM run_inputs i WHERE i.workspace_id = @workspace_id AND i.id IN (SELECT id FROM locked);

-- name: ListIssueRunInputs :many
SELECT i.* FROM run_inputs i JOIN runs r ON r.workspace_id = i.workspace_id AND r.id = i.run_id
WHERE i.workspace_id = @workspace_id AND i.run_id = @run_id AND r.issue_id IS NOT NULL
ORDER BY i.created_at ASC, i.id ASC;
