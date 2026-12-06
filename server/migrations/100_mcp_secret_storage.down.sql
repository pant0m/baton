SET LOCAL lock_timeout = '10s';
ALTER TABLE mcp_servers DROP COLUMN secret_key_version;
ALTER TABLE agent_private_mcp_servers DROP COLUMN secret_key_version;
