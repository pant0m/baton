SET LOCAL lock_timeout = '10s';
ALTER TABLE mcp_servers ADD COLUMN secret_key_version integer NOT NULL DEFAULT 0;
ALTER TABLE agent_private_mcp_servers ADD COLUMN secret_key_version integer NOT NULL DEFAULT 0;
