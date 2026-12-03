UPDATE projects p
SET workflow_id = w.id
FROM workflows w
WHERE p.workflow_id IS NULL
    AND w.workspace_id = p.workspace_id
    AND w.is_default AND w.deleted_at IS NULL;

ALTER TABLE projects ALTER COLUMN workflow_id SET NOT NULL;
