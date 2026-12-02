-- name: CreateReviewLineComment :one
INSERT INTO review_line_comments (
    workspace_id, issue_id, review_id, run_id, file_path, line_side,
    line_number, end_line_number, code_snippet, body,
    author_type, author_id, created_at
) VALUES (
    @workspace_id, @issue_id, @review_id, @run_id, @file_path, @line_side,
    @line_number, @end_line_number, @code_snippet, @body,
    @author_type, @author_id, @created_at
)
RETURNING *;

-- name: GetReviewLineComment :one
SELECT * FROM review_line_comments
WHERE workspace_id = $1 AND issue_id = $2 AND review_id = $3 AND id = $4;

-- name: ListReviewLineComments :many
SELECT * FROM review_line_comments
WHERE workspace_id = $1 AND review_id = $2
ORDER BY file_path ASC, line_number ASC, created_at ASC, id ASC;

-- name: DeleteReviewLineComment :execrows
DELETE FROM review_line_comments
WHERE workspace_id = $1 AND issue_id = $2 AND review_id = $3 AND id = $4;

-- name: DeleteIssueReviewLineComments :exec
DELETE FROM review_line_comments
WHERE workspace_id = $1 AND issue_id = $2;

-- name: ListReviewLineCommentsForRounds :many
SELECT * FROM review_line_comments
WHERE workspace_id = @workspace_id AND review_id = ANY(@ids::uuid[])
ORDER BY review_id, file_path, line_number, created_at, id;
