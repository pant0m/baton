DROP TABLE issue_summons;
ALTER TABLE issues DROP COLUMN owner_id, DROP COLUMN custom_fields, DROP COLUMN issue_type_key;
DROP TABLE issue_types;
