-- Budgets whose workspace is gone would block the constraint; the cascade
-- this restores would have removed them anyway.
DELETE FROM workspace_usage_budgets b
WHERE NOT EXISTS (SELECT 1 FROM workspaces w WHERE w.id = b.workspace_id);

ALTER TABLE workspace_usage_budgets
    ADD CONSTRAINT workspace_usage_budgets_workspace_id_fkey
    FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE;
