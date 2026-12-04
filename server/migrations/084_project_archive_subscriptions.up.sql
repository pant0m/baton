ALTER TABLE projects
ADD COLUMN archived_at timestamptz,
ADD COLUMN archived_by uuid,
ADD CONSTRAINT projects_archived_by_check CHECK (archived_at IS NOT NULL OR archived_by IS NULL);

CREATE TABLE project_subscribers (
    workspace_id uuid NOT NULL,
    project_id uuid NOT NULL,
    user_id uuid NOT NULL,
    created_at timestamptz NOT NULL,
    PRIMARY KEY (workspace_id, project_id, user_id)
);

CREATE INDEX project_subscribers_user_idx ON project_subscribers (workspace_id, user_id);

CREATE TABLE project_activities (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    public_id uuid NOT NULL DEFAULT gen_random_uuid() UNIQUE,
    workspace_id uuid NOT NULL,
    project_id uuid NOT NULL,
    actor_type text NOT NULL CHECK (actor_type IN ('member', 'agent')),
    actor_id uuid NOT NULL,
    action text NOT NULL CHECK (action IN ('project_archived', 'project_restored')),
    details jsonb NOT NULL DEFAULT '{}'::jsonb,
    created_at timestamptz NOT NULL
);

CREATE INDEX project_activities_timeline_idx ON project_activities (workspace_id, project_id, created_at DESC, id DESC);

-- Project-level inbox items follow the recipient's current access to the project.
CREATE OR REPLACE VIEW visible_inbox_items AS
SELECT i.* FROM inbox_items i
WHERE (i.issue_id IS NULL OR EXISTS (
    SELECT 1 FROM member_visible_issues v
    WHERE v.workspace_id = i.workspace_id AND v.issue_id = i.issue_id AND v.user_id = i.user_id
))
AND (i.kind <> 'review_requested' OR EXISTS (
    SELECT 1 FROM issue_reviews r
    WHERE r.workspace_id = i.workspace_id AND r.issue_id = i.issue_id
        AND r.reviewer_id = i.user_id AND r.id::text = i.details->>'review_id'
))
AND (i.issue_id IS NOT NULL OR i.kind NOT IN ('project_status_changed', 'project_archived', 'project_restored') OR EXISTS (
    SELECT 1 FROM projects p
    JOIN members m ON m.workspace_id = p.workspace_id AND m.user_id = i.user_id
    WHERE p.workspace_id = i.workspace_id AND p.id::text = i.details->>'project_id'
        AND (m.role = 'owner' OR p.visibility = 'workspace'
            OR (p.creator_type = 'member' AND p.creator_id = m.user_id)
            OR (p.lead_type = 'member' AND p.lead_id = m.user_id)
            OR EXISTS (SELECT 1 FROM project_members pm
                       WHERE pm.workspace_id = p.workspace_id AND pm.project_id = p.id AND pm.user_id = m.user_id))
));
