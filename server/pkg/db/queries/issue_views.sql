-- name: LockIssueViewOwner :one
SELECT user_id FROM members
WHERE workspace_id = @workspace_id AND user_id = @user_id
FOR UPDATE;

-- name: LockIssueViewProject :one
SELECT id FROM projects
WHERE workspace_id = @workspace_id AND id = @id
FOR SHARE;

-- name: CountIssueViewsByOwner :one
SELECT count(*) FROM issue_views
WHERE workspace_id = @workspace_id AND owner_id = @owner_id;

-- name: CreateIssueView :one
INSERT INTO issue_views (workspace_id, owner_id, name, project_id, layout, filters, shared, created_at, updated_at)
VALUES (@workspace_id, @owner_id, @name, sqlc.narg(project_id), @layout, @filters, @shared, @created_at, @created_at)
RETURNING *;

-- Shared views outlive the author's membership. Access follows the reader's membership.
-- name: ListVisibleIssueViews :many
SELECT sqlc.embed(v), u.name AS owner_name
FROM issue_views v
JOIN members m ON m.workspace_id = v.workspace_id AND m.user_id = @viewer_id
JOIN users u ON u.id = v.owner_id
WHERE v.workspace_id = @workspace_id
  AND v.project_id IS NOT DISTINCT FROM sqlc.narg(project_id)::uuid
  AND (v.owner_id = @viewer_id OR v.shared)
ORDER BY (v.owner_id <> @viewer_id), lower(v.name), v.id
LIMIT @page_size;

-- name: GetVisibleIssueView :one
SELECT sqlc.embed(v), u.name AS owner_name
FROM issue_views v
JOIN members m ON m.workspace_id = v.workspace_id AND m.user_id = @viewer_id
JOIN users u ON u.id = v.owner_id
WHERE v.workspace_id = @workspace_id AND v.id = @id
  AND (v.owner_id = @viewer_id OR v.shared);

-- name: LockIssueViewForUpdate :one
SELECT * FROM issue_views
WHERE workspace_id = @workspace_id AND id = @id AND owner_id = @owner_id
FOR UPDATE;

-- name: UpdateIssueView :one
UPDATE issue_views
SET name = @name, layout = @layout, filters = @filters, shared = @shared, updated_at = @updated_at
WHERE workspace_id = @workspace_id AND id = @id
RETURNING *;

-- name: DeleteIssueView :execrows
DELETE FROM issue_views
WHERE workspace_id = @workspace_id AND id = @id AND owner_id = @owner_id;

-- name: DeleteIssueViewsByProject :exec
DELETE FROM issue_views
WHERE workspace_id = @workspace_id AND project_id = @project_id;

-- Returns the subset of the given references that still exist, tagged by kind.
-- name: ListExistingIssueViewReferences :many
SELECT 'project'::text AS kind, p.id::text AS ref FROM projects p
WHERE p.workspace_id = @workspace_id AND p.id = ANY(@project_ids::uuid[])
UNION ALL
SELECT 'label'::text, l.id::text FROM labels l
WHERE l.workspace_id = @workspace_id AND l.id = ANY(@label_ids::uuid[])
UNION ALL
SELECT 'status'::text, s.key FROM issue_statuses s
WHERE s.workspace_id = @workspace_id AND s.archived_at IS NULL AND s.key = ANY(@status_keys::text[])
UNION ALL
SELECT 'member'::text, m.user_id::text FROM members m
WHERE m.workspace_id = @workspace_id AND m.user_id = ANY(@member_ids::uuid[])
UNION ALL
SELECT 'agent'::text, a.id::text FROM agents a
WHERE a.workspace_id = @workspace_id AND a.id = ANY(@agent_ids::uuid[])
UNION ALL
SELECT 'squad'::text, q.id::text FROM squads q
WHERE q.workspace_id = @workspace_id AND q.id = ANY(@squad_ids::uuid[])
UNION ALL
SELECT 'type'::text, t.key FROM issue_types t
WHERE t.workspace_id = @workspace_id AND t.key = ANY(@type_keys::text[]);
