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
    env_vars, custom_args, max_concurrency, max_run_tokens, max_run_cost_usd,
    doom_loop_protection, created_by, created_at, updated_at
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $15)
RETURNING *;

-- name: UpdateAgent :one
UPDATE agents SET runtime_id = $3, name = $4, description = $5, instructions = $6,
    model = $7, thinking_level = $8, env_vars = $9, custom_args = $10,
    max_concurrency = $11, max_run_tokens = $12, max_run_cost_usd = $13,
    doom_loop_protection = $14, updated_at = $15
WHERE workspace_id = $1 AND id = $2
RETURNING *;

-- name: SetAgentArchivedAt :one
UPDATE agents SET archived_at = $3, updated_at = $4
WHERE workspace_id = $1 AND id = $2
RETURNING *;

-- name: GetWorkspaceChiefOfStaff :one
SELECT * FROM agents
WHERE workspace_id = $1 AND is_chief_of_staff = TRUE AND archived_at IS NULL
LIMIT 1;

-- name: CreateChiefOfStaffAgent :one
INSERT INTO agents (
    workspace_id, runtime_id, name, description, instructions, model, thinking_level,
    env_vars, custom_args, max_concurrency, is_chief_of_staff, created_by, created_at, updated_at
) VALUES ($1, $2, $3, $4, $5, '', '', '{}'::jsonb, '[]'::jsonb, 6, TRUE, $6, $7, $7)
RETURNING *;

-- name: BindAgentRuntimeIfUnbound :one
UPDATE agents SET runtime_id = $3, updated_at = $4
WHERE workspace_id = $1 AND id = $2 AND runtime_id IS NULL AND archived_at IS NULL
RETURNING *;
