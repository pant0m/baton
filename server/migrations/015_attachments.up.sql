CREATE TABLE attachments (
    id uuid PRIMARY KEY,
    workspace_id uuid NOT NULL,
    uploader_type text NOT NULL,
    uploader_id uuid NOT NULL,
    issue_id uuid,
    comment_id uuid,
    filename text NOT NULL,
    content_type text NOT NULL DEFAULT '',
    size bigint NOT NULL DEFAULT 0 CHECK (size >= 0),
    storage_key text NOT NULL,
    created_at timestamptz NOT NULL,
    bound_at timestamptz,
    CHECK (comment_id IS NULL OR issue_id IS NOT NULL),
    CHECK ((issue_id IS NULL) = (bound_at IS NULL))
);

CREATE INDEX attachments_issue_idx ON attachments (workspace_id, issue_id, created_at, id) WHERE issue_id IS NOT NULL;
CREATE INDEX attachments_comment_idx ON attachments (workspace_id, comment_id, created_at, id) WHERE comment_id IS NOT NULL;
CREATE INDEX attachments_orphan_idx ON attachments (workspace_id, created_at) WHERE issue_id IS NULL;

CREATE TABLE attachment_file_deletions (
    id uuid PRIMARY KEY,
    workspace_id uuid NOT NULL,
    storage_key text NOT NULL,
    created_at timestamptz NOT NULL
);

CREATE INDEX attachment_file_deletions_workspace_idx ON attachment_file_deletions (workspace_id, id);
