-- name: GetRun :one
SELECT * FROM runs WHERE workspace_id = $1 AND id = $2;

-- name: LockRun :one
SELECT * FROM runs WHERE workspace_id = $1 AND id = $2 FOR UPDATE;

-- name: ListClaimCandidates :many
SELECT r.id, r.agent_id
FROM runs r
JOIN agents a ON a.workspace_id = r.workspace_id AND a.id = r.agent_id
JOIN issues i ON i.workspace_id = r.workspace_id AND i.id = r.issue_id
WHERE r.workspace_id = $1 AND r.status = 'queued'
    AND a.runtime_id = $2 AND a.archived_at IS NULL
    AND (SELECT count(*) FROM runs active WHERE active.workspace_id = r.workspace_id
        AND active.agent_id = r.agent_id AND active.status IN ('claimed', 'running')) < a.max_concurrency
    AND NOT EXISTS (
        SELECT 1 FROM runs live WHERE live.workspace_id = r.workspace_id
            AND live.agent_id = r.agent_id AND live.issue_id = r.issue_id
            AND live.status IN ('claimed', 'running')
    )
ORDER BY CASE i.priority WHEN 'urgent' THEN 0 WHEN 'high' THEN 1
    WHEN 'medium' THEN 2 WHEN 'low' THEN 3 ELSE 4 END, r.created_at, r.id
LIMIT 20;

-- name: CountActiveRuntimeRuns :one
SELECT count(*) FROM runs WHERE workspace_id = $1 AND runtime_id = $2
    AND status IN ('claimed', 'running');

-- name: CountActiveAgentRuns :one
SELECT count(*) FROM runs WHERE workspace_id = $1 AND agent_id = $2
    AND status IN ('claimed', 'running');

-- name: HasActiveAgentIssueRun :one
SELECT EXISTS (
    SELECT 1 FROM runs WHERE workspace_id = $1 AND agent_id = $2 AND issue_id = $3
        AND status IN ('claimed', 'running')
);

-- name: LockQueuedRun :one
SELECT * FROM runs WHERE workspace_id = $1 AND id = $2 AND status = 'queued'
FOR UPDATE SKIP LOCKED;

-- name: ClaimRun :one
UPDATE runs SET status = 'claimed', runtime_id = $3, generation = $4,
    claimed_at = $5, last_heartbeat_at = $5, updated_at = $5
WHERE workspace_id = $1 AND id = $2
RETURNING *;

-- name: RequeueUndeliveredRun :one
UPDATE runs SET status = 'queued', generation = 0,
    claimed_at = NULL, last_heartbeat_at = NULL, updated_at = $3
WHERE workspace_id = $1 AND id = $2
RETURNING *;

-- name: StartRun :one
UPDATE runs SET status = 'running', started_at = $3,
    last_heartbeat_at = $3, updated_at = $3
WHERE workspace_id = $1 AND id = $2
RETURNING *;

-- name: HeartbeatRun :exec
UPDATE runs SET last_heartbeat_at = $3, updated_at = $3
WHERE workspace_id = $1 AND id = $2;

-- name: SetRunTerminal :one
UPDATE runs SET status = $3, failure_kind = $4, failure_message = $5,
    session_id = $6, finished_at = $7, updated_at = $7
WHERE workspace_id = $1 AND id = $2
RETURNING *;

-- name: InsertRunToken :exec
INSERT INTO run_tokens (
    workspace_id, run_id, agent_id, issue_id, token_hash, expires_at, created_at
) VALUES ($1, $2, $3, $4, $5, $6, $7);

-- name: RevokeRunTokens :exec
UPDATE run_tokens SET revoked_at = $3 WHERE workspace_id = $1 AND run_id = $2 AND revoked_at IS NULL;

-- name: FindActiveRunToken :one
SELECT t.* FROM run_tokens t JOIN runs r ON r.workspace_id = t.workspace_id AND r.id = t.run_id
WHERE t.token_hash = $1 AND t.expires_at > sqlc.arg(now)::timestamptz AND t.revoked_at IS NULL
    AND r.status IN ('claimed', 'running');

-- name: GetAgentIssueSession :one
SELECT * FROM agent_issue_sessions WHERE workspace_id = $1 AND agent_id = $2 AND issue_id = $3;

