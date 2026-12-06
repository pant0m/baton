SET LOCAL lock_timeout = '10s';
ALTER TABLE issues DROP COLUMN done_checks;
