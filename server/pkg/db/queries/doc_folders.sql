-- name: ListDocFolders :many
SELECT *
FROM doc_folders
WHERE workspace_id = @workspace_id
    AND deleted_at IS NULL
ORDER BY position ASC, created_at ASC, id ASC;

-- name: ListWorkspaceDocFolderParents :many
SELECT id, parent_id
FROM doc_folders
WHERE workspace_id = @workspace_id
    AND deleted_at IS NULL;

-- name: GetDocFolder :one
SELECT *
FROM doc_folders
WHERE workspace_id = @workspace_id
    AND id = @id
    AND deleted_at IS NULL;

-- name: LockDocFolderForWrite :one
SELECT *
FROM doc_folders
WHERE workspace_id = @workspace_id
    AND id = @id
    AND deleted_at IS NULL
FOR UPDATE;

-- name: NextDocFolderPosition :one
SELECT COALESCE(MAX(position) + 1000, 1000)::float8
FROM doc_folders
WHERE workspace_id = @workspace_id
    AND deleted_at IS NULL
    AND parent_id IS NOT DISTINCT FROM sqlc.narg(parent_id)::uuid;

-- name: CreateDocFolder :one
INSERT INTO doc_folders (
    workspace_id, parent_id, name, position,
    created_by_type, created_by_id, created_at, updated_at
) VALUES (
    @workspace_id, sqlc.narg(parent_id), @name, @position,
    @actor_type, @actor_id, @now, @now
)
RETURNING *;

-- name: UpdateDocFolder :one
UPDATE doc_folders
SET name = @name,
    position = @position,
    updated_at = @updated_at
WHERE workspace_id = @workspace_id
    AND id = @id
    AND deleted_at IS NULL
RETURNING *;

-- name: MoveDocFolder :one
UPDATE doc_folders
SET parent_id = sqlc.narg(parent_id),
    position = @position,
    updated_at = @updated_at
WHERE workspace_id = @workspace_id
    AND id = @id
    AND deleted_at IS NULL
RETURNING *;

-- name: ReparentDocFolderChildren :exec
UPDATE doc_folders
SET parent_id = sqlc.narg(new_parent_id),
    updated_at = @updated_at
WHERE workspace_id = @workspace_id
    AND parent_id = @folder_id::uuid
    AND deleted_at IS NULL;

-- name: ReparentFolderDocs :execrows
UPDATE docs
SET folder_id = sqlc.narg(new_folder_id),
    updated_at = @updated_at
WHERE workspace_id = @workspace_id
    AND folder_id = @folder_id::uuid;

-- name: SoftDeleteDocFolder :exec
UPDATE doc_folders
SET deleted_at = @deleted_at,
    updated_at = @deleted_at
WHERE workspace_id = @workspace_id
    AND id = @id
    AND deleted_at IS NULL;
