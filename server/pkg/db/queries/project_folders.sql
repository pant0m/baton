-- name: ListProjectFolders :many
SELECT * FROM project_folders
WHERE workspace_id = @workspace_id
ORDER BY position ASC, created_at ASC, id ASC;

-- name: LockProjectFolderForShare :one
SELECT * FROM project_folders
WHERE workspace_id = @workspace_id AND id = @id
FOR SHARE;

-- name: LockProjectFolderForWrite :one
SELECT * FROM project_folders
WHERE workspace_id = @workspace_id AND id = @id
FOR UPDATE;

-- name: NextProjectFolderPosition :one
SELECT coalesce(max(position)::bigint + 1, 0)::bigint FROM project_folders
WHERE workspace_id = @workspace_id;

-- name: CreateProjectFolder :one
INSERT INTO project_folders (
    workspace_id, name, position, created_by, created_at, updated_at
) VALUES (
    @workspace_id, @name, @position, @created_by, @created_at, @created_at
)
RETURNING *;

-- name: UpdateProjectFolder :one
UPDATE project_folders
SET name = @name, position = @position, updated_at = @updated_at
WHERE workspace_id = @workspace_id AND id = @id
RETURNING *;

-- name: DeleteProjectFolder :execrows
DELETE FROM project_folders
WHERE workspace_id = @workspace_id AND id = @id;

-- name: LockProjectsInFolder :many
SELECT id FROM projects
WHERE workspace_id = @workspace_id AND folder_id = @folder_id::uuid
ORDER BY id FOR UPDATE;

-- name: ClearProjectsFolder :execrows
UPDATE projects
SET folder_id = NULL, updated_at = @updated_at
WHERE workspace_id = @workspace_id AND folder_id = @folder_id::uuid;

-- name: LockProjectFolderIDs :many
SELECT id FROM project_folders WHERE workspace_id = @workspace_id ORDER BY id FOR UPDATE;

-- name: ReorderProjectFolders :many
UPDATE project_folders f SET position = ordered.ordinality - 1, updated_at = @updated_at
FROM unnest(@folder_ids::uuid[]) WITH ORDINALITY AS ordered(id, ordinality)
WHERE f.workspace_id = @workspace_id AND f.id = ordered.id AND f.position <> ordered.ordinality - 1
RETURNING f.id;
