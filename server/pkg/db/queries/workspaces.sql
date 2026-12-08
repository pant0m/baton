-- name: CreateWorkspace :one
INSERT INTO workspaces (name, slug, issue_prefix)
VALUES ($1, $2, $3)
RETURNING *;

-- name: InitWorkspaceIssueCounter :exec
INSERT INTO workspace_issue_counters (workspace_id, issue_counter)
VALUES (@workspace_id, 0)
ON CONFLICT (workspace_id) DO NOTHING;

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

-- name: ListUsersWithNoOtherActiveWorkspaces :many
SELECT m.user_id
FROM members m
WHERE m.workspace_id = @workspace_id
  AND m.user_id <> @actor_id
  AND NOT EXISTS (
      SELECT 1
      FROM members other
      JOIN workspaces w ON w.id = other.workspace_id AND w.deleted_at IS NULL
      WHERE other.user_id = m.user_id AND other.workspace_id <> @workspace_id
  )
ORDER BY m.user_id;
