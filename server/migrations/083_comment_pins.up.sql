ALTER TABLE comments
ADD COLUMN pinned_at timestamptz,
ADD COLUMN pinned_by_type text,
ADD COLUMN pinned_by_id uuid,
ADD CONSTRAINT comments_pin_check CHECK (
    (pinned_at IS NULL AND pinned_by_type IS NULL AND pinned_by_id IS NULL)
    OR (pinned_at IS NOT NULL AND pinned_by_type IN ('member', 'agent') AND pinned_by_id IS NOT NULL)
);

CREATE INDEX comments_issue_pins_idx ON comments (workspace_id, issue_id, pinned_at) WHERE pinned_at IS NOT NULL;
