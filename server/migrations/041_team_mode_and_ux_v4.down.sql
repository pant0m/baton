-- 041_team_mode_and_ux_v4.down.sql

DROP INDEX IF EXISTS chats_workspace_shared_idx;
ALTER TABLE chats
    DROP COLUMN IF EXISTS auto_mode,
    DROP COLUMN IF EXISTS visibility;

DROP TABLE IF EXISTS daemon_setup_tokens;
DROP TABLE IF EXISTS workspace_invites;
