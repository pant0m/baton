-- name: ListIssueStatuses :many
SELECT * FROM issue_statuses
WHERE workspace_id = $1 AND archived_at IS NULL
ORDER BY CASE category
    WHEN 'unstarted' THEN 1
    WHEN 'started' THEN 2
    WHEN 'done' THEN 3
    WHEN 'closed' THEN 4
END, position, key;

-- name: LockActiveIssueStatusForUpdate :one
SELECT * FROM issue_statuses
WHERE workspace_id = $1 AND key = $2 AND archived_at IS NULL
FOR UPDATE;

-- name: LockActiveIssueStatusForUse :one
SELECT * FROM issue_statuses
WHERE workspace_id = $1 AND key = $2 AND archived_at IS NULL
FOR SHARE;

-- name: ListIssueStatusKeys :many
SELECT key FROM issue_statuses WHERE workspace_id = $1;

-- name: LockActiveIssueStatusKeysByCategory :many
SELECT key, position FROM issue_statuses
WHERE workspace_id = $1 AND category = $2 AND archived_at IS NULL
ORDER BY key COLLATE "C"
FOR NO KEY UPDATE;

-- name: NextIssueStatusPosition :one
SELECT (COALESCE(max(position), -1) + 1)::int FROM issue_statuses
WHERE workspace_id = $1 AND category = $2 AND archived_at IS NULL;

-- name: CreateIssueStatus :one
INSERT INTO issue_statuses (workspace_id, key, name, category, color, position, is_builtin, created_at, updated_at)
VALUES (@workspace_id, @key, @name, @category, @color, @position, @is_builtin, @created_at, @created_at)
RETURNING *;

-- name: UpdateIssueStatus :one
UPDATE issue_statuses SET name = $3, color = $4, updated_at = $5
WHERE workspace_id = $1 AND key = $2 AND archived_at IS NULL
RETURNING *;

-- name: ReorderIssueStatuses :execrows
UPDATE issue_statuses AS s SET position = ordered.ordinality - 1, updated_at = @updated_at
FROM unnest(@keys::text[]) WITH ORDINALITY AS ordered(key, ordinality)
WHERE s.workspace_id = @workspace_id AND s.category = @category AND s.archived_at IS NULL
    AND s.key = ordered.key AND s.position <> ordered.ordinality - 1;

-- name: ArchiveIssueStatus :exec
UPDATE issue_statuses SET archived_at = @updated_at, updated_at = @updated_at
WHERE workspace_id = $1 AND key = $2 AND archived_at IS NULL;

-- name: GetIssueStatusCategory :one
SELECT category FROM issue_statuses WHERE workspace_id = @workspace_id AND key = @key;
