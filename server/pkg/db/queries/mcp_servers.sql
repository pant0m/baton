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
    args, env, cwd, url, headers, created_by, created_at, updated_at
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $13)
RETURNING *;

-- name: LockMCPServerForWrite :one
SELECT * FROM mcp_servers WHERE workspace_id = $1 AND id = $2 FOR UPDATE;

-- name: UpdateMCPServer :one
UPDATE mcp_servers SET name = $3, normalized_name = $4, transport = $5,
    description = $6, command = $7, args = $8, env = $9, cwd = $10, url = $11,
    headers = $12, updated_at = $13
WHERE workspace_id = $1 AND id = $2
RETURNING *;

-- name: DeleteMCPAssignments :exec
DELETE FROM agent_mcp_servers WHERE workspace_id = $1 AND mcp_server_id = $2;

-- name: DeleteMCPServer :exec
DELETE FROM mcp_servers WHERE workspace_id = $1 AND id = $2;

-- name: LockAgentForMCP :one
SELECT id FROM agents WHERE workspace_id = $1 AND id = $2 FOR SHARE;

-- name: LockMCPServerForAssignment :one
SELECT * FROM mcp_servers WHERE workspace_id = $1 AND id = $2 FOR SHARE;

-- name: ListAgentMCPAssignments :many
SELECT sqlc.embed(mcp_servers), a.enabled, a.updated_at
FROM agent_mcp_servers a
JOIN mcp_servers ON mcp_servers.workspace_id = a.workspace_id AND mcp_servers.id = a.mcp_server_id
WHERE a.workspace_id = $1 AND a.agent_id = $2
ORDER BY mcp_servers.normalized_name, mcp_servers.id;

-- name: UpsertAgentMCPAssignment :one
INSERT INTO agent_mcp_servers (workspace_id, agent_id, mcp_server_id, enabled, created_at, updated_at)
VALUES ($1, $2, $3, $4, $5, $5)
ON CONFLICT (agent_id, mcp_server_id) DO UPDATE
SET enabled = excluded.enabled, updated_at = excluded.updated_at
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
    args, env, cwd, url, headers, enabled, created_at, updated_at
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $14)
RETURNING *;

-- name: LockPrivateMCPServerForWrite :one
SELECT * FROM agent_private_mcp_servers
WHERE workspace_id = $1 AND agent_id = $2 AND id = $3 FOR UPDATE;

-- name: UpdatePrivateMCPServer :one
UPDATE agent_private_mcp_servers SET name = $4, normalized_name = $5, transport = $6,
    description = $7, command = $8, args = $9, env = $10, cwd = $11, url = $12,
    headers = $13, enabled = $14, updated_at = $15
WHERE workspace_id = $1 AND agent_id = $2 AND id = $3
RETURNING *;

-- name: DeletePrivateMCPServer :execrows
DELETE FROM agent_private_mcp_servers WHERE workspace_id = $1 AND agent_id = $2 AND id = $3;

-- name: ListEnabledWorkspaceMCPServers :many
SELECT mcp_servers.* FROM agent_mcp_servers a
JOIN mcp_servers ON mcp_servers.workspace_id = a.workspace_id AND mcp_servers.id = a.mcp_server_id
WHERE a.workspace_id = $1 AND a.agent_id = $2 AND a.enabled
ORDER BY mcp_servers.normalized_name, mcp_servers.id;

-- name: ListEnabledPrivateMCPServers :many
SELECT * FROM agent_private_mcp_servers
WHERE workspace_id = $1 AND agent_id = $2 AND enabled ORDER BY normalized_name, id;
