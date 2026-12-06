SET LOCAL lock_timeout = '10s';
ALTER TABLE issues ADD COLUMN done_checks jsonb;
