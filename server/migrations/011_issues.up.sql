ALTER TABLE workspaces ADD COLUMN issue_counter integer NOT NULL DEFAULT 0;

CREATE TABLE issues (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    number integer NOT NULL,
    title text NOT NULL,
    description text NOT NULL DEFAULT '',
    status_key text NOT NULL,
    priority text NOT NULL CHECK (priority IN ('urgent', 'high', 'medium', 'low', 'none')),
    assignee_type text,
    assignee_id uuid,
    creator_type text NOT NULL,
    creator_id uuid NOT NULL,
    project_id uuid,
    parent_id uuid,
    start_date date,
    due_date date,
    position double precision NOT NULL,
    revision integer NOT NULL DEFAULT 1,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    UNIQUE (workspace_id, number),
    CHECK ((assignee_type IS NULL) = (assignee_id IS NULL))
);

CREATE INDEX issues_workspace_status_position_idx ON issues (workspace_id, status_key, position);
CREATE INDEX issues_workspace_project_idx ON issues (workspace_id, project_id);
CREATE INDEX issues_workspace_parent_idx ON issues (workspace_id, parent_id);
