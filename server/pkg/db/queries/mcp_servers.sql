-- name: ListMCPServers :many
SELECT sqlc.embed(mcp_servers),
    (SELECT count(*) FROM agent_mcp_servers a
     WHERE a.workspace_id = mcp_servers.workspace_id AND a.mcp_server_id = mcp_servers.id) AS assigned_agent_count
FROM mcp_servers WHERE mcp_servers.workspace_id = $1 ORDER BY normalized_name, id;

-- name: CountMCPAssignments :one
SELECT count(*) FROM agent_mcp_servers WHERE workspace_id = $1 AND mcp_server_id = $2;

-- name: CreateMCPServer :one
INSERT INTO mcp_servers (
    workspace_id, name, normalized_name, transport, description, command,
    args, env, cwd, url, headers,
    oauth_enabled, oauth_client_id, oauth_client_secret_enc, oauth_auth_url, oauth_token_url, oauth_scopes, oauth_status,
    created_by, created_at, updated_at, secret_key_version, allowed_accounts, catalog_id
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11,
    $12, $13, $14, $15, $16, $17, $18,
    $19, $20, $20, @secret_key_version, @allowed_accounts, @catalog_id
)
RETURNING *;

-- name: LockMCPServerForWrite :one
SELECT * FROM mcp_servers WHERE workspace_id = $1 AND id = $2 FOR UPDATE;

-- name: UpdateMCPServer :one
UPDATE mcp_servers SET name = $3, normalized_name = $4, transport = $5,
    description = $6, command = $7, args = $8, env = $9, cwd = $10, url = $11,
    headers = $12,
    oauth_enabled = $13, oauth_client_id = $14, oauth_client_secret_enc = $15,
    oauth_auth_url = $16, oauth_token_url = $17, oauth_scopes = $18,
    oauth_status = $19, oauth_access_token_enc = $20, oauth_refresh_token_enc = $21,
    oauth_expires_at = $22, oauth_last_error = $23,
    updated_at = $24, secret_key_version = @secret_key_version, allowed_accounts = @allowed_accounts
WHERE workspace_id = $1 AND id = $2
RETURNING *;

-- name: UpdateMCPOAuthTokens :one
UPDATE mcp_servers
SET oauth_status = @oauth_status,
    oauth_access_token_enc = @oauth_access_token_enc,
    oauth_refresh_token_enc = @oauth_refresh_token_enc,
    oauth_expires_at = @oauth_expires_at,
    oauth_last_error = @oauth_last_error,
    updated_at = @updated_at
WHERE workspace_id = @workspace_id AND id = @id
RETURNING *;

-- name: InsertMCPOAuthState :one
INSERT INTO mcp_oauth_states (
    state, workspace_id, mcp_server_id, user_id, code_verifier, expires_at, created_at, account_scope, allow_shared_machines, return_to
) VALUES (
    @state, @workspace_id, @mcp_server_id, @user_id, @code_verifier, @expires_at, @created_at, @account_scope, @allow_shared_machines, @return_to
)
RETURNING *;

-- name: ConsumeMCPOAuthState :one
DELETE FROM mcp_oauth_states WHERE state = @state AND workspace_id = @workspace_id RETURNING *;

-- name: DeleteExpiredMCPOAuthStates :exec
DELETE FROM mcp_oauth_states WHERE expires_at <= @expires_at AND workspace_id = @workspace_id;

-- name: DeleteMCPOAuthStatesByServer :exec
DELETE FROM mcp_oauth_states WHERE workspace_id = $1 AND mcp_server_id = $2;

-- name: DeleteMCPAssignments :exec
DELETE FROM agent_mcp_servers WHERE workspace_id = $1 AND mcp_server_id = $2;

-- name: DeleteMCPServer :exec
DELETE FROM mcp_servers WHERE workspace_id = $1 AND id = $2;

-- name: LockAgentForMCP :one
SELECT * FROM agents WHERE workspace_id = $1 AND id = $2 FOR SHARE;

-- name: LockMCPServerForAssignment :one
SELECT * FROM mcp_servers WHERE workspace_id = $1 AND id = $2 FOR SHARE;

-- name: ListAgentMCPAssignments :many
SELECT sqlc.embed(mcp_servers), a.enabled, a.updated_at, a.account_scope
FROM agent_mcp_servers a
JOIN mcp_servers ON mcp_servers.workspace_id = a.workspace_id AND mcp_servers.id = a.mcp_server_id
WHERE a.workspace_id = $1 AND a.agent_id = $2
ORDER BY mcp_servers.normalized_name, mcp_servers.id;

-- name: UpsertAgentMCPAssignment :one
INSERT INTO agent_mcp_servers (workspace_id, agent_id, mcp_server_id, enabled, created_at, updated_at, account_scope)
VALUES ($1, $2, $3, $4, $5, $5, @account_scope)
ON CONFLICT (agent_id, mcp_server_id) DO UPDATE
SET enabled = excluded.enabled, updated_at = excluded.updated_at, account_scope=excluded.account_scope
WHERE agent_mcp_servers.workspace_id = excluded.workspace_id
RETURNING *;

-- name: DeleteAgentMCPAssignment :execrows
DELETE FROM agent_mcp_servers WHERE workspace_id = $1 AND agent_id = $2 AND mcp_server_id = $3;

-- name: ListPrivateMCPServers :many
SELECT * FROM agent_private_mcp_servers
WHERE workspace_id = $1 AND agent_id = $2 ORDER BY normalized_name, id;

-- name: CreatePrivateMCPServer :one
INSERT INTO agent_private_mcp_servers (
    workspace_id, agent_id, name, normalized_name, transport, description, command,
    args, env, cwd, url, headers, enabled, created_at, updated_at, secret_key_version
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $14, @secret_key_version)
RETURNING *;

-- name: LockPrivateMCPServerForWrite :one
SELECT * FROM agent_private_mcp_servers
WHERE workspace_id = $1 AND agent_id = $2 AND id = $3 FOR UPDATE;

-- name: UpdatePrivateMCPServer :one
UPDATE agent_private_mcp_servers SET name = $4, normalized_name = $5, transport = $6,
    description = $7, command = $8, args = $9, env = $10, cwd = $11, url = $12,
    headers = $13, enabled = $14, updated_at = $15, secret_key_version = @secret_key_version
WHERE workspace_id = $1 AND agent_id = $2 AND id = $3
RETURNING *;

-- name: DeletePrivateMCPServer :execrows
DELETE FROM agent_private_mcp_servers WHERE workspace_id = $1 AND agent_id = $2 AND id = $3;

-- name: ListEnabledWorkspaceMCPServers :many
SELECT sqlc.embed(mcp_servers), a.account_scope FROM agent_mcp_servers a
JOIN mcp_servers ON mcp_servers.workspace_id = a.workspace_id AND mcp_servers.id = a.mcp_server_id
WHERE a.workspace_id = $1 AND a.agent_id = $2 AND a.enabled
ORDER BY mcp_servers.normalized_name, mcp_servers.id;

-- name: ListEnabledPrivateMCPServers :many
SELECT * FROM agent_private_mcp_servers
WHERE workspace_id = $1 AND agent_id = $2 AND enabled ORDER BY normalized_name, id;
