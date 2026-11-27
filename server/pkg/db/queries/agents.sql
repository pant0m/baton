-- name: ListAgents :many
SELECT * FROM agents
WHERE workspace_id = $1 AND (archived_at IS NULL OR sqlc.arg(include_archived)::boolean)
ORDER BY lower(name), id;

-- name: GetAgent :one
SELECT * FROM agents WHERE workspace_id = $1 AND id = $2;

-- name: LockActiveAgentsForUse :many
SELECT id FROM agents
WHERE workspace_id = $1 AND id = ANY(sqlc.arg(ids)::uuid[]) AND archived_at IS NULL
ORDER BY id
FOR SHARE;

-- name: LockAgentForWrite :one
SELECT * FROM agents WHERE workspace_id = $1 AND id = $2
FOR UPDATE;

-- name: CreateAgent :one
INSERT INTO agents (
    workspace_id, runtime_id, name, description, instructions, model, thinking_level,
    env_vars, custom_args, max_concurrency, created_by, created_at, updated_at
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $12)
RETURNING *;

-- name: UpdateAgent :one
UPDATE agents SET runtime_id = $3, name = $4, description = $5, instructions = $6,
    model = $7, thinking_level = $8, env_vars = $9, custom_args = $10,
    max_concurrency = $11, updated_at = $12
WHERE workspace_id = $1 AND id = $2
RETURNING *;

-- name: SetAgentArchivedAt :one
UPDATE agents SET archived_at = $3, updated_at = $4
WHERE workspace_id = $1 AND id = $2
RETURNING *;
