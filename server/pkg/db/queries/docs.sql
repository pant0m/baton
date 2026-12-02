-- name: ListDocs :many
SELECT d.id, d.workspace_id, d.project_id, d.parent_id, d.title, d.icon, d.position, d.revision,
    d.created_by_type, d.created_by_id, d.updated_by_type, d.updated_by_id, d.archived_at, d.created_at, d.updated_at
FROM docs d
WHERE d.workspace_id = @workspace_id
    AND (@include_archived::boolean OR d.archived_at IS NULL)
    AND (
        NOT @filter_viewer::boolean
        OR d.project_id IS NULL
        OR EXISTS (
            SELECT 1 FROM projects p
            WHERE p.workspace_id = d.workspace_id AND p.id = d.project_id
                AND (
                    p.visibility = 'workspace'
                    OR (p.creator_type = 'member' AND p.creator_id = @viewer_user_id::uuid)
                    OR COALESCE(p.lead_type = 'member' AND p.lead_id = @viewer_user_id::uuid, FALSE)
                    OR EXISTS (
                        SELECT 1 FROM project_members pm
                        WHERE pm.workspace_id = p.workspace_id AND pm.project_id = p.id AND pm.user_id = @viewer_user_id::uuid
                    )
                )
        )
    )
    AND (
        NOT @filter_project::boolean
        OR (@project_unassigned::boolean AND d.project_id IS NULL)
        OR (NOT @project_unassigned::boolean AND d.project_id = sqlc.narg(project_id)::uuid)
    )
ORDER BY d.position ASC, d.created_at ASC, d.id ASC;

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

-- name: SetDocRevisionMetadata :exec
UPDATE doc_revisions SET block_authors = @block_authors, run_id = sqlc.narg(run_id),
    source = @source, group_revision = @group_revision, group_started_at = @group_started_at
WHERE workspace_id = @workspace_id AND doc_id = @doc_id AND revision = @revision;

-- name: DocsNeedingHistoryBackfill :many
SELECT DISTINCT workspace_id, doc_id FROM doc_revisions WHERE block_authors IS NULL ORDER BY workspace_id, doc_id;

-- name: PruneDocIntermediateRevisions :exec
DELETE FROM doc_revisions r WHERE r.workspace_id = @workspace_id AND r.doc_id = @doc_id
 AND r.created_at < @cutoff AND r.summary = '' AND r.run_id IS NULL AND r.source IS NULL
 AND EXISTS (SELECT 1 FROM doc_revisions n WHERE n.workspace_id = r.workspace_id AND n.doc_id = r.doc_id
    AND n.group_revision = r.group_revision AND n.revision > r.revision)
 AND NOT EXISTS (SELECT 1 FROM issue_deliverable_versions v WHERE v.workspace_id = r.workspace_id
    AND v.doc_id = r.doc_id AND v.doc_revision = r.revision)
 AND NOT EXISTS (SELECT 1 FROM issue_deliverables d WHERE d.workspace_id = r.workspace_id
    AND d.current_doc_id = r.doc_id AND d.current_doc_revision = r.revision);
