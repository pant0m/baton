CREATE TABLE docs (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    project_id uuid,
    parent_id uuid,
    title text NOT NULL,
    content text NOT NULL DEFAULT '',
    icon text NOT NULL DEFAULT 'doc',
    position float8 NOT NULL DEFAULT 0,
    revision int NOT NULL DEFAULT 1,
    created_by_type text NOT NULL,
    created_by_id uuid NOT NULL,
    updated_by_type text NOT NULL,
    updated_by_id uuid NOT NULL,
    archived_at timestamptz,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL
);

CREATE INDEX docs_workspace_parent_position_idx ON docs (workspace_id, parent_id, position);
CREATE INDEX docs_workspace_updated_idx ON docs (workspace_id, updated_at DESC);

CREATE TABLE doc_revisions (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    doc_id uuid NOT NULL,
    revision int NOT NULL,
    title text NOT NULL,
    content text NOT NULL,
    summary text NOT NULL DEFAULT '',
    author_type text NOT NULL,
    author_id uuid NOT NULL,
    created_at timestamptz NOT NULL,
    CONSTRAINT doc_revisions_doc_revision_key UNIQUE (doc_id, revision)
);

CREATE TABLE doc_comments (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    doc_id uuid NOT NULL,
    parent_id uuid,
    anchor_quote text NOT NULL DEFAULT '',
    anchor_prefix text NOT NULL DEFAULT '',
    anchor_suffix text NOT NULL DEFAULT '',
    body text NOT NULL,
    author_type text NOT NULL,
    author_id uuid NOT NULL,
    resolved_at timestamptz,
    resolved_by uuid,
    chat_id uuid,
    run_id uuid,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL
);

CREATE INDEX doc_comments_workspace_doc_created_idx ON doc_comments (workspace_id, doc_id, created_at ASC);

CREATE TABLE issue_deliverables (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    issue_id uuid NOT NULL,
    slot_key text NOT NULL,
    title text NOT NULL,
    kind text NOT NULL DEFAULT 'file' CHECK (kind IN ('document', 'file', 'report', 'spreadsheet', 'link')),
    current_version int NOT NULL DEFAULT 1,
    current_attachment_id uuid,
    current_doc_id uuid,
    current_doc_revision int,
    current_url text NOT NULL DEFAULT '',
    current_filename text NOT NULL DEFAULT '',
    current_content_type text NOT NULL DEFAULT '',
    current_size bigint NOT NULL DEFAULT 0,
    accepted_version int,
    accepted_review_id uuid,
    accepted_at timestamptz,
    created_by_type text NOT NULL,
    created_by_id uuid NOT NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    CONSTRAINT issue_deliverables_workspace_issue_slot_key UNIQUE (workspace_id, issue_id, slot_key)
);

CREATE INDEX issue_deliverables_doc_idx ON issue_deliverables (workspace_id, current_doc_id) WHERE current_doc_id IS NOT NULL;

CREATE TABLE issue_deliverable_versions (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    deliverable_id uuid NOT NULL,
    issue_id uuid NOT NULL,
    version int NOT NULL,
    attachment_id uuid,
    doc_id uuid,
    doc_revision int,
    external_url text NOT NULL DEFAULT '',
    filename text NOT NULL DEFAULT '',
    content_type text NOT NULL DEFAULT '',
    size bigint NOT NULL DEFAULT 0,
    change_note text NOT NULL DEFAULT '',
    author_type text NOT NULL,
    author_id uuid NOT NULL,
    created_at timestamptz NOT NULL,
    CONSTRAINT issue_deliverable_versions_deliverable_version_key UNIQUE (deliverable_id, version)
);

CREATE INDEX issue_deliverable_versions_issue_idx ON issue_deliverable_versions (workspace_id, issue_id);
CREATE INDEX issue_deliverable_versions_attachment_idx ON issue_deliverable_versions (workspace_id, attachment_id) WHERE attachment_id IS NOT NULL;
CREATE INDEX issue_deliverable_versions_doc_idx ON issue_deliverable_versions (workspace_id, doc_id) WHERE doc_id IS NOT NULL;

ALTER TABLE issue_reviews ADD COLUMN frozen_deliverables jsonb NOT NULL DEFAULT '[]'::jsonb;
