-- v0.8.0: Heterogeneous failover routing, inline review Git diffs & line comments,
-- and Git-sourced .claude-plugin provenance tracking.
-- Zero foreign keys and zero cascades; all tables carry workspace_id.

ALTER TABLE agents
    ADD COLUMN IF NOT EXISTS fallback_routes jsonb NOT NULL DEFAULT '[]'::jsonb;

ALTER TABLE runs
    ADD COLUMN IF NOT EXISTS route_index integer NOT NULL DEFAULT 0 CHECK (route_index >= 0 AND route_index <= 3),
    ADD COLUMN IF NOT EXISTS routed_from_run_id uuid,
    ADD COLUMN IF NOT EXISTS route_reason text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS effective_model text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS effective_thinking_level text NOT NULL DEFAULT '',
    DROP CONSTRAINT IF EXISTS runs_trigger_kind_check,
    ADD CONSTRAINT runs_trigger_kind_check CHECK (trigger_kind IN (
        'assign', 'workflow', 'mention', 'reply', 'squad_dispatch', 'squad_handoff',
        'squad_escalation', 'squad_parallel', 'squad_synthesis', 'squad_review',
        'ci_fix', 'chat', 'retry', 'restart', 'followup', 'dependency',
        'children_completed', 'failover'
    ));

CREATE INDEX IF NOT EXISTS runs_routed_from_idx
    ON runs (workspace_id, routed_from_run_id) WHERE routed_from_run_id IS NOT NULL;

CREATE TABLE IF NOT EXISTS run_diffs (
    run_id uuid PRIMARY KEY,
    workspace_id uuid NOT NULL,
    issue_id uuid,
    base_sha text NOT NULL DEFAULT '',
    head_sha text NOT NULL DEFAULT '',
    branch_name text NOT NULL DEFAULT '',
    files_json jsonb NOT NULL DEFAULT '[]'::jsonb,
    patch_text text NOT NULL DEFAULT '',
    truncated boolean NOT NULL DEFAULT false,
    secret_redacted boolean NOT NULL DEFAULT false,
    total_additions integer NOT NULL DEFAULT 0,
    total_deletions integer NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS run_diffs_issue_idx
    ON run_diffs (workspace_id, issue_id, created_at DESC) WHERE issue_id IS NOT NULL;

CREATE TABLE IF NOT EXISTS review_line_comments (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    issue_id uuid NOT NULL,
    review_id uuid NOT NULL,
    run_id uuid NOT NULL,
    file_path text NOT NULL,
    line_side text NOT NULL CHECK (line_side IN ('new', 'old')),
    line_number integer NOT NULL CHECK (line_number > 0),
    end_line_number integer CHECK (end_line_number IS NULL OR end_line_number >= line_number),
    code_snippet text NOT NULL DEFAULT '',
    body text NOT NULL,
    author_type text NOT NULL,
    author_id uuid NOT NULL,
    resolved_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS review_line_comments_review_idx
    ON review_line_comments (workspace_id, review_id, file_path, line_number, created_at);

CREATE INDEX IF NOT EXISTS review_line_comments_issue_idx
    ON review_line_comments (workspace_id, issue_id);

ALTER TABLE plugins
    ADD COLUMN IF NOT EXISTS source_url text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS source_ref text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS source_subpath text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS source_commit_sha text NOT NULL DEFAULT '';
