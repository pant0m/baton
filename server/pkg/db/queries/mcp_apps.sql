-- name: LockAppMemberRole :one
SELECT role FROM members WHERE workspace_id=$1 AND user_id=$2 FOR SHARE;

-- name: GetMCPOAuthState :one
SELECT s.workspace_id, s.mcp_server_id, s.user_id, s.account_scope, s.return_to, w.slug
FROM mcp_oauth_states s JOIN workspaces w ON w.id = s.workspace_id AND w.deleted_at IS NULL
WHERE s.state = @state;

-- name: DeleteAppOAuthStates :exec
DELETE FROM mcp_oauth_states WHERE workspace_id = @workspace_id AND mcp_server_id = @mcp_server_id
AND account_scope = @account_scope AND (account_scope='team' OR user_id = @user_id);

-- name: ListMemberAppConnections :many
SELECT mcp_server_id, allow_shared_machines,
       (expires_at IS NOT NULL AND expires_at <= @as_of::timestamptz AND (refresh_token_enc = '' OR refresh_failed))::boolean AS needs_reconnect
FROM mcp_personal_connections WHERE workspace_id = @workspace_id AND user_id = @user_id;

-- name: ListVisibleAppAgents :many
SELECT a.mcp_server_id,g.id,g.name,a.account_scope FROM agent_mcp_servers a
JOIN agents g ON g.workspace_id=a.workspace_id AND g.id=a.agent_id
WHERE a.workspace_id = @workspace_id AND a.enabled AND g.archived_at IS NULL
AND agent_visible_to(g.workspace_id,g.id,g.visibility,g.created_by,@user_id::uuid)
ORDER BY g.name,g.id;

-- name: GetPersonalAppConnection :one
SELECT * FROM mcp_personal_connections WHERE mcp_personal_connections.workspace_id=$1 AND mcp_server_id=$2 AND user_id=$3;

-- name: SavePersonalAppConnection :exec
INSERT INTO mcp_personal_connections (workspace_id,mcp_server_id,user_id,allow_shared_machines,secret_key_version,access_token_enc,refresh_token_enc,expires_at)
VALUES (@workspace_id,@mcp_server_id,@user_id,@allow_shared_machines,@secret_key_version,@access_token_enc,@refresh_token_enc,@expires_at)
ON CONFLICT (workspace_id,mcp_server_id,user_id) DO UPDATE SET allow_shared_machines=excluded.allow_shared_machines,
    secret_key_version=excluded.secret_key_version,access_token_enc=excluded.access_token_enc,
    refresh_token_enc=excluded.refresh_token_enc,expires_at=excluded.expires_at,refresh_failed=false;

-- name: MarkPersonalAppRefreshFailed :exec
UPDATE mcp_personal_connections SET refresh_failed=true WHERE workspace_id=$1 AND mcp_server_id=$2 AND user_id=$3;

-- name: SetPersonalAppMachine :execrows
UPDATE mcp_personal_connections SET allow_shared_machines=$4 WHERE workspace_id=$1 AND mcp_server_id=$2 AND user_id=$3;

-- name: DeletePersonalAppConnection :exec
DELETE FROM mcp_personal_connections WHERE mcp_personal_connections.workspace_id=$1 AND mcp_server_id=$2 AND user_id=$3;

-- name: DeleteAppConnections :exec
WITH target AS (SELECT mcp_personal_connections.id FROM mcp_personal_connections WHERE mcp_personal_connections.workspace_id = @workspace_id AND mcp_personal_connections.mcp_server_id = @mcp_server_id ORDER BY mcp_personal_connections.id FOR UPDATE)
DELETE FROM mcp_personal_connections WHERE mcp_personal_connections.workspace_id = @workspace_id AND id IN (SELECT id FROM target);

-- name: DeleteDepartingAppConnections :exec
WITH target AS (SELECT mcp_personal_connections.id FROM mcp_personal_connections WHERE mcp_personal_connections.workspace_id=ANY(@workspace_ids::uuid[]) AND mcp_personal_connections.user_id = @user_id ORDER BY mcp_personal_connections.id FOR UPDATE)
DELETE FROM mcp_personal_connections WHERE mcp_personal_connections.workspace_id=ANY(@workspace_ids::uuid[]) AND id IN (SELECT id FROM target);

-- name: DeleteDepartingOAuthStates :exec
DELETE FROM mcp_oauth_states WHERE workspace_id=ANY(@workspace_ids::uuid[]) AND user_id = @user_id;

-- name: PurgeWorkspaceAppConnections :execrows
WITH batch AS (SELECT mcp_personal_connections.id FROM mcp_personal_connections WHERE mcp_personal_connections.workspace_id=$1 ORDER BY mcp_personal_connections.id LIMIT 500)
DELETE FROM mcp_personal_connections WHERE mcp_personal_connections.workspace_id=$1 AND id IN (SELECT id FROM batch);

-- name: LockAppConnectionsForRotation :many
SELECT * FROM mcp_personal_connections WHERE mcp_personal_connections.workspace_id=$1 ORDER BY id FOR UPDATE;

-- name: CreateAppConnectionNotice :execrows
INSERT INTO inbox_items(workspace_id,user_id,kind,title,body,actor_type,details,created_at)
VALUES(@workspace_id,@user_id,'app_connection_required',@title,@body,'system',@details,@created_at)
ON CONFLICT DO NOTHING;

-- name: ArchiveAppConnectionNotices :many
UPDATE inbox_items SET archived_at = COALESCE(archived_at, @now), read_at = COALESCE(read_at, @now)
WHERE workspace_id = @workspace_id AND kind = 'app_connection_required' AND archived_at IS NULL
AND details->>'app_id' = @app_id::text AND details->>'reason' = ANY(@reasons::text[])
AND (sqlc.narg(user_id)::uuid IS NULL OR user_id = sqlc.narg(user_id)::uuid)
RETURNING user_id;

-- name: ListAppGrantAgents :many
SELECT agent_id FROM agent_mcp_servers WHERE workspace_id = @workspace_id AND mcp_server_id = @mcp_server_id
AND (sqlc.narg(account_scope)::text IS NULL OR account_scope = sqlc.narg(account_scope)::text) ORDER BY agent_id;

-- name: GetAgentAppScope :one
SELECT account_scope FROM agent_mcp_servers WHERE workspace_id=$1 AND agent_id=$2 AND mcp_server_id=$3;

-- name: ListWorkspaceAdminLanguages :many
SELECT m.user_id, u.interface_language FROM members m JOIN users u ON u.id = m.user_id
WHERE m.workspace_id = @workspace_id AND m.role IN ('owner','admin') ORDER BY m.user_id;

-- name: TouchAppGrants :many
UPDATE agent_mcp_servers SET updated_at = @updated_at
WHERE workspace_id = @workspace_id AND mcp_server_id = @mcp_server_id AND account_scope = @account_scope
RETURNING agent_id;
