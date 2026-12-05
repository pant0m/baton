-- name: GetLatestAgentPromptRevision :one
SELECT revision, content_sha256 FROM agent_prompt_revisions
WHERE workspace_id = $1 AND agent_id = $2
ORDER BY revision DESC
LIMIT 1;

-- name: InsertAgentPromptRevision :exec
INSERT INTO agent_prompt_revisions (
    workspace_id, agent_id, revision, source_kind, description, instructions, conversation_starters,
    content_sha256, created_by_type, created_by_id, created_at
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11);

-- name: ListAgentPromptRevisions :many
SELECT id, revision, source_kind, description,
       jsonb_array_length(conversation_starters)::integer AS conversation_starter_count,
       content_sha256, created_by_type, created_by_id, created_at
FROM agent_prompt_revisions
WHERE workspace_id = $1 AND agent_id = $2
ORDER BY revision DESC;

-- name: GetAgentPromptRevision :one
SELECT * FROM agent_prompt_revisions
WHERE workspace_id = $1 AND agent_id = $2 AND revision = $3;
