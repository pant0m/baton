DROP INDEX IF EXISTS projects_workspace_folder_idx;

ALTER TABLE projects
    DROP COLUMN IF EXISTS folder_id;

DROP INDEX IF EXISTS project_folders_workspace_pos_idx;

DROP TABLE IF EXISTS project_folders;

DROP INDEX IF EXISTS quick_actions_workspace_visibility_creator_idx;

ALTER TABLE quick_actions
    DROP CONSTRAINT IF EXISTS quick_actions_visibility_check,
    DROP COLUMN IF EXISTS visibility;
