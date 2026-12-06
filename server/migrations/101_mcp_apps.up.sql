SET LOCAL lock_timeout = '10s';
ALTER TABLE mcp_servers
    ADD COLUMN allowed_accounts text NOT NULL DEFAULT 'team' CHECK (allowed_accounts IN ('team','personal','both')),
    ADD COLUMN catalog_id text NOT NULL DEFAULT '';
CREATE UNIQUE INDEX mcp_servers_catalog_idx ON mcp_servers(workspace_id,catalog_id) WHERE catalog_id <> '';
ALTER TABLE agent_mcp_servers ADD COLUMN account_scope text NOT NULL DEFAULT 'team' CHECK (account_scope IN ('team','personal'));
ALTER TABLE mcp_oauth_states ADD COLUMN account_scope text NOT NULL DEFAULT 'team' CHECK (account_scope IN ('team','personal')),
    ADD COLUMN allow_shared_machines boolean NOT NULL DEFAULT false;
CREATE TABLE mcp_personal_connections (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL, mcp_server_id uuid NOT NULL, user_id uuid NOT NULL,
    access_token_enc text NOT NULL, refresh_token_enc text NOT NULL DEFAULT '',
    expires_at timestamptz, secret_key_version integer NOT NULL CHECK (secret_key_version > 0),
    allow_shared_machines boolean NOT NULL DEFAULT false,
    UNIQUE (workspace_id,mcp_server_id,user_id)
);
CREATE INDEX mcp_connections_member_idx ON mcp_personal_connections(workspace_id,user_id);
-- The member whose personal app accounts a run may use. Runs queued before this
-- migration have no personal grants to resolve, so they stay NULL.
ALTER TABLE runs ADD COLUMN app_user_id uuid;
CREATE UNIQUE INDEX inbox_app_connection_run_idx ON inbox_items (workspace_id,user_id,(details->>'app_id'),(details->>'run_id'))
WHERE kind='app_connection_required';
