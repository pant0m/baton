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
WHERE provider = 'weixin' AND status = 'connected' AND EXISTS (SELECT 1 FROM workspaces WHERE workspaces.id = agent_messaging_channels.workspace_id AND deleted_at IS NULL)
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
WHERE workspace_id = @workspace_id AND id = @id;

-- name: UpdateMessagingChannelStatus :exec
UPDATE agent_messaging_channels
SET status = @status, last_error = @last_error, updated_at = @updated_at
WHERE id = @id;

-- name: ListAgentProviderMessagingChannels :many
SELECT * FROM agent_messaging_channels
WHERE workspace_id = @workspace_id AND agent_id = @agent_id AND provider = @provider
ORDER BY created_at ASC, id ASC
FOR UPDATE;

-- name: UpsertIMBotMessagingChannel :one
INSERT INTO agent_messaging_channels (
    workspace_id, agent_id, owner_user_id, provider,
    app_id, external_bot_id, base_url, bot_token_enc, signing_secret_enc, webhook_token,
    status, last_error, created_at, updated_at
) VALUES (
    @workspace_id, @agent_id, @owner_user_id, @provider,
    @app_id, @external_bot_id, @base_url, @bot_token_enc, @signing_secret_enc, @webhook_token,
    'connected', '', @created_at, @created_at
)
ON CONFLICT (workspace_id, agent_id, owner_user_id, provider) DO UPDATE SET
    app_id = excluded.app_id,
    external_bot_id = excluded.external_bot_id,
    base_url = excluded.base_url,
    bot_token_enc = excluded.bot_token_enc,
    signing_secret_enc = excluded.signing_secret_enc,
    webhook_token = excluded.webhook_token,
    status = 'connected',
    last_error = '',
    updated_at = excluded.updated_at
RETURNING *;

-- name: UpdateIMBotMessagingChannelByID :one
UPDATE agent_messaging_channels
SET app_id = @app_id,
    external_bot_id = @external_bot_id,
    base_url = @base_url,
    bot_token_enc = @bot_token_enc,
    signing_secret_enc = @signing_secret_enc,
    webhook_token = @webhook_token,
    status = 'connected',
    last_error = '',
    updated_at = @updated_at
WHERE workspace_id = @workspace_id AND id = @id
RETURNING *;

-- name: GetMessagingChannelByWebhookToken :one
SELECT * FROM agent_messaging_channels
WHERE webhook_token = @webhook_token AND webhook_token <> '' AND EXISTS (SELECT 1 FROM workspaces WHERE workspaces.id = agent_messaging_channels.workspace_id AND deleted_at IS NULL);

-- name: InsertIMInboundDedup :execrows
INSERT INTO im_inbound_dedup (workspace_id, channel_id, event_key, created_at)
VALUES (@workspace_id, @channel_id, @event_key, @created_at)
ON CONFLICT (workspace_id, channel_id, event_key) DO NOTHING;

-- name: GetIMThreadSession :one
SELECT c.* FROM im_thread_sessions s
JOIN chats c ON c.workspace_id = s.workspace_id AND c.id = s.chat_id AND c.owner_user_id = s.user_id
WHERE s.workspace_id = @workspace_id AND s.channel_id = @channel_id AND s.external_thread_key = @external_thread_key
    AND s.user_id = @user_id AND c.archived_at IS NULL AND c.visibility = 'private' AND c.agent_id = @agent_id;

-- name: UpsertIMThreadSession :exec
INSERT INTO im_thread_sessions (workspace_id, channel_id, external_thread_key, user_id, chat_id, updated_at)
VALUES (@workspace_id, @channel_id, @external_thread_key, @user_id, @chat_id, @updated_at)
ON CONFLICT (workspace_id, channel_id, external_thread_key, user_id) DO UPDATE
SET chat_id = excluded.chat_id, updated_at = excluded.updated_at;

-- name: DeleteIMThreadSessionsByChannel :exec
DELETE FROM im_thread_sessions WHERE workspace_id = @workspace_id AND channel_id = @channel_id;

-- name: DeleteIMThreadSessionsByChat :exec
DELETE FROM im_thread_sessions WHERE workspace_id = @workspace_id AND chat_id = @chat_id;

-- name: ClearMessagingChannelActiveChat :exec
UPDATE agent_messaging_channels
SET active_chat_id = NULL, updated_at = @updated_at
WHERE workspace_id = @workspace_id AND active_chat_id = @chat_id::uuid;

-- name: DisconnectAgentMessagingChannels :exec
UPDATE agent_messaging_channels
SET status = 'disconnected', last_error = @last_error, updated_at = @updated_at
WHERE workspace_id = @workspace_id AND agent_id = @agent_id AND status = 'connected';

-- name: DeleteIMInboundDedupByChannel :exec
DELETE FROM im_inbound_dedup WHERE workspace_id = @workspace_id AND channel_id = @channel_id;

-- name: LockWorkspaceMessagingChannelSecretsForRotation :many
SELECT id, bot_token_enc, signing_secret_enc
FROM agent_messaging_channels
WHERE workspace_id = @workspace_id AND (bot_token_enc <> '' OR signing_secret_enc <> '')
ORDER BY id ASC
FOR UPDATE;

-- name: UpdateMessagingChannelSecrets :exec
UPDATE agent_messaging_channels
SET bot_token_enc = @bot_token_enc,
    signing_secret_enc = @signing_secret_enc,
    updated_at = @updated_at
WHERE workspace_id = @workspace_id AND id = @id;
