DROP TABLE IF EXISTS autopilot_runs;
DROP TABLE IF EXISTS autopilots;
DROP TABLE IF EXISTS quick_actions;
DROP TABLE IF EXISTS issue_pull_requests;
DROP TABLE IF EXISTS agent_plugins;
DROP TABLE IF EXISTS plugin_files;
DROP TABLE IF EXISTS plugins;
DROP TABLE IF EXISTS inbox_items;

DROP INDEX IF EXISTS workflows_workspace_default_idx;

ALTER TABLE workflows
    DROP CONSTRAINT IF EXISTS workflows_default_active_check;

UPDATE workflows
SET is_default = (name = 'Default' AND deleted_at IS NULL)
WHERE deleted_at IS NULL;

ALTER TABLE workflows
    ADD CONSTRAINT workflows_check CHECK (CASE WHEN is_default THEN name = 'Default' AND deleted_at IS NULL ELSE lower(name) <> 'default' END);

ALTER TABLE agent_private_mcp_servers
    DROP CONSTRAINT IF EXISTS agent_private_mcp_servers_transport_check,
    ADD CONSTRAINT agent_private_mcp_servers_transport_check CHECK (transport IN ('stdio', 'http'));

ALTER TABLE mcp_servers
    DROP CONSTRAINT IF EXISTS mcp_servers_transport_check,
    ADD CONSTRAINT mcp_servers_transport_check CHECK (transport IN ('stdio', 'http'));

ALTER TABLE runs
    DROP COLUMN IF EXISTS verification_results;

ALTER TABLE project_resources
    DROP COLUMN IF EXISTS verification_policy;
