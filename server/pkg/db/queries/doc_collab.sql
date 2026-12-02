-- name: InitDocCollab :exec
INSERT INTO doc_collab_states (workspace_id, doc_id)
VALUES (@workspace_id,@doc_id) ON CONFLICT DO NOTHING;

-- name: GetDocCollab :one
SELECT * FROM doc_collab_states WHERE workspace_id = @workspace_id AND doc_id = @doc_id;

-- name: SaveDocCollab :execrows
UPDATE doc_collab_states SET state = @state, revision = @revision
WHERE workspace_id = @workspace_id AND doc_id = @doc_id AND epoch = @epoch;

-- name: SetLiveAuthors :exec
UPDATE doc_revisions SET contributors = @contributors, block_authors = @block_authors,
group_revision=revision, group_started_at=created_at
WHERE workspace_id = @workspace_id AND doc_id = @doc_id AND revision = @revision;

-- name: DeleteDocCollab :exec
DELETE FROM doc_collab_states WHERE workspace_id = @workspace_id AND doc_id = @doc_id;
