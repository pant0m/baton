-- name: ListDocs :many
SELECT id, workspace_id, project_id, parent_id, title, icon, position, revision,
    created_by_type, created_by_id, updated_by_type, updated_by_id, archived_at, created_at, updated_at
FROM docs
WHERE workspace_id = @workspace_id
    AND (@include_archived::boolean OR archived_at IS NULL)
    AND (
        NOT @filter_project::boolean
        OR (@project_unassigned::boolean AND project_id IS NULL)
        OR (NOT @project_unassigned::boolean AND project_id = sqlc.narg(project_id)::uuid)
    )
ORDER BY position ASC, created_at ASC, id ASC;

-- name: ListWorkspaceDocParents :many
SELECT id, parent_id
FROM docs
WHERE workspace_id = @workspace_id;

-- name: NextDocPosition :one
SELECT COALESCE(MAX(position) + 1000, 1000)::float8
FROM docs
WHERE workspace_id = @workspace_id
    AND parent_id IS NOT DISTINCT FROM sqlc.narg(parent_id)::uuid;

-- name: GetDoc :one
SELECT * FROM docs
WHERE workspace_id = @workspace_id AND id = @id;

-- name: LockDocForWrite :one
SELECT * FROM docs
WHERE workspace_id = @workspace_id AND id = @id
FOR UPDATE;

-- name: CreateDoc :one
INSERT INTO docs (
    workspace_id, project_id, parent_id, title, content, icon, position, revision,
    created_by_type, created_by_id, updated_by_type, updated_by_id, created_at, updated_at
) VALUES (
    @workspace_id, sqlc.narg(project_id), sqlc.narg(parent_id), @title, @content, @icon, @position, 1,
    @actor_type, @actor_id, @actor_type, @actor_id, @now, @now
)
RETURNING *;

-- name: UpdateDocOptimistic :one
UPDATE docs
SET title = @title,
    content = @content,
    icon = @icon,
    project_id = sqlc.narg(project_id),
    archived_at = sqlc.narg(archived_at),
    revision = revision + 1,
    updated_by_type = @updated_by_type,
    updated_by_id = @updated_by_id,
    updated_at = @updated_at
WHERE workspace_id = @workspace_id AND id = @id AND revision = @expected_revision
RETURNING *;

-- name: MoveDoc :one
UPDATE docs
SET parent_id = sqlc.narg(parent_id),
    position = @position,
    updated_by_type = @updated_by_type,
    updated_by_id = @updated_by_id,
    updated_at = @updated_at
WHERE workspace_id = @workspace_id AND id = @id
RETURNING *;

-- name: ReparentDocChildren :exec
UPDATE docs
SET parent_id = sqlc.narg(new_parent_id),
    updated_at = @updated_at
WHERE workspace_id = @workspace_id AND parent_id = @doc_id::uuid;

-- name: ClearDocsProject :exec
UPDATE docs
SET project_id = NULL,
    updated_at = @updated_at
WHERE workspace_id = @workspace_id AND project_id = @project_id::uuid;

-- name: DeleteDoc :exec
DELETE FROM docs
WHERE workspace_id = @workspace_id AND id = @id;

-- name: CreateDocRevision :one
INSERT INTO doc_revisions (
    workspace_id, doc_id, revision, title, content, summary, author_type, author_id, created_at
) VALUES (
    @workspace_id, @doc_id, @revision, @title, @content, @summary, @author_type, @author_id, @created_at
)
RETURNING *;

-- name: ListDocRevisions :many
SELECT * FROM doc_revisions
WHERE workspace_id = @workspace_id AND doc_id = @doc_id
ORDER BY revision DESC;

-- name: GetDocRevision :one
SELECT * FROM doc_revisions
WHERE workspace_id = @workspace_id AND doc_id = @doc_id AND revision = @revision;

-- name: DeleteDocRevisionsByDoc :exec
DELETE FROM doc_revisions
WHERE workspace_id = @workspace_id AND doc_id = @doc_id;

-- name: ListDocComments :many
SELECT * FROM doc_comments
WHERE workspace_id = @workspace_id AND doc_id = @doc_id
ORDER BY created_at ASC, id ASC;

-- name: GetDocComment :one
SELECT * FROM doc_comments
WHERE workspace_id = @workspace_id AND doc_id = @doc_id AND id = @id;

-- name: CreateDocComment :one
INSERT INTO doc_comments (
    workspace_id, doc_id, parent_id, anchor_quote, anchor_prefix, anchor_suffix,
    body, author_type, author_id, chat_id, run_id, created_at, updated_at
) VALUES (
    @workspace_id, @doc_id, sqlc.narg(parent_id), @anchor_quote, @anchor_prefix, @anchor_suffix,
    @body, @author_type, @author_id, sqlc.narg(chat_id), sqlc.narg(run_id), @now, @now
)
RETURNING *;

-- name: UpdateDocComment :one
UPDATE doc_comments
SET body = @body,
    resolved_at = sqlc.narg(resolved_at),
    resolved_by = sqlc.narg(resolved_by),
    updated_at = @updated_at
WHERE workspace_id = @workspace_id AND doc_id = @doc_id AND id = @id
RETURNING *;

-- name: ReparentDocCommentReplies :exec
UPDATE doc_comments
SET parent_id = sqlc.narg(new_parent_id),
    updated_at = @updated_at
WHERE workspace_id = @workspace_id AND doc_id = @doc_id AND parent_id = @comment_id::uuid;

-- name: DeleteDocComment :exec
DELETE FROM doc_comments
WHERE workspace_id = @workspace_id AND doc_id = @doc_id AND id = @id;

-- name: DeleteDocCommentsByDoc :exec
DELETE FROM doc_comments
WHERE workspace_id = @workspace_id AND doc_id = @doc_id;

-- name: IsDocReferencedByDeliverable :one
SELECT EXISTS (
    SELECT 1 FROM issue_deliverables d
    WHERE d.workspace_id = @workspace_id AND d.current_doc_id = @doc_id::uuid
    UNION ALL
    SELECT 1 FROM issue_deliverable_versions v
    WHERE v.workspace_id = @workspace_id AND v.doc_id = @doc_id::uuid
);
