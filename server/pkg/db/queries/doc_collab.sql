-- name: InitDocCollab :exec
INSERT INTO doc_collab_states (workspace_id, doc_id)
VALUES (@workspace_id,@doc_id) ON CONFLICT (workspace_id, doc_id) DO UPDATE
SET epoch = gen_random_uuid(), revision = 0
WHERE doc_collab_states.state IS NULL AND doc_collab_states.revision > 0;

-- name: GetDocCollab :one
SELECT * FROM doc_collab_states WHERE workspace_id = @workspace_id AND doc_id = @doc_id;

-- name: SaveDocCollab :execrows
UPDATE doc_collab_states SET state = @state, revision = @revision
WHERE workspace_id = @workspace_id AND doc_id = @doc_id AND epoch = @epoch
  AND (state IS NOT NULL OR doc_collab_states.revision = 0);

-- name: DeleteDocCollab :exec
DELETE FROM doc_collab_states WHERE workspace_id = @workspace_id AND doc_id = @doc_id;

-- name: BumpDocCollabEpoch :exec
UPDATE doc_collab_states
SET epoch = gen_random_uuid()
WHERE workspace_id = @workspace_id AND doc_id = @doc_id;

-- name: DocCollabHead :one
SELECT d.project_id, d.visibility, d.created_by_type, d.created_by_id,
       (d.archived_at IS NOT NULL)::boolean AS archived, d.revision, octet_length(d.content)::integer AS content_bytes,
       COALESCE(CASE WHEN s.state IS NULL AND s.revision > 0 THEN NULL ELSE s.epoch END,
                '00000000-0000-0000-0000-000000000000'::uuid)::uuid AS epoch
FROM docs d
LEFT JOIN doc_collab_states s ON s.workspace_id = d.workspace_id AND s.doc_id = d.id
JOIN workspaces w ON w.id = d.workspace_id AND w.deleted_at IS NULL
WHERE d.workspace_id = @workspace_id AND d.id = @id AND d.purge_pending_at IS NULL;

-- name: ListProjectDocCollabHeads :many
SELECT d.id AS doc_id, s.epoch
FROM docs d
JOIN doc_collab_states s ON s.workspace_id = d.workspace_id AND s.doc_id = d.id
WHERE d.workspace_id = @workspace_id
  AND d.project_id = @project_id
  AND d.purge_pending_at IS NULL
  AND NOT (s.state IS NULL AND s.revision > 0)
ORDER BY d.id;
