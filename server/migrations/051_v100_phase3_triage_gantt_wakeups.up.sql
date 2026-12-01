ALTER TABLE issues
    ADD COLUMN IF NOT EXISTS start_date date,
    ADD COLUMN IF NOT EXISTS due_date date,
    ADD COLUMN duplicate_of_id uuid;

ALTER TABLE issues
    DROP CONSTRAINT IF EXISTS issues_dates_order_check,
    ADD CONSTRAINT issues_dates_order_check CHECK (due_date IS NULL OR start_date IS NULL OR due_date >= start_date);

CREATE INDEX issues_workspace_duplicate_of_idx ON issues (workspace_id, duplicate_of_id) WHERE duplicate_of_id IS NOT NULL;

ALTER TABLE issue_views DROP CONSTRAINT IF EXISTS issue_views_layout_check;
ALTER TABLE issue_views ADD CONSTRAINT issue_views_layout_check CHECK (layout IN ('board', 'swimlane', 'list', 'gantt'));

ALTER TABLE comments
    ADD COLUMN resolved_at timestamptz,
    ADD COLUMN resolved_by uuid;

CREATE TABLE comment_reactions (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    issue_id uuid NOT NULL,
    comment_id uuid NOT NULL,
    user_id uuid NOT NULL,
    emoji text NOT NULL,
    created_at timestamptz NOT NULL,
    CONSTRAINT comment_reactions_comment_user_emoji_key UNIQUE (comment_id, user_id, emoji)
);

CREATE INDEX comment_reactions_workspace_issue_idx ON comment_reactions (workspace_id, issue_id);
CREATE INDEX comment_reactions_workspace_comment_idx ON comment_reactions (workspace_id, comment_id, created_at ASC);

CREATE TABLE issue_subscribers (
    workspace_id uuid NOT NULL,
    issue_id uuid NOT NULL,
    user_id uuid NOT NULL,
    created_at timestamptz NOT NULL,
    PRIMARY KEY (workspace_id, issue_id, user_id)
);

CREATE INDEX issue_subscribers_workspace_user_idx ON issue_subscribers (workspace_id, user_id);

CREATE TABLE issue_reads (
    workspace_id uuid NOT NULL,
    issue_id uuid NOT NULL,
    user_id uuid NOT NULL,
    last_read_at timestamptz NOT NULL,
    PRIMARY KEY (workspace_id, issue_id, user_id)
);

CREATE INDEX issue_reads_workspace_user_idx ON issue_reads (workspace_id, user_id);

CREATE TABLE wakeups (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    issue_id uuid,
    chat_id uuid,
    agent_id uuid NOT NULL,
    created_by_type text NOT NULL,
    created_by_id uuid NOT NULL,
    prompt text NOT NULL,
    fire_at timestamptz NOT NULL,
    status text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'fired', 'cancelled', 'failed')),
    fired_run_id uuid,
    failure_reason text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    CONSTRAINT wakeups_scope_check CHECK ((issue_id IS NOT NULL) <> (chat_id IS NOT NULL))
);

CREATE INDEX wakeups_pending_fire_at_idx ON wakeups (fire_at) WHERE status = 'pending';
CREATE INDEX wakeups_workspace_issue_idx ON wakeups (workspace_id, issue_id);
CREATE INDEX wakeups_workspace_chat_idx ON wakeups (workspace_id, chat_id);

ALTER TABLE runs
    DROP CONSTRAINT IF EXISTS runs_trigger_kind_check,
    ADD CONSTRAINT runs_trigger_kind_check CHECK (trigger_kind IN (
        'assign', 'workflow', 'mention', 'reply', 'squad_dispatch', 'squad_handoff',
        'squad_escalation', 'squad_parallel', 'squad_synthesis', 'squad_review',
        'ci_fix', 'chat', 'retry', 'restart', 'followup', 'dependency',
        'children_completed', 'failover', 'wakeup'
    ));
