-- name: ListDocs :many
SELECT d.id, d.workspace_id, d.project_id, d.parent_id, d.folder_id, d.title, d.icon, d.visibility, d.position, d.revision,
    d.created_by_type, d.created_by_id, d.updated_by_type, d.updated_by_id, d.archived_at, d.created_at, d.updated_at
FROM docs d
WHERE d.workspace_id = @workspace_id
    AND d.purge_pending_at IS NULL
    AND (@include_archived::boolean OR d.archived_at IS NULL)
    AND (
        (d.visibility = 'private'
            AND @allow_private::boolean
            AND @viewer_user_id::uuid <> '00000000-0000-0000-0000-000000000000'::uuid
            AND d.created_by_type = 'member'
            AND d.created_by_id = @viewer_user_id::uuid
            AND EXISTS (
                SELECT 1 FROM members pm_self
                WHERE pm_self.workspace_id = @workspace_id
                  AND pm_self.user_id = @viewer_user_id::uuid
                  AND pm_self.role <> 'guest'
            ))
        OR (d.visibility = 'workspace' AND (
            NOT @filter_viewer::boolean
            OR (d.project_id IS NULL AND NOT EXISTS (SELECT 1 FROM members gm WHERE gm.workspace_id = @workspace_id AND gm.user_id = @viewer_user_id::uuid AND gm.role = 'guest'))
            OR EXISTS (
                SELECT 1 FROM projects p
                WHERE p.workspace_id = d.workspace_id AND p.id = d.project_id
                    AND (
                        (NOT EXISTS (SELECT 1 FROM members gm WHERE gm.workspace_id = @workspace_id AND gm.user_id = @viewer_user_id::uuid AND gm.role = 'guest') AND (p.visibility = 'workspace'
                        OR (p.creator_type = 'member' AND p.creator_id = @viewer_user_id::uuid)
                        OR COALESCE(p.lead_type = 'member' AND p.lead_id = @viewer_user_id::uuid, FALSE)))
                        OR EXISTS (
                            SELECT 1 FROM project_members pm
                            WHERE pm.workspace_id = p.workspace_id AND pm.project_id = p.id AND pm.user_id = @viewer_user_id::uuid
                        )
                    )
            )
        ))
    )
    AND (
        NOT @filter_project::boolean
        OR (@project_unassigned::boolean AND d.project_id IS NULL)
        OR (NOT @project_unassigned::boolean AND d.project_id = sqlc.narg(project_id)::uuid)
    )
    AND (
        NOT @filter_folder::boolean
        OR (@folder_unassigned::boolean AND d.folder_id IS NULL)
        OR (NOT @folder_unassigned::boolean AND d.folder_id = sqlc.narg(folder_id)::uuid)
    )
ORDER BY d.position ASC, d.created_at ASC, d.id ASC;

-- name: ListWorkspaceDocParents :many
SELECT id, parent_id, visibility
FROM docs
WHERE workspace_id = @workspace_id AND purge_pending_at IS NULL;

-- name: NextDocPosition :one
SELECT COALESCE(MAX(position) + 1000, 1000)::float8
FROM docs
WHERE workspace_id = @workspace_id
    AND purge_pending_at IS NULL
    AND visibility = @visibility
    AND parent_id IS NOT DISTINCT FROM sqlc.narg(parent_id)::uuid
    AND folder_id IS NOT DISTINCT FROM sqlc.narg(folder_id)::uuid;

-- name: GetDoc :one
SELECT * FROM docs
WHERE workspace_id = @workspace_id AND id = @id AND purge_pending_at IS NULL;

-- name: LockDocForWrite :one
SELECT * FROM docs
WHERE workspace_id = @workspace_id AND id = @id AND purge_pending_at IS NULL
FOR UPDATE;

-- name: CreateDoc :one
INSERT INTO docs (
    workspace_id, project_id, parent_id, folder_id, title, content, icon, visibility, position, revision,
    created_by_type, created_by_id, updated_by_type, updated_by_id, created_at, updated_at
) VALUES (
    @workspace_id, sqlc.narg(project_id), sqlc.narg(parent_id), sqlc.narg(folder_id), @title, @content, @icon, @visibility, @position, 1,
    @actor_type, @actor_id, @actor_type, @actor_id, @now, @now
)
RETURNING *;

