-- name: ListIssueReviews :many
SELECT * FROM issue_reviews WHERE workspace_id = @workspace_id AND issue_id = @issue_id ORDER BY round_no DESC;

-- name: GetIssueReview :one
SELECT * FROM issue_reviews WHERE workspace_id = @workspace_id AND issue_id = @issue_id AND id = @id;

-- name: ListMyPendingReviews :many
SELECT r.id, r.issue_id, r.round_no, i.title, i.number, w.issue_prefix FROM issue_reviews r
JOIN issues i ON i.workspace_id = r.workspace_id AND i.id = r.issue_id
JOIN workspaces w ON w.id = r.workspace_id
WHERE r.workspace_id = @workspace_id AND r.reviewer_id = @reviewer_id AND r.state = 'pending'
ORDER BY r.submitted_at, r.id;

-- name: LatestReviewState :one
SELECT state, decision_reason FROM issue_reviews WHERE workspace_id = @workspace_id AND issue_id = @issue_id
ORDER BY round_no DESC LIMIT 1;

-- name: CreateIssueReview :one
INSERT INTO issue_reviews (workspace_id, issue_id, workflow_id, status_key, round_no, reviewer_id,
    submitted_by_type, submitted_by_id, return_to_type, return_to_id, step_criteria, issue_criteria,
    delivery, source_comment_id, comment_revision, source_run_id, next_status_key, back_status_key, submitted_at)
VALUES (@workspace_id, @issue_id, @workflow_id, @status_key,
    (SELECT COALESCE(max(r.round_no), 0) + 1 FROM issue_reviews r WHERE r.workspace_id = @workspace_id AND r.issue_id = @issue_id),
    @reviewer_id, @submitted_by_type, @submitted_by_id, @return_to_type, @return_to_id, @step_criteria, @issue_criteria,
    @delivery, @source_comment_id, @comment_revision, @source_run_id, @next_status_key, @back_status_key, @submitted_at)
RETURNING *;

-- name: DecideIssueReview :one
UPDATE issue_reviews SET state = @state, decision_by = @decision_by, decision_reason = @decision_reason, decided_at = @decided_at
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

-- name: ListOpenProjectReviewPlacements :many
SELECT i.id, i.project_id, i.status_key, i.number FROM issues i
JOIN issue_statuses s ON s.workspace_id = i.workspace_id AND s.key = i.status_key
WHERE i.workspace_id = @workspace_id AND i.project_id = ANY(@project_ids::uuid[]) AND s.category NOT IN ('done', 'closed')
ORDER BY i.number;

-- name: ListOpenProjectReviewRounds :many
SELECT r.* FROM issue_reviews r
WHERE r.workspace_id = @workspace_id AND EXISTS (
    SELECT 1 FROM issues i JOIN issue_statuses s ON s.workspace_id = i.workspace_id AND s.key = i.status_key
    WHERE i.id = r.issue_id AND i.workspace_id = r.workspace_id AND i.project_id = ANY(@project_ids::uuid[])
        AND s.category NOT IN ('done', 'closed')
) ORDER BY r.issue_id, r.round_no DESC;

-- name: ReassignIssueReview :execrows
UPDATE issue_reviews SET reviewer_id = @reviewer_id
WHERE workspace_id = @workspace_id AND issue_id = @issue_id AND id = @id AND state = 'pending';
