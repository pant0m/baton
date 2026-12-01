-- name: ListRuntimeProfiles :many
SELECT * FROM runtime_profiles
WHERE workspace_id = $1
ORDER BY lower(name), slug, id;

-- name: ListEnabledDaemonRuntimeProfiles :many
SELECT * FROM runtime_profiles
WHERE workspace_id = $1 AND machine_id = $2 AND enabled = true
ORDER BY slug, id;

-- name: GetRuntimeProfile :one
SELECT * FROM runtime_profiles
WHERE workspace_id = $1 AND id = $2;

-- name: LockRuntimeProfileForWrite :one
SELECT * FROM runtime_profiles
WHERE workspace_id = $1 AND id = $2
FOR UPDATE;

-- name: CreateRuntimeProfile :one
INSERT INTO runtime_profiles (
    workspace_id, created_by, machine_id, name, slug, protocol_family,
    command_path, fixed_args, env_overrides, description, enabled,
    created_at, updated_at
) VALUES (
    @workspace_id, @created_by, @machine_id, @name, @slug, @protocol_family,
    @command_path, @fixed_args, @env_overrides, @description, @enabled,
    @created_at, @created_at
)
RETURNING *;

-- name: UpdateRuntimeProfile :one
UPDATE runtime_profiles
SET machine_id = @machine_id,
    name = @name,
    command_path = @command_path,
    fixed_args = @fixed_args,
    env_overrides = @env_overrides,
    description = @description,
    enabled = @enabled,
    updated_at = @updated_at
WHERE workspace_id = @workspace_id AND id = @id
RETURNING *;

-- name: DeleteRuntimeProfile :execrows
DELETE FROM runtime_profiles
WHERE workspace_id = $1 AND id = $2;
