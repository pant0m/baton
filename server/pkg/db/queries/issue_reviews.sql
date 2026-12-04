-- name: ListIssueReviews :many
SELECT * FROM issue_reviews WHERE workspace_id = @workspace_id AND issue_id = @issue_id ORDER BY round_no DESC;

-- name: ListLatestIssueReview :many
SELECT * FROM issue_reviews WHERE workspace_id = @workspace_id AND issue_id = @issue_id ORDER BY round_no DESC LIMIT 1;

-- name: GetIssueReview :one
SELECT * FROM issue_reviews WHERE workspace_id = @workspace_id AND issue_id = @issue_id AND id = @id;

-- name: ListMyPendingReviews :many
SELECT r.id, r.issue_id, r.round_no, i.title, i.number, w.issue_prefix, r.submitted_by_type, r.submitted_by_id,
    COALESCE(jsonb_array_length(d.files_json),0)::int AS file_count,
    COALESCE(d.total_additions,0)::int AS additions, COALESCE(d.total_deletions,0)::int AS deletions
FROM issue_reviews r
LEFT JOIN LATERAL (SELECT files_json, total_additions, total_deletions FROM run_diffs
    WHERE workspace_id = r.workspace_id AND run_id = r.source_run_id AND (r.automatic OR NOT cumulative)
    ORDER BY cumulative DESC LIMIT 1) d ON true
JOIN issues i ON i.workspace_id = r.workspace_id AND i.id = r.issue_id
JOIN member_visible_issues v ON v.workspace_id = r.workspace_id AND v.issue_id = r.issue_id AND v.user_id = r.reviewer_id
JOIN workspaces w ON w.id = r.workspace_id AND w.deleted_at IS NULL
WHERE r.workspace_id = @workspace_id AND r.reviewer_id = @reviewer_id AND r.state = 'pending'
ORDER BY r.submitted_at, r.id;

-- name: LatestReviewState :one
SELECT id, state, decision_reason FROM issue_reviews WHERE workspace_id = @workspace_id AND issue_id = @issue_id
ORDER BY round_no DESC LIMIT 1;

-- name: CreateIssueReview :one
INSERT INTO issue_reviews (workspace_id, issue_id, workflow_id, status_key, round_no, reviewer_id,
    submitted_by_type, submitted_by_id, return_to_type, return_to_id, step_criteria, issue_criteria,
    delivery, source_comment_id, comment_revision, source_run_id, next_status_key, back_status_key, submitted_at, automatic)
VALUES (@workspace_id, @issue_id, @workflow_id, @status_key,
    (SELECT COALESCE(max(r.round_no), 0) + 1 FROM issue_reviews r WHERE r.workspace_id = @workspace_id AND r.issue_id = @issue_id),
    @reviewer_id, @submitted_by_type, @submitted_by_id, @return_to_type, @return_to_id, @step_criteria, @issue_criteria,
    @delivery, @source_comment_id, @comment_revision, @source_run_id, @next_status_key, @back_status_key, @submitted_at, @automatic)
RETURNING *;

-- name: DecideIssueReview :one
UPDATE issue_reviews SET processing_id = NULL, processing_until = NULL, return_to_type = @return_to_type, return_to_id = @return_to_id, state = @state, decision_by = @decision_by, decision_reason = @decision_reason, decided_at = @decided_at, frozen_deliverables = @frozen_deliverables
WHERE workspace_id = @workspace_id AND issue_id = @issue_id AND id = @id AND state = 'pending'
RETURNING *;

-- name: InvalidateReviewApprovals :exec
UPDATE issue_reviews SET invalidated_at = @invalidated_at WHERE workspace_id = @workspace_id AND issue_id = @issue_id
    AND status_key = ANY(@keys::text[]) AND state = 'approved' AND invalidated_at IS NULL;

-- name: DeleteIssueReviews :exec
DELETE FROM issue_reviews WHERE workspace_id = @workspace_id AND issue_id = @issue_id;

-- name: InvalidateReviewRounds :exec
UPDATE issue_reviews SET invalidated_at = @invalidated_at
WHERE workspace_id = @workspace_id AND id = ANY(@ids::uuid[]) AND state = 'approved' AND invalidated_at IS NULL;

-- name: LatestRunDelivery :one
SELECT * FROM comments WHERE workspace_id = @workspace_id AND issue_id = @issue_id
    AND source_run_id = @source_run_id AND deleted_at IS NULL AND NOT is_note
