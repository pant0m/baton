SET LOCAL lock_timeout = '3s';
SET LOCAL statement_timeout = '30s';

ALTER TABLE doc_comments ADD COLUMN reply_notice text NOT NULL DEFAULT '';
ALTER TABLE doc_revisions ADD COLUMN deliverable_pinned boolean NOT NULL DEFAULT false;
