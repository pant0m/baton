SET LOCAL lock_timeout = '10s';
ALTER TABLE mcp_oauth_states DROP COLUMN return_to;
ALTER TABLE mcp_personal_connections DROP COLUMN refresh_failed;
