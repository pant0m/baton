ALTER TABLE workspaces ADD COLUMN IF NOT EXISTS code_settings jsonb NOT NULL DEFAULT '{}'::jsonb;
ALTER TABLE users ADD COLUMN IF NOT EXISTS notification_preferences jsonb NOT NULL DEFAULT '{}'::jsonb;

CREATE TABLE IF NOT EXISTS agent_messaging_channels (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    agent_id uuid NOT NULL,
    owner_user_id uuid NOT NULL,
    provider text NOT NULL CHECK (provider IN ('weixin')),
    external_bot_id text NOT NULL DEFAULT '',
    external_user_id text NOT NULL DEFAULT '',
    base_url text NOT NULL DEFAULT '',
    bot_token_enc text NOT NULL DEFAULT '',
    updates_buf text NOT NULL DEFAULT '',
    active_chat_id uuid,
    status text NOT NULL DEFAULT 'connected' CHECK (status IN ('connected', 'disconnected', 'error')),
    last_message_at timestamptz,
    last_error text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX IF NOT EXISTS agent_messaging_channels_agent_owner_provider_idx
    ON agent_messaging_channels (workspace_id, agent_id, owner_user_id, provider);

CREATE INDEX IF NOT EXISTS agent_messaging_channels_workspace_idx
    ON agent_messaging_channels (workspace_id, agent_id);
