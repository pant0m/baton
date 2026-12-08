-- name: GetActiveWorkspaceDEK :one
SELECT * FROM data_encryption_keys
WHERE workspace_id = @workspace_id AND status = 'active'
LIMIT 1;

-- name: ListWorkspaceDEKs :many
SELECT * FROM data_encryption_keys
WHERE workspace_id = @workspace_id
ORDER BY key_version DESC;

-- name: ListWorkspaceDEKsForUpdate :many
SELECT * FROM data_encryption_keys
WHERE workspace_id = @workspace_id
ORDER BY key_version ASC
FOR UPDATE;

-- name: CreateWorkspaceDEK :one
INSERT INTO data_encryption_keys (
    workspace_id, key_version, wrapped_dek, status, created_at
) VALUES (
    @workspace_id, @key_version, @wrapped_dek, @status, @created_at
)
RETURNING *;

-- name: RetireWorkspaceActiveDEK :exec
UPDATE data_encryption_keys
SET status = 'retired', rotated_at = @rotated_at
WHERE workspace_id = @workspace_id AND status = 'active';

-- name: CountWorkspaceEncryptedSecrets :one
SELECT (
    (SELECT count(*) FROM agent_secrets WHERE agent_secrets.workspace_id = @workspace_id)
    + (SELECT count(*) + count(nullif(refresh_token_enc, '')) FROM mcp_personal_connections WHERE mcp_personal_connections.workspace_id = @workspace_id)
    + (SELECT coalesce(sum(num_nonnulls(nullif(oauth_client_secret_enc, ''), nullif(oauth_access_token_enc, ''), nullif(oauth_refresh_token_enc, ''))), 0)
       FROM mcp_servers WHERE mcp_servers.workspace_id = @workspace_id)
    + (SELECT count(*) FROM (
        SELECT env, headers FROM mcp_servers WHERE mcp_servers.workspace_id = @workspace_id
        UNION ALL SELECT env, headers FROM agent_private_mcp_servers WHERE agent_private_mcp_servers.workspace_id = @workspace_id
      ) s CROSS JOIN LATERAL jsonb_object_keys(coalesce(nullif(s.env, 'null'), '{}') || coalesce(nullif(s.headers, 'null'), '{}')) keys)
    + (SELECT coalesce(sum(num_nonnulls(nullif(bot_token_enc, ''), nullif(signing_secret_enc, ''))), 0)
       FROM agent_messaging_channels WHERE agent_messaging_channels.workspace_id = @workspace_id)
    + (SELECT count(*) FROM message_issue_drafts WHERE message_issue_drafts.workspace_id = @workspace_id AND reply_context_enc <> '')
)::bigint;

-- name: UpsertAgentSecret :one
INSERT INTO agent_secrets (
    workspace_id, agent_id, env_key, key_version, ciphertext, nonce, created_at, updated_at
) VALUES (
    @workspace_id, @agent_id, @env_key, @key_version, @ciphertext, @nonce, @now, @now
)
ON CONFLICT (agent_id, env_key) DO UPDATE SET
    key_version = excluded.key_version,
    ciphertext = excluded.ciphertext,
    nonce = excluded.nonce,
    updated_at = excluded.updated_at
RETURNING *;

-- name: DeleteAgentSecret :exec
DELETE FROM agent_secrets
WHERE workspace_id = @workspace_id AND agent_id = @agent_id AND env_key = @env_key;

-- name: ListAgentSecrets :many
SELECT * FROM agent_secrets
WHERE workspace_id = @workspace_id AND agent_id = @agent_id
ORDER BY env_key ASC;

-- name: ListWorkspaceAgentSecretsForUpdate :many
SELECT * FROM agent_secrets
WHERE workspace_id = @workspace_id
ORDER BY agent_id ASC, env_key ASC
FOR UPDATE;

-- name: UpdateAgentSecretCiphertext :exec
UPDATE agent_secrets
SET key_version = @key_version,
    ciphertext = @ciphertext,
    nonce = @nonce,
    updated_at = @updated_at
WHERE workspace_id = @workspace_id AND id = @id;

-- name: LockWorkspaceAgentsForSecretSweep :many
SELECT id, env_vars
FROM agents
WHERE workspace_id = @workspace_id
ORDER BY id ASC
FOR UPDATE;

-- name: UpdateAgentEnvVarsPlaceholder :exec
UPDATE agents
SET env_vars = @env_vars, updated_at = @updated_at
WHERE workspace_id = @workspace_id AND id = @id;
