SET LOCAL lock_timeout = '10s';

ALTER TABLE runs
    DROP COLUMN IF EXISTS parent_run_id;

ALTER TABLE issues
    DROP COLUMN IF EXISTS self_completed;

ALTER TABLE workspaces
    DROP COLUMN IF EXISTS agent_issue_completion;
