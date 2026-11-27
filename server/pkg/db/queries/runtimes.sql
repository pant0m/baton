-- name: ListRuntimes :many
SELECT * FROM runtimes
WHERE workspace_id = $1
ORDER BY lower(machine_name), cli_kind, id;

-- name: LockMachineRuntimes :many
SELECT * FROM runtimes
WHERE workspace_id = $1 AND machine_id = $2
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
