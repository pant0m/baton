UPDATE workspaces w
SET issue_counter = GREATEST(w.issue_counter, c.issue_counter)
FROM workspace_issue_counters c
WHERE w.id = c.workspace_id;

DROP TABLE IF EXISTS workspace_issue_counters;
