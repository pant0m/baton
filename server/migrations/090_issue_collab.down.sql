SET LOCAL lock_timeout = '3s';
SET LOCAL statement_timeout = '30s';

DROP TABLE issue_collab_states;
ALTER TABLE issues DROP COLUMN description_revision, DROP COLUMN title_revision;
