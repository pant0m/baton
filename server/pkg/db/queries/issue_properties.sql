-- name: ListIssueProperties :many
SELECT * FROM issue_properties
WHERE workspace_id = @workspace_id
ORDER BY (archived_at IS NOT NULL), position, id
LIMIT @page_size;

-- name: ActiveIssuePropertyStats :one
SELECT count(*) AS active, COALESCE(max(position) + 1, 0)::integer AS next_position
FROM issue_properties
WHERE workspace_id = @workspace_id AND archived_at IS NULL;

-- name: LockIssuePropertyForUpdate :one
SELECT * FROM issue_properties WHERE workspace_id = @workspace_id AND id = @id
FOR UPDATE;

-- name: LockIssuePropertyForShare :one
SELECT * FROM issue_properties WHERE workspace_id = @workspace_id AND id = @id
FOR SHARE;

-- name: LockActiveIssueProperties :many
SELECT * FROM issue_properties
WHERE workspace_id = @workspace_id AND archived_at IS NULL
ORDER BY id
FOR UPDATE;

-- name: CreateIssueProperty :one
INSERT INTO issue_properties (workspace_id, name, description, kind, options, position, created_by, created_at, updated_at)
VALUES (@workspace_id, @name, @description, @kind, @options, @position, @created_by, @created_at, @created_at)
RETURNING *;

-- name: UpdateIssueProperty :one
UPDATE issue_properties
SET name = @name, description = @description, options = @options, updated_at = @updated_at
WHERE workspace_id = @workspace_id AND id = @id
RETURNING *;

-- name: SetIssuePropertyArchivedAt :one
UPDATE issue_properties
SET archived_at = sqlc.narg(archived_at), position = @position, updated_at = @updated_at
WHERE workspace_id = @workspace_id AND id = @id
RETURNING *;

-- name: SetIssuePropertyPositions :exec
UPDATE issue_properties
SET position = (ordered.position - 1)::integer
FROM unnest(@ids::uuid[]) WITH ORDINALITY AS ordered(id, position)
WHERE issue_properties.workspace_id = @workspace_id AND issue_properties.id = ordered.id;

-- name: SetIssuePropertyValue :one
-- Changes one key in place so concurrent writes to other properties of the issue are kept.
UPDATE issues
SET property_values = jsonb_set(property_values, ARRAY[@property_key::text], @value::jsonb),
    updated_at = @updated_at
WHERE workspace_id = @workspace_id AND id = @id
    AND octet_length(jsonb_set(property_values, ARRAY[@property_key::text], @value::jsonb)::text) <= @max_bytes::integer
RETURNING *;

-- name: ClearIssuePropertyValue :one
UPDATE issues
SET property_values = property_values - @property_key::text, updated_at = @updated_at
WHERE workspace_id = @workspace_id AND id = @id
RETURNING *;
