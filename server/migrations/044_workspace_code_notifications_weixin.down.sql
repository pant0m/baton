DROP TABLE IF EXISTS agent_messaging_channels;
ALTER TABLE users DROP COLUMN IF EXISTS notification_preferences;
ALTER TABLE workspaces DROP COLUMN IF EXISTS code_settings;
