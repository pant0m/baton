-- name: CreateWorkspace :one
INSERT INTO workspaces (name, slug, issue_prefix)
VALUES ($1, $2, $3)
RETURNING *;

-- name: GetWorkspaceByID :one
SELECT * FROM workspaces
WHERE id = $1;

-- name: GetWorkspaceBySlug :one
SELECT * FROM workspaces
WHERE slug = $1;

-- name: ListWorkspacesForUser :many
SELECT w.id, w.name, w.slug, w.issue_prefix, w.created_at, m.role
FROM workspaces w
JOIN members m ON m.workspace_id = w.id
WHERE m.user_id = $1
ORDER BY w.created_at, w.id;

-- name: LockWorkspaceForWrite :one
SELECT id FROM workspaces WHERE id = @workspace_id FOR UPDATE;

-- name: ListSweepWorkspaceIDs :many
SELECT id FROM workspaces;

-- name: UpdateWorkspaceName :one
UPDATE workspaces SET name = @name
WHERE id = @id
RETURNING *;

-- name: UpdateWorkspaceCodeSettings :one
UPDATE workspaces SET code_settings = @code_settings
WHERE id = @id
RETURNING *;
