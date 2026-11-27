CREATE TABLE mcp_servers (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    name text NOT NULL,
    normalized_name text NOT NULL,
    transport text NOT NULL CHECK (transport IN ('stdio', 'http')),
    description text NOT NULL DEFAULT '',
    command text NOT NULL DEFAULT '',
    args jsonb NOT NULL DEFAULT '[]'::jsonb,
    env jsonb NOT NULL DEFAULT '{}'::jsonb,
    cwd text NOT NULL DEFAULT '',
    url text NOT NULL DEFAULT '',
    headers jsonb NOT NULL DEFAULT '{}'::jsonb,
    created_by uuid NOT NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL
);

CREATE UNIQUE INDEX mcp_servers_workspace_name_idx ON mcp_servers (workspace_id, normalized_name);

CREATE TABLE agent_mcp_servers (
    workspace_id uuid NOT NULL,
    agent_id uuid NOT NULL,
    mcp_server_id uuid NOT NULL,
    enabled boolean NOT NULL DEFAULT true,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    PRIMARY KEY (agent_id, mcp_server_id)
);

CREATE INDEX agent_mcp_servers_workspace_server_idx ON agent_mcp_servers (workspace_id, mcp_server_id);

CREATE TABLE agent_private_mcp_servers (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    agent_id uuid NOT NULL,
    name text NOT NULL,
    normalized_name text NOT NULL,
    transport text NOT NULL CHECK (transport IN ('stdio', 'http')),
    description text NOT NULL DEFAULT '',
    command text NOT NULL DEFAULT '',
    args jsonb NOT NULL DEFAULT '[]'::jsonb,
    env jsonb NOT NULL DEFAULT '{}'::jsonb,
    cwd text NOT NULL DEFAULT '',
    url text NOT NULL DEFAULT '',
    headers jsonb NOT NULL DEFAULT '{}'::jsonb,
    enabled boolean NOT NULL DEFAULT true,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL
);

CREATE UNIQUE INDEX agent_private_mcp_servers_agent_name_idx
    ON agent_private_mcp_servers (workspace_id, agent_id, normalized_name);
