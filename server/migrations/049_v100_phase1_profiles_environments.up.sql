CREATE TABLE runtime_profiles (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    created_by uuid NOT NULL,
    machine_id text NOT NULL,
    name text NOT NULL,
    slug text NOT NULL CHECK (slug ~ '^[a-z0-9][a-z0-9_-]{0,25}$'),
    protocol_family text NOT NULL,
    command_path text NOT NULL,
    fixed_args jsonb NOT NULL DEFAULT '[]'::jsonb,
    env_overrides jsonb NOT NULL DEFAULT '{}'::jsonb,
    description text NOT NULL DEFAULT '',
    enabled boolean NOT NULL DEFAULT true,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    CONSTRAINT runtime_profiles_workspace_slug_key UNIQUE (workspace_id, slug)
);

CREATE INDEX runtime_profiles_machine_idx ON runtime_profiles (workspace_id, machine_id);

CREATE TABLE issue_environments (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    issue_id uuid NOT NULL,
    run_id uuid,
    runtime_id uuid,
    local_key text NOT NULL,
    name text NOT NULL,
    label text NOT NULL DEFAULT '',
    kind text NOT NULL DEFAULT 'web',
    url text NOT NULL DEFAULT '',
    port int NOT NULL DEFAULT 0,
    state text NOT NULL CHECK (state IN ('starting', 'running', 'stopped', 'exited')),
    detail text NOT NULL DEFAULT '',
    log_excerpt text NOT NULL DEFAULT '',
    controllable boolean NOT NULL DEFAULT true,
    started_at timestamptz,
    ended_at timestamptz,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    CONSTRAINT issue_environments_workspace_issue_local_key UNIQUE (workspace_id, issue_id, local_key)
);

CREATE INDEX issue_environments_issue_idx ON issue_environments (workspace_id, issue_id, updated_at DESC);
