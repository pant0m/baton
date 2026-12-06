SET LOCAL lock_timeout = '10s';
ALTER TABLE mcp_servers ADD COLUMN secret_key_version integer NOT NULL DEFAULT 0;
ALTER TABLE agent_private_mcp_servers ADD COLUMN secret_key_version integer NOT NULL DEFAULT 0;
-- Earlier provider diagnostics could contain values echoed by the OAuth endpoint.
UPDATE mcp_servers SET oauth_last_error = '' WHERE oauth_last_error <> '';
