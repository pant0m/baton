-- v0.7.0: Harness verification, Baton plugins, unified inbox, VCS PRs, autopilots, quick actions,
-- SSE MCP transport, and custom default workflow promotion.
-- Zero foreign keys and zero cascades; all tables carry workspace_id.

ALTER TABLE project_resources
    ADD COLUMN IF NOT EXISTS verification_policy jsonb NOT NULL DEFAULT '{}'::jsonb;

ALTER TABLE runs
    ADD COLUMN IF NOT EXISTS verification_results jsonb NOT NULL DEFAULT '[]'::jsonb;

ALTER TABLE mcp_servers
    DROP CONSTRAINT IF EXISTS mcp_servers_transport_check,
    ADD CONSTRAINT mcp_servers_transport_check CHECK (transport IN ('stdio', 'http', 'sse'));

ALTER TABLE agent_private_mcp_servers
    DROP CONSTRAINT IF EXISTS agent_private_mcp_servers_transport_check,
    ADD CONSTRAINT agent_private_mcp_servers_transport_check CHECK (transport IN ('stdio', 'http', 'sse'));

ALTER TABLE workflows
    DROP CONSTRAINT IF EXISTS workflows_check,
    ADD CONSTRAINT workflows_default_active_check CHECK (NOT is_default OR deleted_at IS NULL);

CREATE UNIQUE INDEX IF NOT EXISTS workflows_workspace_default_idx
    ON workflows (workspace_id) WHERE is_default AND deleted_at IS NULL;

CREATE TABLE IF NOT EXISTS inbox_items (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    user_id uuid NOT NULL,
    issue_id uuid,
    kind text NOT NULL,
    title text NOT NULL,
    body text NOT NULL DEFAULT '',
    actor_type text NOT NULL DEFAULT 'system',
    actor_id uuid,
    details jsonb NOT NULL DEFAULT '{}'::jsonb,
    read_at timestamptz,
    archived_at timestamptz,
    snoozed_until timestamptz,
    returned_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS inbox_items_ws_user_created_idx
    ON inbox_items (workspace_id, user_id, created_at DESC);

CREATE INDEX IF NOT EXISTS inbox_items_ws_user_active_idx
    ON inbox_items (workspace_id, user_id) WHERE archived_at IS NULL;

CREATE TABLE IF NOT EXISTS plugins (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    name text NOT NULL,
    version text NOT NULL DEFAULT '1.0.0',
    description text NOT NULL DEFAULT '',
    source_kind text NOT NULL DEFAULT 'manual',
    template_key text NOT NULL DEFAULT '',
    enabled boolean NOT NULL DEFAULT true,
    auto_bind boolean NOT NULL DEFAULT false,
    manifest_json jsonb NOT NULL DEFAULT '{}'::jsonb,
    hooks_json jsonb NOT NULL DEFAULT '{}'::jsonb,
    mcp_json jsonb NOT NULL DEFAULT '{}'::jsonb,
    created_by uuid NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX IF NOT EXISTS plugins_workspace_name_idx
    ON plugins (workspace_id, lower(name));

CREATE TABLE IF NOT EXISTS plugin_files (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    plugin_id uuid NOT NULL,
    rel_path text NOT NULL,
    content text NOT NULL,
    size_bytes integer NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX IF NOT EXISTS plugin_files_plugin_rel_path_idx
    ON plugin_files (plugin_id, rel_path);

CREATE INDEX IF NOT EXISTS plugin_files_workspace_plugin_idx
    ON plugin_files (workspace_id, plugin_id);

CREATE TABLE IF NOT EXISTS agent_plugins (
    workspace_id uuid NOT NULL,
    agent_id uuid NOT NULL,
    plugin_id uuid NOT NULL,
    enabled boolean NOT NULL DEFAULT true,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (agent_id, plugin_id)
);

CREATE INDEX IF NOT EXISTS agent_plugins_workspace_plugin_idx
    ON agent_plugins (workspace_id, plugin_id);

CREATE TABLE IF NOT EXISTS issue_pull_requests (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    issue_id uuid NOT NULL,
    provider text NOT NULL CHECK (provider IN ('github', 'gitlab', 'gitea')),
    repo_full_name text NOT NULL DEFAULT '',
    number integer NOT NULL DEFAULT 0,
    title text NOT NULL DEFAULT '',
    url text NOT NULL,
    head_branch text NOT NULL DEFAULT '',
    state text NOT NULL DEFAULT 'open' CHECK (state IN ('open', 'draft', 'merged', 'closed')),
    ci_status text NOT NULL DEFAULT 'unknown' CHECK (ci_status IN ('unknown', 'pending', 'passed', 'failed')),
    additions integer NOT NULL DEFAULT 0,
    deletions integer NOT NULL DEFAULT 0,
    changed_files integer NOT NULL DEFAULT 0,
    link_source text NOT NULL DEFAULT 'manual' CHECK (link_source IN ('auto', 'manual', 'ship')),
    merged_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX IF NOT EXISTS issue_pull_requests_ws_issue_url_idx
    ON issue_pull_requests (workspace_id, issue_id, url);

CREATE INDEX IF NOT EXISTS issue_pull_requests_ws_issue_idx
    ON issue_pull_requests (workspace_id, issue_id, updated_at DESC);

CREATE TABLE IF NOT EXISTS quick_actions (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    name text NOT NULL,
    description text NOT NULL DEFAULT '',
    prompt text NOT NULL,
    target_agent_id uuid,
    target_squad_id uuid,
    target_status_key text NOT NULL DEFAULT '',
    use_count integer NOT NULL DEFAULT 0,
    created_by uuid NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS quick_actions_workspace_idx
    ON quick_actions (workspace_id, created_at ASC, id ASC);

CREATE TABLE IF NOT EXISTS autopilots (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    name text NOT NULL,
    description text NOT NULL DEFAULT '',
    trigger_kind text NOT NULL CHECK (trigger_kind IN ('schedule', 'webhook')),
    enabled boolean NOT NULL DEFAULT true,
    cron_expression text NOT NULL DEFAULT '',
    timezone text NOT NULL DEFAULT 'UTC',
    webhook_token text NOT NULL DEFAULT '',
    payload_filter_path text NOT NULL DEFAULT '',
    payload_filter_value text NOT NULL DEFAULT '',
    project_id uuid,
    assignee_type text NOT NULL DEFAULT '',
    assignee_id uuid,
    issue_title_template text NOT NULL DEFAULT '',
    issue_description_template text NOT NULL DEFAULT '',
    last_run_at timestamptz,
    next_run_at timestamptz,
    run_count integer NOT NULL DEFAULT 0,
    created_by uuid NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS autopilots_workspace_idx
    ON autopilots (workspace_id, created_at DESC, id DESC);

CREATE UNIQUE INDEX IF NOT EXISTS autopilots_webhook_token_idx
    ON autopilots (webhook_token) WHERE webhook_token <> '';

CREATE INDEX IF NOT EXISTS autopilots_due_schedule_idx
    ON autopilots (next_run_at) WHERE enabled AND trigger_kind = 'schedule' AND next_run_at IS NOT NULL;

CREATE TABLE IF NOT EXISTS autopilot_runs (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    autopilot_id uuid NOT NULL,
    source text NOT NULL CHECK (source IN ('schedule', 'webhook', 'manual')),
    status text NOT NULL CHECK (status IN ('completed', 'failed', 'skipped')),
    issue_id uuid,
    issue_identifier text NOT NULL DEFAULT '',
    error_message text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS autopilot_runs_ws_autopilot_idx
    ON autopilot_runs (workspace_id, autopilot_id, created_at DESC, id DESC);
