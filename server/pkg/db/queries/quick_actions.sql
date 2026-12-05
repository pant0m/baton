-- name: ListQuickActions :many
SELECT * FROM quick_actions
WHERE workspace_id = @workspace_id
    AND (
        visibility = 'workspace'
        OR (sqlc.narg(viewer_user_id)::uuid IS NOT NULL AND created_by = sqlc.narg(viewer_user_id)::uuid)
    )
ORDER BY created_at ASC, id ASC;

-- name: GetQuickAction :one
SELECT * FROM quick_actions
WHERE workspace_id = $1 AND id = $2;

-- name: LockQuickAction :one
SELECT * FROM quick_actions WHERE workspace_id = @workspace_id AND id = @id FOR UPDATE;

-- name: CreateQuickAction :one
INSERT INTO quick_actions (
    workspace_id, name, description, prompt, target_agent_id, target_squad_id, target_status_key,
    visibility, created_by, created_at, updated_at
) VALUES (
    @workspace_id, @name, @description, @prompt, @target_agent_id, @target_squad_id, @target_status_key,
    @visibility, @created_by, @created_at, @created_at
)
RETURNING *;

-- name: UpdateQuickAction :one
UPDATE quick_actions
SET name = @name, description = @description, prompt = @prompt,
    target_agent_id = @target_agent_id, target_squad_id = @target_squad_id,
    target_status_key = @target_status_key, visibility = @visibility, updated_at = @updated_at
WHERE workspace_id = @workspace_id AND id = @id
RETURNING *;

-- name: DeleteQuickAction :execrows
DELETE FROM quick_actions
WHERE workspace_id = $1 AND id = $2;

-- name: IncrementQuickActionUseCount :exec
UPDATE quick_actions
SET use_count = use_count + 1, updated_at = @updated_at
WHERE workspace_id = @workspace_id AND id = @id;
