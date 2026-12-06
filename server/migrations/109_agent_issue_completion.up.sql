SET LOCAL lock_timeout = '10s';

ALTER TABLE workspaces
    ADD COLUMN agent_issue_completion text NOT NULL DEFAULT 'allowed'
    CHECK (agent_issue_completion IN ('allowed', 'checked', 'reviewed'));

ALTER TABLE issues
    ADD COLUMN self_completed boolean NOT NULL DEFAULT false;

ALTER TABLE runs
    ADD COLUMN parent_run_id uuid;
