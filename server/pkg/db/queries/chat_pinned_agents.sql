-- name: ListChatPinnedAgents :many
SELECT p.workspace_id, p.user_id, p.agent_id, p.position, p.created_at
FROM chat_pinned_agents p
JOIN agents a ON a.workspace_id = p.workspace_id AND a.id = p.agent_id
WHERE p.workspace_id = @workspace_id
  AND p.user_id = @user_id
  AND a.archived_at IS NULL
  AND agent_visible_to(a.workspace_id, a.id, a.visibility, a.created_by, @user_id)
ORDER BY p.position, p.created_at, p.agent_id;

-- name: LockChatPinAgentTarget :one
SELECT id, visibility, created_by, archived_at
FROM agents
WHERE workspace_id = @workspace_id AND id = @agent_id
FOR SHARE;

-- name: GetChatPinnedAgent :one
SELECT workspace_id, user_id, agent_id, position, created_at
FROM chat_pinned_agents
WHERE workspace_id = @workspace_id AND user_id = @user_id AND agent_id = @agent_id;

-- name: GetChatPinnedAgentWriteState :one
SELECT count(*) FILTER (
           WHERE a.id IS NOT NULL AND a.archived_at IS NULL AND agent_visible_to(a.workspace_id, a.id, a.visibility, a.created_by, @user_id)
       ) AS pin_count,
       (COALESCE(max(p.position), -1) + 1)::integer AS next_position
FROM chat_pinned_agents p
LEFT JOIN agents a ON a.workspace_id = p.workspace_id AND a.id = p.agent_id
WHERE p.workspace_id = @workspace_id AND p.user_id = @user_id;

-- name: CreateChatPinnedAgent :one
INSERT INTO chat_pinned_agents (workspace_id, user_id, agent_id, position, created_at)
VALUES (@workspace_id, @user_id, @agent_id, @position, @created_at)
ON CONFLICT (workspace_id, user_id, agent_id) DO NOTHING
RETURNING workspace_id, user_id, agent_id, position, created_at;

-- name: DeleteChatPinnedAgent :execrows
DELETE FROM chat_pinned_agents
WHERE workspace_id = @workspace_id AND user_id = @user_id AND agent_id = @agent_id;

-- name: ListChatPinnedAgentIDs :many
SELECT p.agent_id, p.position
FROM chat_pinned_agents p
JOIN agents a ON a.workspace_id = p.workspace_id AND a.id = p.agent_id
WHERE p.workspace_id = @workspace_id
  AND p.user_id = @user_id
  AND a.archived_at IS NULL
  AND agent_visible_to(a.workspace_id, a.id, a.visibility, a.created_by, @user_id)
ORDER BY p.position, p.created_at, p.agent_id;

-- name: ReorderChatPinnedAgents :execrows
UPDATE chat_pinned_agents
SET position = (ordered.ordinality - 1)::integer
FROM unnest(sqlc.arg(agent_ids)::uuid[]) WITH ORDINALITY AS ordered(agent_id, ordinality)
WHERE chat_pinned_agents.workspace_id = sqlc.arg(workspace_id)
  AND chat_pinned_agents.user_id = sqlc.arg(user_id)
  AND chat_pinned_agents.agent_id = ordered.agent_id;

-- name: DeleteChatPinnedAgentsByAgent :many
DELETE FROM chat_pinned_agents
WHERE workspace_id = @workspace_id AND agent_id = @agent_id
RETURNING user_id;

-- name: DeleteInaccessibleAgentPins :many
DELETE FROM chat_pinned_agents p USING agents a
WHERE p.workspace_id = @workspace_id AND p.agent_id = @agent_id
    AND a.workspace_id = p.workspace_id AND a.id = p.agent_id
    AND NOT agent_visible_to(a.workspace_id, a.id, a.visibility, a.created_by, p.user_id)
RETURNING p.user_id;

-- name: DeleteChatPinnedAgentsByUser :exec
DELETE FROM chat_pinned_agents
WHERE workspace_id = @workspace_id AND user_id = @user_id;
