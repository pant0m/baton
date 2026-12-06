-- name: GetWorkspaceDEKVersion :one
SELECT wrapped_dek FROM data_encryption_keys WHERE workspace_id = $1 AND key_version = $2;

-- name: ListMCPMigrationWorkspaces :many
SELECT workspace_id FROM mcp_servers WHERE secret_key_version > 0 OR oauth_enabled
    OR env NOT IN ('{}', 'null') OR headers NOT IN ('{}', 'null')
    OR oauth_client_secret_enc <> '' OR oauth_access_token_enc <> '' OR oauth_refresh_token_enc <> ''
UNION SELECT workspace_id FROM agent_private_mcp_servers WHERE secret_key_version > 0
    OR env NOT IN ('{}', 'null') OR headers NOT IN ('{}', 'null')
ORDER BY workspace_id;

-- name: LockWorkspaceMCPCredentials :many
SELECT id, env, headers, oauth_client_secret_enc, oauth_access_token_enc, oauth_refresh_token_enc, secret_key_version
FROM mcp_servers WHERE workspace_id = $1 ORDER BY id FOR UPDATE;

-- name: RewriteWorkspaceMCPCredentials :exec
UPDATE mcp_servers SET env = @env, headers = @headers, oauth_client_secret_enc = @oauth_client_secret_enc,
    oauth_access_token_enc = @oauth_access_token_enc, oauth_refresh_token_enc = @oauth_refresh_token_enc,
    secret_key_version = @secret_key_version WHERE workspace_id = @workspace_id AND id = @id;

-- name: LockPrivateMCPCredentials :many
SELECT id, env, headers, secret_key_version FROM agent_private_mcp_servers
WHERE workspace_id = $1 ORDER BY id FOR UPDATE;

-- name: RewritePrivateMCPCredentials :exec
UPDATE agent_private_mcp_servers SET env = @env, headers = @headers, secret_key_version = @secret_key_version
WHERE workspace_id = @workspace_id AND id = @id;
