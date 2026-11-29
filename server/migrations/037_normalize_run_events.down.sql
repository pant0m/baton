-- The canonical rewrite of 037 is not reversible: the server no longer reads
-- the legacy dialects, and canonical rows decode as they did before. Reverting
-- drops only the kind constraint.
ALTER TABLE run_events DROP CONSTRAINT IF EXISTS run_events_kind_check;
