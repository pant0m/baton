-- name: ListRuntimes :many
SELECT * FROM runtimes
WHERE workspace_id = $1
ORDER BY lower(machine_name), cli_kind, id;

-- name: LockMachineRuntimes :many
SELECT * FROM runtimes
WHERE workspace_id = $1 AND machine_id = $2
ORDER BY id
FOR UPDATE;

-- name: LockRuntimesByCLIKind :many
SELECT * FROM runtimes
WHERE workspace_id = $1 AND cli_kind = $2
ORDER BY id
FOR UPDATE;

-- name: ListMachineRuntimes :many
SELECT * FROM runtimes
WHERE workspace_id = $1 AND machine_id = $2
ORDER BY generation DESC, updated_at DESC, id DESC;

-- name: LockRuntimeForUse :one
SELECT id FROM runtimes
WHERE workspace_id = $1 AND id = $2
FOR SHARE;

-- name: CreateRuntime :one
INSERT INTO runtimes (
    workspace_id, owner_user_id, machine_id, machine_name, cli_kind,
    cli_version, max_concurrency, capabilities, daemon_secret_hash, boot_id, generation, last_heartbeat_at,
    created_at, updated_at
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $12, $12)
RETURNING *;

-- name: UpdateRuntimeRegistration :one
UPDATE runtimes SET machine_name = $3, cli_version = $4, max_concurrency = $5, capabilities = $6,
    boot_id = $7, generation = $8, last_heartbeat_at = $9, updated_at = $10
WHERE workspace_id = $1 AND id = $2
RETURNING *;

-- name: GetRuntime :one
SELECT * FROM runtimes WHERE workspace_id = $1 AND id = $2;

-- name: LockRuntimeForClaim :one
SELECT * FROM runtimes WHERE workspace_id = $1 AND id = $2 FOR UPDATE;

-- name: LockRuntimeForRun :one
SELECT * FROM runtimes WHERE workspace_id = $1 AND id = $2 FOR SHARE;

-- name: TouchRuntimeHeartbeat :exec
UPDATE runtimes SET last_heartbeat_at = $5
WHERE workspace_id = $1 AND id = $2 AND owner_user_id = $3 AND generation = $4;

-- name: ListRuntimeHeartbeatExpirations :many
SELECT id, owner_user_id FROM runtimes
WHERE workspace_id = $1
  AND last_heartbeat_at >= sqlc.arg(window_start)
  AND last_heartbeat_at < sqlc.arg(window_end);

-- name: LockRuntimeAgents :many
SELECT id FROM agents
WHERE workspace_id = $1 AND runtime_id = $2
ORDER BY id
FOR UPDATE;

-- name: HasActiveRuntimeRun :one
SELECT EXISTS (
    SELECT 1 FROM runs WHERE workspace_id = $1 AND runtime_id = $2
        AND status IN ('claimed', 'running')
);

-- name: ClearRunsRuntime :exec
WITH locked AS MATERIALIZED (
    SELECT r.id FROM runs r
    WHERE r.workspace_id = $1 AND r.runtime_id = $2
    ORDER BY r.id
    FOR UPDATE
)
UPDATE runs r SET runtime_id = NULL
WHERE r.workspace_id = $1 AND r.id IN (SELECT id FROM locked);

-- name: UnbindRuntimeAgents :exec
UPDATE agents SET runtime_id = NULL, updated_at = $3
WHERE workspace_id = $1 AND runtime_id = $2;

-- name: DeleteRuntime :execrows
DELETE FROM runtimes WHERE workspace_id = $1 AND id = $2;
