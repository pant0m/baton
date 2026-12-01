-- 053_v100_phase5_dashboard_security_isolation.down.sql

ALTER TABLE workspace_invites DROP COLUMN IF EXISTS use_count;
ALTER TABLE workspace_invites DROP COLUMN IF EXISTS max_uses;

DROP TABLE IF EXISTS project_members;
ALTER TABLE projects DROP COLUMN IF EXISTS visibility;

DROP TABLE IF EXISTS agent_secrets;
DROP TABLE IF EXISTS data_encryption_keys;
DROP TABLE IF EXISTS runtime_rate_limits;
DROP TABLE IF EXISTS runtime_model_pricing;
