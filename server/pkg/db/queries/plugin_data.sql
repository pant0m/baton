-- name: PluginDataUsageExceptKey :one
SELECT count(*)::int AS keys, COALESCE(sum(size_bytes), 0)::bigint AS bytes,
       octet_length((@value::json)::text)::int AS value_bytes,
       -- Parsing as jsonb rejects numbers and strings PostgreSQL cannot represent.
       jsonb_typeof(@value::jsonb) AS kind
FROM plugin_data
WHERE workspace_id = @workspace_id AND plugin_id = @plugin_id
  AND NOT (key = @key AND project_id IS NOT DISTINCT FROM sqlc.narg(project_id)::uuid);

-- name: PluginBoundToAgent :one
SELECT EXISTS (SELECT 1 FROM agent_plugins
    WHERE workspace_id = @workspace_id AND agent_id = @agent_id AND plugin_id = @plugin_id AND enabled)::boolean;

-- name: PutPluginData :exec
INSERT INTO plugin_data (workspace_id, plugin_id, project_id, key, value, size_bytes)
VALUES (@workspace_id, @plugin_id, sqlc.narg(project_id)::uuid, @key, @value, @size_bytes)
ON CONFLICT (workspace_id, plugin_id, project_id, key)
DO UPDATE SET value = EXCLUDED.value, size_bytes = EXCLUDED.size_bytes;

-- name: GetPluginData :one
-- No row means the plugin is missing or disabled; a NULL value means the key was never written.
SELECT (SELECT d.value FROM plugin_data d
        WHERE d.workspace_id = p.workspace_id AND d.plugin_id = p.id AND d.key = @key
          AND d.project_id IS NOT DISTINCT FROM sqlc.narg(project_id)::uuid)::json AS value
FROM plugins p
WHERE p.workspace_id = @workspace_id AND p.id = @plugin_id AND p.enabled;

-- name: DeletePluginDataKey :execrows
DELETE FROM plugin_data
WHERE workspace_id = @workspace_id AND plugin_id = @plugin_id AND key = @key
  AND project_id IS NOT DISTINCT FROM sqlc.narg(project_id)::uuid;

-- name: DeletePluginData :exec
WITH locked AS MATERIALIZED (
    SELECT id FROM plugin_data d WHERE d.workspace_id = @workspace_id AND d.plugin_id = @plugin_id ORDER BY id FOR UPDATE
)
DELETE FROM plugin_data d WHERE d.workspace_id = @workspace_id AND d.id IN (SELECT id FROM locked);

-- name: DeleteProjectPluginData :exec
WITH locked AS MATERIALIZED (
    SELECT id FROM plugin_data d WHERE d.workspace_id = @workspace_id AND d.project_id = @project_id ORDER BY id FOR UPDATE
)
DELETE FROM plugin_data d WHERE d.workspace_id = @workspace_id AND d.id IN (SELECT id FROM locked);

-- name: PurgeWorkspacePluginData :execrows
WITH locked AS MATERIALIZED (
    SELECT id FROM plugin_data d WHERE d.workspace_id = @workspace_id ORDER BY id LIMIT 500 FOR UPDATE
)
DELETE FROM plugin_data d WHERE d.workspace_id = @workspace_id AND d.id IN (SELECT id FROM locked);
