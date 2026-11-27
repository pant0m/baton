CREATE TABLE runs (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    issue_id uuid NOT NULL,
    agent_id uuid NOT NULL,
    runtime_id uuid,
    trigger_kind text NOT NULL CHECK (trigger_kind IN ('assign', 'retry')),
    triggered_by_type text NOT NULL,
    triggered_by_id uuid NOT NULL,
    status text NOT NULL CHECK (status IN ('queued', 'claimed', 'running', 'completed', 'failed', 'cancelled')),
    attempt int NOT NULL DEFAULT 1,
    retry_of_run_id uuid,
    generation bigint NOT NULL DEFAULT 0,
    failure_kind text NOT NULL DEFAULT '',
    failure_message text NOT NULL DEFAULT '',
    session_id text NOT NULL DEFAULT '',
    claimed_at timestamptz,
    started_at timestamptz,
    finished_at timestamptz,
    last_heartbeat_at timestamptz,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL
);
CREATE UNIQUE INDEX runs_retry_of_unique ON runs (retry_of_run_id) WHERE retry_of_run_id IS NOT NULL;
CREATE UNIQUE INDEX runs_active_session_unique ON runs (workspace_id, agent_id, issue_id) WHERE status IN ('claimed', 'running');
CREATE INDEX runs_issue_idx ON runs (workspace_id, issue_id, created_at DESC, id DESC);
CREATE INDEX runs_queue_idx ON runs (workspace_id, status, created_at, id);
CREATE INDEX runs_runtime_idx ON runs (workspace_id, runtime_id, status);

CREATE TABLE run_events (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    run_id uuid NOT NULL,
    seq bigint NOT NULL,
    kind text NOT NULL,
    payload jsonb NOT NULL,
    created_at timestamptz NOT NULL
);
CREATE UNIQUE INDEX run_events_seq_unique ON run_events (run_id, seq);

CREATE TABLE run_usage (
    workspace_id uuid NOT NULL,
    run_id uuid NOT NULL,
    provider text NOT NULL,
    model text NOT NULL,
    input_tokens bigint NOT NULL DEFAULT 0,
    output_tokens bigint NOT NULL DEFAULT 0,
    cache_read_tokens bigint NOT NULL DEFAULT 0,
    cache_write_tokens bigint NOT NULL DEFAULT 0,
    total_tokens bigint NOT NULL DEFAULT 0,
    cost_usd double precision,
    observation_seq bigint NOT NULL DEFAULT 0,
    updated_at timestamptz NOT NULL,
    PRIMARY KEY (run_id, provider, model)
);

CREATE TABLE run_tokens (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    run_id uuid NOT NULL,
    agent_id uuid NOT NULL,
    issue_id uuid NOT NULL,
    token_hash text NOT NULL,
    expires_at timestamptz NOT NULL,
    revoked_at timestamptz,
    created_at timestamptz NOT NULL
);
CREATE UNIQUE INDEX run_tokens_hash_unique ON run_tokens (token_hash);
CREATE INDEX run_tokens_run_idx ON run_tokens (run_id);

CREATE TABLE agent_issue_sessions (
    workspace_id uuid NOT NULL,
    agent_id uuid NOT NULL,
    issue_id uuid NOT NULL,
    runtime_id uuid NOT NULL,
    session_id text NOT NULL,
    updated_at timestamptz NOT NULL,
    PRIMARY KEY (agent_id, issue_id)
);