-- name: ListRunProjectResources :many
SELECT * FROM project_resources WHERE workspace_id = $1 AND project_id = $2
ORDER BY position, id;

-- name: LockAgentForRun :one
SELECT * FROM agents WHERE workspace_id = $1 AND id = $2 FOR SHARE;

-- name: EnqueueRun :one
INSERT INTO runs (
    workspace_id, issue_id, agent_id, runtime_id, trigger_kind, triggered_by_type, triggered_by_id,
    status, attempt, retry_of_run_id, created_at, updated_at
) VALUES ($1, $2, $3, $4, $5, $6, $7, 'queued', $8, $9, $10, $10)
RETURNING *;

-- name: GetRunRetry :one
SELECT id FROM runs WHERE workspace_id = $1 AND retry_of_run_id = $2;

-- name: HasUnfinishedIssueRun :one
SELECT EXISTS (
    SELECT 1 FROM runs WHERE workspace_id = $1 AND issue_id = $2 AND status IN ('queued', 'claimed', 'running')
);

-- name: LockUnfinishedIssueRuns :many
SELECT * FROM runs WHERE workspace_id = $1 AND issue_id = $2 AND status IN ('queued', 'claimed', 'running')
ORDER BY id FOR UPDATE;

-- name: LockUnfinishedAgentRuns :many
SELECT * FROM runs WHERE workspace_id = $1 AND agent_id = $2 AND status IN ('queued', 'claimed', 'running')
ORDER BY id FOR UPDATE;

-- name: UpsertAgentIssueSession :exec
INSERT INTO agent_issue_sessions (workspace_id, agent_id, issue_id, runtime_id, session_id, updated_at)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (agent_id, issue_id) DO UPDATE SET
    runtime_id = excluded.runtime_id, session_id = excluded.session_id, updated_at = excluded.updated_at
WHERE agent_issue_sessions.workspace_id = excluded.workspace_id;

-- name: ListRuns :many
SELECT * FROM runs
WHERE workspace_id = $1
    AND (sqlc.narg(issue_id)::uuid IS NULL OR issue_id = sqlc.narg(issue_id))
    AND (sqlc.narg(agent_id)::uuid IS NULL OR agent_id = sqlc.narg(agent_id))
    AND (sqlc.arg(filter_status)::text = '' OR status = sqlc.arg(filter_status))
    AND (NOT sqlc.arg(has_cursor)::boolean OR (created_at, id) < (sqlc.arg(after_created_at)::timestamptz, sqlc.arg(after_id)::uuid))
ORDER BY created_at DESC, id DESC
LIMIT sqlc.arg(page_size);

-- name: GetIssueColumnTopPosition :one
SELECT position FROM issues
WHERE workspace_id = $1 AND status_key = $2
ORDER BY position, id LIMIT 1;

-- name: LockRunStatusForShare :one
SELECT status FROM runs WHERE workspace_id = $1 AND id = $2 FOR SHARE;

-- name: CheckRunTokenForWrite :one
SELECT EXISTS (
    SELECT 1 FROM run_tokens WHERE workspace_id = $1 AND run_id = $2
        AND token_hash = $3 AND revoked_at IS NULL AND expires_at > sqlc.arg(now)::timestamptz
);

-- name: SetRunSession :exec
UPDATE runs SET session_id = $3, updated_at = $4 WHERE workspace_id = $1 AND id = $2;

-- name: ListOrphanRunCandidates :many
SELECT r.id, r.generation FROM runs r
LEFT JOIN runtimes rt ON rt.workspace_id = r.workspace_id AND rt.id = r.runtime_id
WHERE r.workspace_id = $1 AND r.status IN ('claimed', 'running')
  AND (rt.id IS NULL OR r.generation < rt.generation OR r.last_heartbeat_at IS NULL
       OR r.last_heartbeat_at < sqlc.arg(heartbeat_cutoff))
ORDER BY r.id;

-- name: ListSupersededRunCandidates :many
SELECT id, generation FROM runs
WHERE workspace_id = $1 AND runtime_id = $2 AND generation < $3
  AND status IN ('claimed', 'running')
ORDER BY id;