-- name: UpdateDocOptimistic :one
UPDATE docs
SET title = @title,
    content = @content,
    icon = @icon,
    scope_changed_revision = CASE
        WHEN project_id IS DISTINCT FROM sqlc.narg(project_id)::uuid THEN revision + 1
        ELSE scope_changed_revision
    END,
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
    folder_id = sqlc.narg(folder_id),
    position = @position,
    updated_by_type = @updated_by_type,
    updated_by_id = @updated_by_id,
    updated_at = @updated_at
WHERE workspace_id = @workspace_id AND id = @id
RETURNING *;

-- name: ReparentDocChildren :exec
UPDATE docs
SET parent_id = sqlc.narg(new_parent_id),
    folder_id = CASE WHEN sqlc.narg(new_parent_id)::uuid IS NULL THEN sqlc.narg(new_folder_id)::uuid ELSE NULL END,
    updated_at = @updated_at
WHERE workspace_id = @workspace_id AND parent_id = @doc_id::uuid;

-- name: ClearDocsProject :many
WITH target AS (
    SELECT t.id
    FROM docs t
    WHERE t.workspace_id = @workspace_id
      AND t.project_id = @project_id::uuid
    ORDER BY t.id
    FOR UPDATE
)
UPDATE docs d
SET project_id = NULL,
    revision = d.revision + 1,
    scope_changed_revision = d.revision + 1,
    updated_at = @updated_at
FROM target
WHERE d.workspace_id = @workspace_id
  AND d.id = target.id
RETURNING d.*;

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

-- name: ListDocHistoryGroups :many
SELECT r.* FROM doc_revisions r
WHERE r.workspace_id = @workspace_id AND r.doc_id = @doc_id
  AND (r.group_revision=0 OR NOT EXISTS (
    SELECT 1 FROM doc_revisions newer WHERE newer.workspace_id=r.workspace_id AND newer.doc_id=r.doc_id
      AND newer.group_revision=r.group_revision AND newer.revision>r.revision))
ORDER BY r.revision DESC;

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
    body, author_type, author_id, chat_id, run_id, reply_notice, created_at, updated_at
) VALUES (
    @workspace_id, @doc_id, sqlc.narg(parent_id), @anchor_quote, @anchor_prefix, @anchor_suffix,
    @body, @author_type, @author_id, sqlc.narg(chat_id), sqlc.narg(run_id), @reply_notice, @now, @now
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
    UNION ALL
    SELECT 1 FROM doc_revisions r
    WHERE r.workspace_id = @workspace_id AND r.doc_id = @doc_id::uuid AND r.deliverable_pinned
);

-- name: PinDocRevisionForDeliverable :exec
UPDATE doc_revisions SET deliverable_pinned = true
WHERE workspace_id = @workspace_id AND doc_id = @doc_id AND revision = @revision AND NOT deliverable_pinned;

-- name: SetDocRevisionMetadata :exec
UPDATE doc_revisions SET contributors = @contributors, block_authors = @block_authors, run_id = sqlc.narg(run_id),
    source = @source, group_revision = @group_revision, group_started_at = @group_started_at
WHERE workspace_id = @workspace_id AND doc_id = @doc_id AND revision = @revision;

-- name: CountPendingHistoryDocs :one
SELECT count(DISTINCT (workspace_id, doc_id)) FROM doc_revisions WHERE block_authors IS NULL;

-- name: NextPendingHistoryDoc :one
SELECT workspace_id, doc_id FROM doc_revisions WHERE block_authors IS NULL ORDER BY workspace_id, doc_id, revision LIMIT 1;

-- name: DocHistoryPending :one
SELECT EXISTS (SELECT FROM doc_revisions WHERE workspace_id = @workspace_id AND doc_id = @doc_id AND block_authors IS NULL);

-- name: DocHistoryBatch :many
SELECT r.* FROM doc_revisions r WHERE r.workspace_id = @workspace_id AND r.doc_id = @doc_id
 AND r.revision >= (SELECT min(p.revision) FROM doc_revisions p WHERE p.workspace_id = @workspace_id AND p.doc_id = @doc_id AND p.block_authors IS NULL)
ORDER BY r.revision LIMIT 128;

-- name: PreviousRetainedRevision :one
SELECT * FROM doc_revisions WHERE workspace_id = @workspace_id AND doc_id = @doc_id AND revision < @revision
ORDER BY revision DESC LIMIT 1;

-- name: WriteDocHistoryBatch :exec
UPDATE doc_revisions r SET block_authors = batch.authors, group_revision = r.revision, group_started_at = NULL
FROM jsonb_to_recordset(@metadata::jsonb) batch(revision integer, authors jsonb)
WHERE r.workspace_id = @workspace_id AND r.doc_id = @doc_id AND r.revision = batch.revision AND r.block_authors IS NULL;

