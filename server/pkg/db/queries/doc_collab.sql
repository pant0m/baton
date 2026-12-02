-- name: InitDocCollab :exec
INSERT INTO doc_collab_states (workspace_id, doc_id)
VALUES (@workspace_id,@doc_id) ON CONFLICT (workspace_id, doc_id) DO UPDATE
SET epoch = gen_random_uuid(), revision = 0
WHERE doc_collab_states.state IS NULL AND doc_collab_states.revision > 0;

-- name: GetDocCollab :one
SELECT * FROM doc_collab_states WHERE workspace_id = @workspace_id AND doc_id = @doc_id;

-- name: SaveDocCollab :execrows
UPDATE doc_collab_states SET state = @state, revision = @revision
WHERE workspace_id = @workspace_id AND doc_id = @doc_id AND epoch = @epoch;

-- name: DeleteDocCollab :exec
DELETE FROM doc_collab_states WHERE workspace_id = @workspace_id AND doc_id = @doc_id;
