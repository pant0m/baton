DROP INDEX IF EXISTS mcp_oauth_states_server_idx;
DROP INDEX IF EXISTS mcp_oauth_states_expires_idx;
DROP TABLE IF EXISTS mcp_oauth_states;

ALTER TABLE mcp_servers
    DROP CONSTRAINT IF EXISTS mcp_servers_oauth_status_check,
    DROP COLUMN IF EXISTS oauth_last_error,
    DROP COLUMN IF EXISTS oauth_expires_at,
    DROP COLUMN IF EXISTS oauth_refresh_token_enc,
    DROP COLUMN IF EXISTS oauth_access_token_enc,
    DROP COLUMN IF EXISTS oauth_status,
    DROP COLUMN IF EXISTS oauth_scopes,
    DROP COLUMN IF EXISTS oauth_token_url,
    DROP COLUMN IF EXISTS oauth_auth_url,
    DROP COLUMN IF EXISTS oauth_client_secret_enc,
    DROP COLUMN IF EXISTS oauth_client_id,
    DROP COLUMN IF EXISTS oauth_enabled;

UPDATE autopilot_runs SET source = 'webhook' WHERE source NOT IN ('schedule', 'webhook', 'manual');

ALTER TABLE autopilot_runs
    DROP CONSTRAINT IF EXISTS autopilot_runs_trigger_source_check,
    DROP COLUMN IF EXISTS source_comment_id,
    DROP COLUMN IF EXISTS source_issue_id,
    DROP COLUMN IF EXISTS trigger_source;

ALTER TABLE autopilot_runs DROP CONSTRAINT IF EXISTS autopilot_runs_source_check;
ALTER TABLE autopilot_runs
    ADD CONSTRAINT autopilot_runs_source_check
    CHECK (source IN ('schedule', 'webhook', 'manual'));

DROP INDEX IF EXISTS autopilots_due_next_run_idx;

UPDATE autopilots
SET trigger_kind = CASE WHEN webhook_token <> '' THEN 'webhook' ELSE 'schedule' END
WHERE trigger_kind NOT IN ('schedule', 'webhook');

ALTER TABLE autopilots DROP CONSTRAINT IF EXISTS autopilots_trigger_kind_check;
ALTER TABLE autopilots
    ADD CONSTRAINT autopilots_trigger_kind_check
    CHECK (trigger_kind IN ('schedule', 'webhook'));

ALTER TABLE autopilots
    DROP COLUMN IF EXISTS conditions;

DROP TABLE IF EXISTS im_inbound_dedup;
DROP INDEX IF EXISTS im_thread_sessions_workspace_idx;
DROP TABLE IF EXISTS im_thread_sessions;
DROP INDEX IF EXISTS agent_messaging_channels_webhook_token_idx;

DELETE FROM agent_messaging_channels a
WHERE a.provider <> 'weixin'
  AND (
    EXISTS (
      SELECT 1 FROM agent_messaging_channels w
      WHERE w.workspace_id = a.workspace_id
        AND w.agent_id = a.agent_id
        AND w.owner_user_id = a.owner_user_id
        AND w.provider = 'weixin'
    )
    OR a.ctid <> (
      SELECT min(b.ctid) FROM agent_messaging_channels b
      WHERE b.workspace_id = a.workspace_id
        AND b.agent_id = a.agent_id
        AND b.owner_user_id = a.owner_user_id
        AND b.provider <> 'weixin'
    )
  );

UPDATE agent_messaging_channels SET provider = 'weixin' WHERE provider <> 'weixin';

ALTER TABLE agent_messaging_channels DROP CONSTRAINT IF EXISTS agent_messaging_channels_provider_check;
ALTER TABLE agent_messaging_channels
    ADD CONSTRAINT agent_messaging_channels_provider_check
    CHECK (provider IN ('weixin'));

ALTER TABLE agent_messaging_channels
    DROP COLUMN IF EXISTS webhook_token,
    DROP COLUMN IF EXISTS signing_secret_enc,
    DROP COLUMN IF EXISTS app_id;

DROP INDEX IF EXISTS chats_fts_idx;
DROP INDEX IF EXISTS chat_messages_fts_idx;
DROP INDEX IF EXISTS projects_fts_idx;
DROP INDEX IF EXISTS docs_fts_idx;
DROP INDEX IF EXISTS comments_fts_idx;
DROP INDEX IF EXISTS issues_fts_idx;