-- name: PruneDocIntermediateRevisions :exec
DELETE FROM doc_revisions r WHERE r.workspace_id = @workspace_id AND r.group_revision > 0 AND r.revision > r.group_revision
 AND (sqlc.narg(doc_id)::uuid IS NULL OR r.doc_id = sqlc.narg(doc_id)::uuid)
 AND NOT r.deliverable_pinned AND r.created_at < @cutoff AND r.summary = '' AND r.run_id IS NULL AND r.source IS NULL
 AND EXISTS (SELECT 1 FROM doc_revisions n WHERE n.workspace_id = r.workspace_id AND n.doc_id = r.doc_id
    AND n.group_revision = r.group_revision AND n.revision > r.revision)
 AND NOT EXISTS (SELECT 1 FROM issue_deliverable_versions v WHERE v.workspace_id = r.workspace_id
    AND v.doc_id = r.doc_id AND v.doc_revision = r.revision)
 AND NOT EXISTS (SELECT 1 FROM issue_deliverables d WHERE d.workspace_id = r.workspace_id
    AND d.current_doc_id = r.doc_id AND d.current_doc_revision = r.revision);

-- name: GetDocThreadChat :one
SELECT * FROM chats WHERE workspace_id = @workspace_id AND doc_thread_id = @root_id::uuid AND agent_id = @agent_id
ORDER BY created_at DESC,id DESC LIMIT 1;

-- name: ListDocDiscussionRuns :many
SELECT chats.doc_thread_id, sqlc.embed(runs)
FROM doc_comments root
JOIN chats ON chats.workspace_id = root.workspace_id AND chats.doc_id = root.doc_id AND chats.doc_thread_id = root.id
JOIN runs ON runs.workspace_id = chats.workspace_id AND runs.chat_id = chats.id
WHERE root.workspace_id = @workspace_id AND root.doc_id = @doc_id AND root.parent_id IS NULL
    AND runs.status IN ('queued', 'claimed', 'running')
ORDER BY runs.created_at, runs.id;

-- name: CreateDocThreadChat :one
INSERT INTO chats(workspace_id,doc_id,doc_thread_id,owner_user_id,agent_id,title,visibility,auto_mode,created_at,updated_at)
VALUES (@workspace_id,@doc_id,@root_id::uuid,@owner_user_id,@agent_id,@title,'private',true,@now,@now) RETURNING *;

-- name: AttachDocCommentRun :one
UPDATE doc_comments SET chat_id = @chat_id,run_id = @run_id WHERE workspace_id = @workspace_id AND doc_id = @doc_id AND id = @id RETURNING *;

-- name: DeleteDocThreadReplies :exec
DELETE FROM doc_comments WHERE workspace_id = @workspace_id AND doc_id = @doc_id AND parent_id = @root_id::uuid;

-- name: LockDocThreadChats :many
SELECT * FROM chats
WHERE workspace_id = @workspace_id AND doc_id = @doc_id AND doc_thread_id IS NOT NULL
AND (sqlc.narg(root_id)::uuid IS NULL OR doc_thread_id = sqlc.narg(root_id)::uuid)
ORDER BY id ASC
FOR UPDATE;

-- name: LockActiveRunsByChats :many
SELECT * FROM runs
WHERE workspace_id = @workspace_id AND chat_id = ANY(@chat_ids::uuid[])
AND status IN ('queued', 'claimed', 'running')
ORDER BY id ASC
FOR UPDATE;

-- name: UnlinkDocThreadChats :exec
UPDATE chats SET doc_thread_id=NULL WHERE workspace_id = @workspace_id AND doc_id = @doc_id AND doc_thread_id IS NOT NULL
AND (sqlc.narg(root_id)::uuid IS NULL OR doc_thread_id=sqlc.narg(root_id)::uuid);

-- name: UnlinkNonOwnerDocThreadChats :exec
UPDATE chats
SET doc_thread_id = NULL
WHERE workspace_id = @workspace_id
  AND doc_id = @doc_id
  AND doc_thread_id IS NOT NULL
  AND owner_user_id <> @owner_user_id;

-- name: LatestDocThreadAgent :one
SELECT participant.agent_id FROM (
    SELECT author_id AS agent_id, created_at AS participated_at, id, true AS wrote
    FROM doc_comments dc WHERE dc.workspace_id = @workspace_id AND coalesce(dc.parent_id,dc.id) = @root_id::uuid AND dc.author_type = 'agent'
    UNION ALL
    SELECT ch.agent_id, ch.updated_at, ch.id, false FROM chats ch
    WHERE ch.workspace_id = @workspace_id AND ch.doc_thread_id = @root_id::uuid
) participant ORDER BY participated_at DESC, wrote DESC, id DESC LIMIT 1;

