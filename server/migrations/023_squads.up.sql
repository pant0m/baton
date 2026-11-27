CREATE TABLE squads (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    name text NOT NULL,
    description text NOT NULL DEFAULT '',
    instructions text NOT NULL DEFAULT '',
    mode text NOT NULL CHECK (mode IN ('leader_dispatch', 'direct_handoff')),
    leader_agent_id uuid NOT NULL,
    created_by uuid NOT NULL,
    archived_at timestamptz,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL
);
CREATE UNIQUE INDEX squads_workspace_active_name ON squads (workspace_id, lower(name)) WHERE archived_at IS NULL;
CREATE INDEX squads_workspace_idx ON squads (workspace_id);

CREATE TABLE squad_members (
    workspace_id uuid NOT NULL,
    squad_id uuid NOT NULL,
    member_type text NOT NULL CHECK (member_type IN ('agent', 'member')),
    member_id uuid NOT NULL,
    role text NOT NULL DEFAULT '',
    position int NOT NULL,
    created_at timestamptz NOT NULL,
    PRIMARY KEY (squad_id, member_type, member_id)
);
CREATE INDEX squad_members_workspace_idx ON squad_members (workspace_id, squad_id);
CREATE INDEX squad_members_member_idx ON squad_members (workspace_id, member_type, member_id);

CREATE TABLE squad_handoffs (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    issue_id uuid NOT NULL,
    squad_id uuid NOT NULL,
    from_agent_id uuid NOT NULL,
    to_type text NOT NULL CHECK (to_type IN ('agent', 'member')),
    to_id uuid NOT NULL,
    comment_id uuid,
    run_id uuid,
    outcome text NOT NULL CHECK (outcome IN (
        'direct', 'escalated_pair_limit', 'escalated_window_limit', 'escalated_no_next',
        'escalated_failure', 'leader_return', 'leader_intervention'
    )),
    created_at timestamptz NOT NULL
);
CREATE INDEX squad_handoffs_issue_created_idx ON squad_handoffs (workspace_id, issue_id, created_at DESC, id DESC);
CREATE INDEX squad_handoffs_issue_squad_idx ON squad_handoffs (workspace_id, issue_id, squad_id, created_at DESC, id DESC);
CREATE UNIQUE INDEX squad_handoffs_failure_run_unique ON squad_handoffs (run_id)
    WHERE outcome = 'escalated_failure' AND run_id IS NOT NULL;

CREATE INDEX issues_workspace_assignee_idx ON issues (workspace_id, assignee_type, assignee_id)
    WHERE assignee_type IS NOT NULL;

ALTER TABLE comments ADD COLUMN client_op_id text,
    ADD COLUMN author_squad_id uuid,
    ADD COLUMN author_is_guest boolean NOT NULL DEFAULT false;
CREATE UNIQUE INDEX comments_client_op_unique ON comments (workspace_id, issue_id, author_type, author_id, client_op_id)
    WHERE client_op_id IS NOT NULL;
