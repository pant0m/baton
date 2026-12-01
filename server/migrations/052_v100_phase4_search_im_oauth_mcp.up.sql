-- v1.0.0 Phase 4: Workspace FTS indexes, bidirectional IM bot channels,
-- multi-condition autopilots, and remote MCP OAuth 2.0 PKCE.

CREATE INDEX IF NOT EXISTS issues_fts_idx
    ON issues USING GIN (to_tsvector('simple', coalesce(title, '') || ' ' || coalesce(description, '')));

CREATE INDEX IF NOT EXISTS comments_fts_idx
    ON comments USING GIN (to_tsvector('simple', coalesce(body, ''))) WHERE deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS docs_fts_idx
    ON docs USING GIN (to_tsvector('simple', coalesce(title, '') || ' ' || coalesce(content, ''))) WHERE archived_at IS NULL;

CREATE INDEX IF NOT EXISTS projects_fts_idx
    ON projects USING GIN (to_tsvector('simple', coalesce(name, '') || ' ' || coalesce(description, '')));

CREATE INDEX IF NOT EXISTS chat_messages_fts_idx
    ON chat_messages USING GIN (to_tsvector('simple', coalesce(body, '')));

CREATE INDEX IF NOT EXISTS chats_fts_idx
    ON chats USING GIN (to_tsvector('simple', coalesce(title, ''))) WHERE archived_at IS NULL;

ALTER TABLE agent_messaging_channels DROP CONSTRAINT IF EXISTS agent_messaging_channels_provider_check;
ALTER TABLE agent_messaging_channels
    ADD CONSTRAINT agent_messaging_channels_provider_check
    CHECK (provider IN ('weixin', 'feishu', 'wecom', 'dingtalk', 'telegram', 'slack'));

ALTER TABLE agent_messaging_channels
    ADD COLUMN IF NOT EXISTS app_id text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS signing_secret_enc text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS webhook_token text NOT NULL DEFAULT '';

CREATE UNIQUE INDEX IF NOT EXISTS agent_messaging_channels_webhook_token_idx
    ON agent_messaging_channels (webhook_token) WHERE webhook_token <> '';

CREATE TABLE IF NOT EXISTS im_thread_sessions (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    channel_id uuid NOT NULL,
    external_thread_key text NOT NULL,
    chat_id uuid NOT NULL,
    updated_at timestamptz NOT NULL,
    UNIQUE (channel_id, external_thread_key)
);

CREATE INDEX IF NOT EXISTS im_thread_sessions_workspace_idx
    ON im_thread_sessions (workspace_id, channel_id);

CREATE TABLE IF NOT EXISTS im_inbound_dedup (
    channel_id uuid NOT NULL,
    event_key text NOT NULL,
    created_at timestamptz NOT NULL,
    PRIMARY KEY (channel_id, event_key)
);

ALTER TABLE autopilots DROP CONSTRAINT IF EXISTS autopilots_trigger_kind_check;
ALTER TABLE autopilots
    ADD CONSTRAINT autopilots_trigger_kind_check
    CHECK (trigger_kind IN ('schedule', 'webhook', 'issue_status', 'comment_phrase', 'multi'));

ALTER TABLE autopilots
    ADD COLUMN IF NOT EXISTS conditions jsonb NOT NULL DEFAULT '{}'::jsonb;

CREATE INDEX IF NOT EXISTS autopilots_due_next_run_idx
    ON autopilots (next_run_at) WHERE enabled AND next_run_at IS NOT NULL;

ALTER TABLE autopilot_runs DROP CONSTRAINT IF EXISTS autopilot_runs_source_check;
ALTER TABLE autopilot_runs
    ADD CONSTRAINT autopilot_runs_source_check
    CHECK (source IN ('schedule', 'webhook', 'manual', 'status_change', 'comment_phrase'));

ALTER TABLE autopilot_runs
    ADD COLUMN IF NOT EXISTS trigger_source text NOT NULL DEFAULT 'schedule',
    ADD COLUMN IF NOT EXISTS source_issue_id uuid,
    ADD COLUMN IF NOT EXISTS source_comment_id uuid;

UPDATE autopilot_runs SET trigger_source = source WHERE trigger_source <> source;

ALTER TABLE autopilot_runs DROP CONSTRAINT IF EXISTS autopilot_runs_trigger_source_check;
ALTER TABLE autopilot_runs
    ADD CONSTRAINT autopilot_runs_trigger_source_check
    CHECK (trigger_source IN ('schedule', 'webhook', 'manual', 'status_change', 'comment_phrase'));

ALTER TABLE mcp_servers
    ADD COLUMN IF NOT EXISTS oauth_enabled boolean NOT NULL DEFAULT false,
    ADD COLUMN IF NOT EXISTS oauth_client_id text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS oauth_client_secret_enc text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS oauth_auth_url text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS oauth_token_url text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS oauth_scopes text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS oauth_status text NOT NULL DEFAULT 'none'
        CHECK (oauth_status IN ('none', 'pending', 'connected', 'expired', 'error')),
    ADD COLUMN IF NOT EXISTS oauth_access_token_enc text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS oauth_refresh_token_enc text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS oauth_expires_at timestamptz,
    ADD COLUMN IF NOT EXISTS oauth_last_error text NOT NULL DEFAULT '';

CREATE TABLE IF NOT EXISTS mcp_oauth_states (
    state text PRIMARY KEY,
    workspace_id uuid NOT NULL,
    mcp_server_id uuid NOT NULL,
    user_id uuid NOT NULL,
    code_verifier text NOT NULL,
    expires_at timestamptz NOT NULL,
    created_at timestamptz NOT NULL
);

CREATE INDEX IF NOT EXISTS mcp_oauth_states_expires_idx
    ON mcp_oauth_states (expires_at);

CREATE INDEX IF NOT EXISTS mcp_oauth_states_server_idx
    ON mcp_oauth_states (workspace_id, mcp_server_id);
