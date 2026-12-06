ALTER TABLE plugin_data DROP CONSTRAINT plugin_data_value_check;
ALTER TABLE plugin_data ALTER COLUMN value TYPE jsonb USING value::jsonb;
ALTER TABLE plugin_data ADD CONSTRAINT plugin_data_value_check CHECK (jsonb_typeof(value) IN ('object', 'array'));
