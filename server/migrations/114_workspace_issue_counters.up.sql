CREATE TABLE workspace_issue_counters (
    workspace_id UUID PRIMARY KEY,
    issue_counter INTEGER NOT NULL DEFAULT 0
);

INSERT INTO workspace_issue_counters (workspace_id, issue_counter)
SELECT id, issue_counter
FROM workspaces
ON CONFLICT (workspace_id) DO NOTHING;
