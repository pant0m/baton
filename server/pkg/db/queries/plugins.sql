-- name: ListPlugins :many
SELECT
    p.id, p.workspace_id, p.name, p.version, p.description, p.source_kind, p.template_key,
    p.source_url, p.source_ref, p.source_subpath, p.source_commit_sha,
    p.enabled, p.auto_bind, p.manifest_json, p.hooks_json, p.mcp_json, p.ui_json, p.created_by, p.created_at, p.updated_at,
    (SELECT count(*) FROM plugin_files pf WHERE pf.workspace_id = p.workspace_id AND pf.plugin_id = p.id)::int AS file_count,
    (SELECT count(*) FROM plugin_files pf WHERE pf.workspace_id = p.workspace_id AND pf.plugin_id = p.id
        AND (pf.rel_path = 'SKILL.md' OR pf.rel_path LIKE '%/SKILL.md'))::int AS skill_count
FROM plugins p
WHERE p.workspace_id = $1
ORDER BY lower(p.name), p.id;

-- name: GetPlugin :one
SELECT * FROM plugins WHERE workspace_id = $1 AND id = $2;

-- name: LockPluginForWrite :one
SELECT * FROM plugins WHERE workspace_id = $1 AND id = $2 FOR UPDATE;

-- name: LockPluginForBinding :one
SELECT id FROM plugins WHERE workspace_id = $1 AND id = $2 FOR SHARE;

-- name: CreatePlugin :one
INSERT INTO plugins (
    workspace_id, name, version, description, source_kind, template_key,
    enabled, auto_bind, manifest_json, hooks_json, mcp_json, ui_json, created_by, created_at, updated_at
) VALUES (
    @workspace_id, @name, @version, @description, @source_kind, @template_key,
    @enabled, @auto_bind, @manifest_json, @hooks_json, @mcp_json, @ui_json, @created_by, @created_at, @created_at
)
RETURNING *;

-- name: UpdatePlugin :one
UPDATE plugins
SET name = @name, version = @version, description = @description,
    enabled = @enabled, auto_bind = @auto_bind,
    manifest_json = @manifest_json, hooks_json = @hooks_json, mcp_json = @mcp_json, ui_json = @ui_json,
    updated_at = @updated_at
WHERE workspace_id = @workspace_id AND id = @id
RETURNING *;

-- name: DeletePlugin :exec
DELETE FROM plugins WHERE workspace_id = $1 AND id = $2;

-- name: ListPluginFiles :many
SELECT * FROM plugin_files
WHERE workspace_id = $1 AND plugin_id = $2
ORDER BY rel_path, id;

-- name: UpsertPluginFile :one
INSERT INTO plugin_files (workspace_id, plugin_id, rel_path, content, size_bytes, created_at)
VALUES (@workspace_id, @plugin_id, @rel_path, @content, @size_bytes, @created_at)
ON CONFLICT (plugin_id, rel_path) DO UPDATE SET
    content = EXCLUDED.content, size_bytes = EXCLUDED.size_bytes
WHERE plugin_files.workspace_id = EXCLUDED.workspace_id
RETURNING *;

-- name: DeletePluginFiles :exec
DELETE FROM plugin_files WHERE workspace_id = $1 AND plugin_id = $2;

-- name: UpsertAgentPlugin :one
INSERT INTO agent_plugins (workspace_id, agent_id, plugin_id, enabled, created_at, updated_at)
VALUES (@workspace_id, @agent_id, @plugin_id, @enabled, @created_at, @created_at)
ON CONFLICT (agent_id, plugin_id) DO UPDATE SET
    enabled = EXCLUDED.enabled, updated_at = EXCLUDED.updated_at
WHERE agent_plugins.workspace_id = EXCLUDED.workspace_id
RETURNING *;

-- name: DeleteAgentPlugin :execrows
DELETE FROM agent_plugins WHERE workspace_id = $1 AND agent_id = $2 AND plugin_id = $3;

-- name: DeletePluginBindings :exec
DELETE FROM agent_plugins WHERE workspace_id = $1 AND plugin_id = $2;

-- name: ListAgentPluginBindings :many
SELECT sqlc.embed(ap), p.name, p.version, p.description, p.source_kind, p.template_key, p.enabled AS plugin_enabled, p.auto_bind
FROM agent_plugins ap
JOIN plugins p ON p.workspace_id = ap.workspace_id AND p.id = ap.plugin_id
WHERE ap.workspace_id = $1 AND ap.agent_id = $2
ORDER BY lower(p.name), p.id;

-- name: ListEnabledAgentPlugins :many
SELECT p.*
FROM agent_plugins ap
JOIN plugins p ON p.workspace_id = ap.workspace_id AND p.id = ap.plugin_id
WHERE ap.workspace_id = $1 AND ap.agent_id = $2 AND ap.enabled AND p.enabled
ORDER BY lower(p.name), p.id;

-- name: ListAutoBindPluginIDs :many
SELECT id FROM plugins
WHERE workspace_id = $1 AND enabled AND auto_bind
ORDER BY lower(name), id;

-- name: UpdatePluginGitSource :one
UPDATE plugins
SET source_url = @source_url,
    source_ref = @source_ref,
    source_subpath = @source_subpath,
    source_commit_sha = @source_commit_sha,
    updated_at = @updated_at
WHERE workspace_id = @workspace_id AND id = @id
RETURNING *;

-- name: ListPluginPages :many
SELECT id, name, ui_json FROM plugins
WHERE workspace_id = @workspace_id AND enabled AND jsonb_array_length(ui_json->'pages') > 0
ORDER BY lower(name), id;

-- name: PluginPagesChanged :one
SELECT (ui_json <> @incoming_ui::jsonb)::boolean AS changed FROM plugins
WHERE workspace_id = @workspace_id AND id = @id;
