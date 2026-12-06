-- json keeps object keys in the order the writer sent them; tables render columns in that order.
ALTER TABLE plugin_data DROP CONSTRAINT plugin_data_value_check;
ALTER TABLE plugin_data ALTER COLUMN value TYPE json USING value::json;
ALTER TABLE plugin_data ADD CONSTRAINT plugin_data_value_check CHECK (json_typeof(value) IN ('object', 'array'));
