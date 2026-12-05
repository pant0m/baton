DROP INDEX IF EXISTS runtime_shared_members_workspace_user;
DROP TABLE IF EXISTS runtime_shared_members;
ALTER TABLE runtimes
    DROP COLUMN IF EXISTS custom_machine_name,
    DROP COLUMN IF EXISTS sharing_mode;
