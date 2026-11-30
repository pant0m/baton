-- name: UpsertAgentMessagingChannel :one
INSERT INTO agent_messaging_channels (
    workspace_id, agent_id, owner_user_id, provider,
    external_bot_id, external_user_id, base_url, bot_token_enc,
    updates_buf, status, last_error, created_at, updated_at
) VALUES (
    @workspace_id, @agent_id, @owner_user_id, @provider,
    @external_bot_id, @external_user_id, @base_url, @bot_token_enc,
    '', 'connected', '', @created_at, @created_at
)
ON CONFLICT (workspace_id, agent_id, owner_user_id, provider) DO UPDATE SET
    external_bot_id = excluded.external_bot_id,
    external_user_id = excluded.external_user_id,
    base_url = excluded.base_url,
    bot_token_enc = excluded.bot_token_enc,
    updates_buf = '',
    status = 'connected',
    last_error = '',
    updated_at = excluded.updated_at
RETURNING *;

-- name: ListAgentMessagingChannels :many
SELECT * FROM agent_messaging_channels
WHERE workspace_id = @workspace_id
    AND (sqlc.narg(agent_id)::uuid IS NULL OR agent_id = sqlc.narg(agent_id))
ORDER BY created_at DESC, id DESC;

-- name: GetAgentMessagingChannel :one
SELECT * FROM agent_messaging_channels
WHERE workspace_id = @workspace_id AND id = @id;

-- name: DeleteAgentMessagingChannel :execrows
DELETE FROM agent_messaging_channels
WHERE workspace_id = @workspace_id AND id = @id;

-- name: ListConnectedWeixinChannels :many
SELECT * FROM agent_messaging_channels
WHERE provider = 'weixin' AND status = 'connected'
ORDER BY created_at ASC, id ASC;

-- name: UpdateMessagingChannelUpdatesBuf :exec
UPDATE agent_messaging_channels
SET updates_buf = @updates_buf, updated_at = @updated_at
WHERE id = @id;

-- name: UpdateMessagingChannelActiveChat :exec
UPDATE agent_messaging_channels
SET active_chat_id = sqlc.narg(active_chat_id), updated_at = @updated_at
WHERE id = @id;

-- name: UpdateMessagingChannelLastMessage :exec
UPDATE agent_messaging_channels
SET last_message_at = @last_message_at, updated_at = @last_message_at
WHERE id = @id;

-- name: UpdateMessagingChannelStatus :exec
UPDATE agent_messaging_channels
SET status = @status, last_error = @last_error, updated_at = @updated_at
WHERE id = @id;
