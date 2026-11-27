CREATE TABLE agents (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    runtime_id uuid,
    name text NOT NULL,
    description text NOT NULL DEFAULT '',
    instructions text NOT NULL DEFAULT '',
    model text NOT NULL DEFAULT '',
    thinking_level text NOT NULL DEFAULT '',
    env_vars jsonb NOT NULL DEFAULT '{}'::jsonb,
    custom_args jsonb NOT NULL DEFAULT '[]'::jsonb,
    max_concurrency int NOT NULL DEFAULT 6,
    archived_at timestamptz,
    created_by uuid NOT NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL
);

CREATE UNIQUE INDEX agents_workspace_active_name ON agents (workspace_id, lower(name)) WHERE archived_at IS NULL;
CREATE INDEX agents_workspace_runtime ON agents (workspace_id, runtime_id);
