SET LOCAL lock_timeout = '3s';
SET LOCAL statement_timeout = '30s';

UPDATE doc_revisions SET deliverable_pinned=false WHERE deliverable_pinned;
