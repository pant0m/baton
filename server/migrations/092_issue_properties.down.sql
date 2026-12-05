ALTER TABLE issues DROP COLUMN IF EXISTS property_values;
DROP INDEX IF EXISTS issue_properties_workspace_position_idx;
DROP INDEX IF EXISTS issue_properties_workspace_active_name_key;
DROP TABLE IF EXISTS issue_properties;