ORDER BY created_at DESC, id DESC LIMIT 1;

-- name: MarkRunDelivery :exec
UPDATE runs SET first_delivery_at = COALESCE(first_delivery_at, @received_at)
WHERE workspace_id = @workspace_id AND issue_id = @issue_id AND id = @id;

-- name: ListOpenWorkflowReviewPlacements :many
SELECT i.id, i.status_key, i.number, s.category FROM issues i
JOIN issue_statuses s ON s.workspace_id = i.workspace_id AND s.key = i.status_key
LEFT JOIN issue_types t ON t.workspace_id = i.workspace_id AND t.key = i.issue_type_key
LEFT JOIN workflows tw ON tw.workspace_id = t.workspace_id AND tw.id = t.workflow_id AND tw.deleted_at IS NULL
LEFT JOIN projects p ON p.workspace_id = i.workspace_id AND p.id = i.project_id
LEFT JOIN workflows w ON w.workspace_id = i.workspace_id AND w.id = sqlc.narg(governing_workflow_id)::uuid
WHERE i.workspace_id = @workspace_id
    AND (i.id = ANY(@issue_ids::uuid[]) OR (s.category NOT IN ('done', 'closed')
        AND ((t.workflow_id IS NULL AND i.project_id = ANY(@project_ids::uuid[]))
            OR COALESCE(tw.id, p.workflow_id) = w.id
            OR (tw.id IS NULL AND i.project_id IS NULL AND w.is_default))))
ORDER BY i.number;

-- name: ListWorkflowReviewRounds :many
SELECT * FROM issue_reviews
WHERE workspace_id = @workspace_id AND issue_id = ANY(@issue_ids::uuid[])
ORDER BY issue_id, round_no DESC;

-- name: ReassignIssueReview :execrows
UPDATE issue_reviews SET reviewer_id = @reviewer_id
WHERE workspace_id = @workspace_id AND issue_id = @issue_id AND id = @id AND state = 'pending';

-- name: ReplaceDepartedReviewers :many
WITH replacements AS (
    SELECT r.id, r.issue_id,
           COALESCE(o.user_id, c.user_id, (SELECT m.user_id FROM members m
               WHERE m.workspace_id = @workspace_id AND m.role = 'owner' ORDER BY m.created_at, m.user_id LIMIT 1)) AS replacement
    FROM issue_reviews r JOIN issues i ON i.workspace_id = r.workspace_id AND i.id = r.issue_id
    LEFT JOIN member_visible_issues o ON o.workspace_id = i.workspace_id AND o.issue_id = i.id AND o.user_id = i.owner_id
    LEFT JOIN member_visible_issues c ON c.workspace_id = i.workspace_id AND c.issue_id = i.id AND i.creator_type = 'member' AND c.user_id = i.creator_id
    WHERE r.workspace_id = @workspace_id AND r.automatic AND r.state = 'pending' AND r.reviewer_id = @departed
), reassigned AS (
    UPDATE issue_reviews r SET reviewer_id = x.replacement, processing_id = NULL, processing_until = NULL
    FROM replacements x WHERE r.workspace_id = @workspace_id AND r.id = x.id RETURNING r.issue_id, r.reviewer_id
)
UPDATE issues i SET assignee_type = 'member', assignee_id = r.reviewer_id, updated_at = @updated_at
FROM reassigned r WHERE i.workspace_id = @workspace_id AND i.id = r.issue_id RETURNING i.id;

-- name: SetReviewProcessing :exec
UPDATE issue_reviews SET processing_id = sqlc.narg(processing_id), processing_until = sqlc.narg(processing_until),
    waiting_for_merge = @waiting_for_merge
WHERE workspace_id = @workspace_id AND issue_id = @issue_id AND id = @id;

-- name: MemberCanOpenIssue :one
SELECT EXISTS (SELECT 1 FROM member_visible_issues
    WHERE workspace_id = @workspace_id AND issue_id = @issue_id AND user_id = @user_id);

-- name: ListReturnedReviewsForAgent :many
SELECT id, round_no, decision_reason FROM issue_reviews
WHERE workspace_id = @workspace_id AND issue_id = @issue_id AND state = 'returned'
    AND ((return_to_type = 'agent' AND return_to_id = @agent_id)
        OR (return_to_type = 'squad' AND return_to_id = sqlc.narg(squad_id)::uuid))
ORDER BY round_no;