-- name: NotifyDocThread :many
INSERT INTO inbox_items(workspace_id,user_id,kind,title,body,actor_type,actor_id,details,created_at)
SELECT d.workspace_id,dr.user_id,CASE WHEN dr.user_id=ANY(@mentions::uuid[]) THEN 'doc_mentioned' ELSE 'doc_comment' END,
 d.title,left(c.body,500),c.author_type,c.author_id,jsonb_build_object('doc_id',d.id,'comment_id',c.id,'root_id',@root_id::uuid,'reply_notice',c.reply_notice),c.created_at
FROM docs d JOIN doc_readers dr ON dr.workspace_id=d.workspace_id AND dr.doc_id=d.id
JOIN doc_comments c ON c.workspace_id=d.workspace_id AND c.doc_id=d.id AND c.id = @comment_id
WHERE d.workspace_id = @workspace_id AND d.id = @doc_id
AND NOT (c.author_type='member' AND c.author_id=dr.user_id)
AND (dr.user_id=ANY(@mentions::uuid[]) OR EXISTS (SELECT 1 FROM doc_comments earlier WHERE earlier.workspace_id=d.workspace_id AND earlier.doc_id=d.id
 AND coalesce(earlier.parent_id,earlier.id) = @root_id::uuid AND earlier.author_type='member' AND earlier.author_id=dr.user_id))
RETURNING *;

-- name: ConnectedDocReaders :many
SELECT user_id FROM doc_readers WHERE workspace_id = @workspace_id AND doc_id = @doc_id AND user_id = ANY(@user_ids::uuid[]);

-- name: ClearDocCommentsChat :exec
UPDATE doc_comments SET chat_id = NULL WHERE workspace_id = @workspace_id AND chat_id = @chat_id::uuid;

-- name: DocHasChildren :one
SELECT EXISTS (
    SELECT 1 FROM docs
    WHERE workspace_id = @workspace_id
      AND parent_id = @doc_id::uuid
      AND purge_pending_at IS NULL
);

-- name: SetDocVisibility :one
UPDATE docs
SET visibility = @visibility,
    project_id = sqlc.narg(project_id),
    folder_id = sqlc.narg(folder_id),
    parent_id = NULL,
    position = @position,
    revision = revision + 1,
    scope_changed_revision = revision + 1,
    updated_by_type = @updated_by_type,
    updated_by_id = @updated_by_id,
    updated_at = @updated_at
WHERE workspace_id = @workspace_id
  AND id = @id
  AND purge_pending_at IS NULL
  AND revision = @expected_revision
RETURNING *;

-- name: ListPurgePendingDocs :many
SELECT d.workspace_id, d.id
FROM docs d
JOIN workspaces w ON w.id = d.workspace_id AND w.deleted_at IS NULL
WHERE d.purge_pending_at IS NOT NULL
ORDER BY d.purge_pending_at ASC, d.id ASC
LIMIT @batch_limit;

-- name: LockPurgePendingDoc :one
SELECT * FROM docs
WHERE workspace_id = @workspace_id
  AND id = @id
  AND purge_pending_at IS NOT NULL
FOR UPDATE;

-- name: DeleteDocInboxItems :exec
WITH target AS (
    SELECT t.id
    FROM inbox_items t
    WHERE t.workspace_id = @workspace_id
      AND t.kind IN ('doc_comment', 'doc_mentioned', 'doc_agent_wakeup')
      AND t.details->>'doc_id' = @doc_id_text::text
    ORDER BY t.id ASC
    FOR UPDATE
)
DELETE FROM inbox_items i
USING target
WHERE i.workspace_id = @workspace_id
  AND i.id = target.id;

-- name: DeleteNonCreatorDocInboxItems :execrows
WITH target AS (
    SELECT t.id
    FROM inbox_items t
    WHERE t.workspace_id = @workspace_id
      AND t.kind IN ('doc_comment', 'doc_mentioned', 'doc_agent_wakeup')
      AND t.details->>'doc_id' = @doc_id_text::text
      AND t.user_id <> @creator_id
    ORDER BY t.id ASC
    FOR UPDATE
)
DELETE FROM inbox_items i
USING target
WHERE i.workspace_id = @workspace_id
  AND i.id = target.id;
