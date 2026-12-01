CREATE TABLE issue_types (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    key text NOT NULL,
    name text NOT NULL,
    color text NOT NULL DEFAULT '#64748b',
    icon text NOT NULL DEFAULT 'task',
    description text NOT NULL DEFAULT '',
    default_assignee_type text CHECK (default_assignee_type IS NULL OR default_assignee_type IN ('member', 'agent', 'squad')),
    default_assignee_id uuid,
    workflow_id uuid,
    acceptance_template text NOT NULL DEFAULT '',
    fields jsonb NOT NULL DEFAULT '[]'::jsonb,
    is_builtin boolean NOT NULL DEFAULT false,
    position int NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL
);

CREATE UNIQUE INDEX issue_types_workspace_key_idx ON issue_types (workspace_id, key);

ALTER TABLE issues
    ADD COLUMN issue_type_key text NOT NULL DEFAULT 'task',
    ADD COLUMN custom_fields jsonb NOT NULL DEFAULT '{}'::jsonb,
    ADD COLUMN owner_id uuid;

CREATE INDEX issues_workspace_type_idx ON issues (workspace_id, issue_type_key);

CREATE TABLE issue_summons (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    issue_id uuid NOT NULL,
    chat_id uuid NOT NULL,
    initial_run_id uuid,
    target_type text NOT NULL CHECK (target_type IN ('agent', 'squad')),
    target_id uuid NOT NULL,
    summoned_by uuid NOT NULL,
    prompt_preview text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL
);

CREATE INDEX issue_summons_issue_idx ON issue_summons (workspace_id, issue_id, created_at DESC, id DESC);
CREATE INDEX issue_summons_chat_idx ON issue_summons (workspace_id, chat_id);
