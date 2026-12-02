SET LOCAL lock_timeout = '3s';
SET LOCAL statement_timeout = '30s';

ALTER TABLE doc_comments DROP COLUMN reply_notice;
ALTER TABLE doc_revisions DROP COLUMN deliverable_pinned;
