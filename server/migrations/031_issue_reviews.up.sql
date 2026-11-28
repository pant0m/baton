ALTER TABLE workflow_steps ADD COLUMN requires_review boolean NOT NULL DEFAULT false;
ALTER TABLE workflow_steps ADD CHECK (NOT requires_review OR (handler_type = 'member' AND handler_id IS NOT NULL));
ALTER TABLE issues ADD COLUMN acceptance_criteria text NOT NULL DEFAULT '';
ALTER TABLE comments ADD COLUMN source_run_id uuid;
ALTER TABLE runs ADD COLUMN first_delivery_at timestamptz;
CREATE INDEX comments_run_deliveries_idx ON comments (workspace_id, issue_id, source_run_id, created_at DESC)
    WHERE source_run_id IS NOT NULL AND deleted_at IS NULL;

CREATE TABLE issue_reviews (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(), workspace_id uuid NOT NULL, issue_id uuid NOT NULL,
    workflow_id uuid NOT NULL, status_key text NOT NULL, round_no integer NOT NULL CHECK (round_no > 0),
    reviewer_id uuid NOT NULL, submitted_by_type text NOT NULL, submitted_by_id uuid NOT NULL,
    return_to_type text NOT NULL, return_to_id uuid NOT NULL,
    step_criteria text NOT NULL, issue_criteria text NOT NULL, delivery text NOT NULL,
    source_comment_id uuid, comment_revision integer, source_run_id uuid,
    next_status_key text NOT NULL, back_status_key text, submitted_at timestamptz NOT NULL,
    state text NOT NULL DEFAULT 'pending' CHECK (state IN ('pending', 'approved', 'returned', 'cancelled')),
    decision_by uuid, decision_reason text NOT NULL DEFAULT '', decided_at timestamptz, invalidated_at timestamptz,
    UNIQUE (workspace_id, issue_id, round_no),
    CHECK ((state = 'pending') = (decided_at IS NULL))
);
CREATE UNIQUE INDEX issue_reviews_pending_issue ON issue_reviews (workspace_id, issue_id) WHERE state = 'pending';
CREATE INDEX issue_reviews_reviewer_queue ON issue_reviews (workspace_id, reviewer_id, submitted_at, id) WHERE state = 'pending';
