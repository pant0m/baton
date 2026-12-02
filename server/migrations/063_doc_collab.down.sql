SET LOCAL lock_timeout = '3s';
SET LOCAL statement_timeout = '30s';

ALTER TABLE doc_revisions DROP COLUMN contributors;
DROP TABLE doc_collab_states;
