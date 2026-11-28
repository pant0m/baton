CREATE TABLE issue_dependencies (
    workspace_id uuid NOT NULL,
    issue_id uuid NOT NULL,
    blocker_id uuid NOT NULL,
    created_by_type text NOT NULL CHECK (created_by_type IN ('member', 'agent')),
    created_by_id uuid NOT NULL,
    created_at timestamptz NOT NULL,
    PRIMARY KEY (issue_id, blocker_id),
    CHECK (issue_id <> blocker_id)
);

CREATE INDEX issue_dependencies_blocker_idx ON issue_dependencies (workspace_id, blocker_id, issue_id);

ALTER TABLE issues ADD COLUMN dependency_start_held boolean NOT NULL DEFAULT false;
CREATE INDEX issues_dependency_start_held_idx ON issues (workspace_id, id) WHERE dependency_start_held;

ALTER TABLE runs DROP CONSTRAINT runs_trigger_kind_check,
    ADD CONSTRAINT runs_trigger_kind_check CHECK (trigger_kind IN (
        'assign', 'workflow', 'mention', 'reply', 'squad_dispatch', 'squad_handoff',
        'squad_escalation', 'chat', 'retry', 'restart', 'followup', 'dependency'
    ));
