-- 053_v100_phase5_dashboard_security_isolation.up.sql

CREATE TABLE IF NOT EXISTS runtime_model_pricing (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    provider text NOT NULL,
    model text NOT NULL,
    input_per_1m double precision NOT NULL DEFAULT 0 CHECK (input_per_1m >= 0),
    output_per_1m double precision NOT NULL DEFAULT 0 CHECK (output_per_1m >= 0),
    cache_read_per_1m double precision NOT NULL DEFAULT 0 CHECK (cache_read_per_1m >= 0),
    cache_write_per_1m double precision NOT NULL DEFAULT 0 CHECK (cache_write_per_1m >= 0),
    updated_by uuid NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (workspace_id, provider, model)
);

CREATE TABLE IF NOT EXISTS runtime_rate_limits (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    runtime_id uuid NOT NULL,
    window_kind text NOT NULL CHECK (window_kind IN ('5h', '7d', 'daily', 'requests')),
    utilization_pct double precision NOT NULL DEFAULT 0 CHECK (utilization_pct >= 0 AND utilization_pct <= 100),
    resets_at timestamptz,
    detail text NOT NULL DEFAULT '',
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (runtime_id, window_kind)
);

CREATE INDEX IF NOT EXISTS runtime_rate_limits_workspace_runtime_idx
    ON runtime_rate_limits (workspace_id, runtime_id);

CREATE TABLE IF NOT EXISTS data_encryption_keys (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    key_version integer NOT NULL CHECK (key_version >= 1),
    wrapped_dek text NOT NULL,
    status text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'retired')),
    created_at timestamptz NOT NULL DEFAULT now(),
    rotated_at timestamptz,
    UNIQUE (workspace_id, key_version)
);

CREATE UNIQUE INDEX IF NOT EXISTS data_encryption_keys_one_active_idx
    ON data_encryption_keys (workspace_id)
    WHERE status = 'active';

CREATE TABLE IF NOT EXISTS agent_secrets (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    agent_id uuid NOT NULL,
    env_key text NOT NULL,
    key_version integer NOT NULL,
    ciphertext text NOT NULL,
    nonce text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (agent_id, env_key)
);

CREATE INDEX IF NOT EXISTS agent_secrets_workspace_agent_idx
    ON agent_secrets (workspace_id, agent_id);

ALTER TABLE projects
    ADD COLUMN IF NOT EXISTS visibility text NOT NULL DEFAULT 'workspace'
    CHECK (visibility IN ('workspace', 'private'));

CREATE TABLE IF NOT EXISTS project_members (
    workspace_id uuid NOT NULL,
    project_id uuid NOT NULL,
    user_id uuid NOT NULL,
    role text NOT NULL DEFAULT 'member' CHECK (role IN ('lead', 'member')),
    added_by uuid NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (project_id, user_id)
);

CREATE INDEX IF NOT EXISTS project_members_workspace_user_idx
    ON project_members (workspace_id, user_id);

ALTER TABLE workspace_invites
    ADD COLUMN IF NOT EXISTS max_uses integer CHECK (max_uses IS NULL OR max_uses >= 1);

ALTER TABLE workspace_invites
    ADD COLUMN IF NOT EXISTS use_count integer NOT NULL DEFAULT 0 CHECK (use_count >= 0);

UPDATE workspace_invites
SET max_uses = 1,
    use_count = CASE WHEN accepted_at IS NOT NULL THEN 1 ELSE 0 END
WHERE max_uses IS NULL AND use_count = 0;
