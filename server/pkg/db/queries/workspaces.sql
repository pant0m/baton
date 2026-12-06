-- name: CreateWorkspace :one
INSERT INTO workspaces (name, slug, issue_prefix)
VALUES ($1, $2, $3)
RETURNING *;

-- name: GetWorkspaceByID :one
SELECT * FROM workspaces
WHERE id = $1 AND deleted_at IS NULL;

-- name: GetWorkspaceBySlug :one
SELECT * FROM workspaces
WHERE slug = $1 AND deleted_at IS NULL;

-- name: ListWorkspacesForUser :many
SELECT w.id, w.name, w.slug, w.issue_prefix, w.agent_issue_completion, w.created_at, m.role
FROM workspaces w
JOIN members m ON m.workspace_id = w.id
WHERE m.user_id = $1 AND w.deleted_at IS NULL
ORDER BY w.created_at, w.id;

-- name: LockWorkspaceForWrite :one
SELECT id FROM workspaces WHERE id = @workspace_id AND deleted_at IS NULL FOR UPDATE;

-- name: LockActiveWorkspaceForShare :one
SELECT id FROM workspaces WHERE id = @workspace_id AND deleted_at IS NULL FOR SHARE;

-- name: ListSweepWorkspaceIDs :many
SELECT id FROM workspaces WHERE deleted_at IS NULL;

-- name: UpdateWorkspaceName :one
UPDATE workspaces SET name = @name, updated_at = now()
WHERE id = @id AND deleted_at IS NULL
RETURNING *;

-- name: UpdateWorkspace :one
UPDATE workspaces
SET name = COALESCE(sqlc.narg(name)::text, name),
    agent_issue_completion = COALESCE(sqlc.narg(agent_issue_completion)::text, agent_issue_completion),
    updated_at = now()
WHERE id = @id AND deleted_at IS NULL
RETURNING *;

-- name: UpdateWorkspaceCodeSettings :one
UPDATE workspaces SET code_settings = @code_settings, updated_at = now()
WHERE id = @id AND deleted_at IS NULL
RETURNING *;

-- name: SoftDeleteWorkspace :exec
UPDATE workspaces SET deleted_at = @now, updated_at = @now
WHERE id = @workspace_id AND deleted_at IS NULL;

-- name: ListDeletedWorkspaceIDs :many
SELECT id FROM workspaces WHERE deleted_at IS NOT NULL ORDER BY deleted_at, id;

-- name: IsWorkspaceDeleted :one
SELECT EXISTS (SELECT 1 FROM workspaces WHERE id = @workspace_id AND deleted_at IS NOT NULL);

-- name: DeleteWorkspaceTombstone :exec
DELETE FROM workspaces WHERE id = @workspace_id AND deleted_at IS NOT NULL;
