DROP INDEX IF EXISTS docs_workspace_folder_position_idx;
ALTER TABLE docs DROP COLUMN IF EXISTS folder_id;
DROP INDEX IF EXISTS doc_folders_workspace_parent_position_idx;
DROP TABLE IF EXISTS doc_folders;
