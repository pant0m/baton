-- name: ListLabels :many
SELECT * FROM labels
WHERE workspace_id = @workspace_id
ORDER BY lower(name), id
LIMIT @page_size;

-- name: LockLabelsForShare :many
SELECT id FROM labels
WHERE workspace_id = @workspace_id AND id = ANY(@ids::uuid[])
ORDER BY id FOR SHARE;

-- name: CreateLabel :one
INSERT INTO labels (workspace_id, name, color, description, created_at, updated_at)
VALUES (@workspace_id, @name, @color, @description, @created_at, @created_at)
RETURNING *;

-- name: LockLabelForUpdate :one
SELECT * FROM labels WHERE workspace_id = @workspace_id AND id = @id FOR UPDATE;

-- name: UpdateLabel :one
UPDATE labels SET name = @name, color = @color, description = @description, updated_at = @updated_at
WHERE workspace_id = @workspace_id AND id = @id
RETURNING *;

-- name: DeleteLabel :execrows
DELETE FROM labels WHERE workspace_id = @workspace_id AND id = @id;

-- name: DeleteIssueLabelsByLabel :exec
DELETE FROM issue_labels WHERE workspace_id = @workspace_id AND label_id = @label_id;

-- name: DeleteIssueLabelsByIssue :exec
DELETE FROM issue_labels WHERE workspace_id = @workspace_id AND issue_id = @issue_id;

-- name: DeleteIssueLabelsByIDs :many
DELETE FROM issue_labels
WHERE workspace_id = @workspace_id AND issue_id = @issue_id AND label_id = ANY(@label_ids::uuid[])
RETURNING label_id;

-- name: InsertIssueLabels :exec
INSERT INTO issue_labels (workspace_id, issue_id, label_id, created_at)
SELECT @workspace_id, @issue_id, label_id, @created_at
FROM unnest(@label_ids::uuid[]) AS label_id
ON CONFLICT DO NOTHING;

-- name: ListIssueLabelIDs :many
SELECT label_id FROM issue_labels
WHERE workspace_id = @workspace_id AND issue_id = @issue_id
ORDER BY label_id;

-- name: ListLabelsForIssues :many
SELECT il.issue_id, l.id, l.name, l.color
FROM issue_labels il
JOIN labels l ON l.workspace_id = il.workspace_id AND l.id = il.label_id
WHERE il.workspace_id = @workspace_id AND il.issue_id = ANY(@issue_ids::uuid[])
ORDER BY il.issue_id, lower(l.name), l.id;

-- name: GetLabel :one
SELECT * FROM labels WHERE workspace_id = @workspace_id AND id = @id;
