-- name: UpsertRunDiff :one
INSERT INTO run_diffs (
    cumulative, machine_id, directory, target_branch, run_id, workspace_id, issue_id, base_sha, head_sha, branch_name,
    files_json, patch_text, truncated, secret_redacted,
    total_additions, total_deletions, created_at
) VALUES (
    @cumulative, @machine_id, @directory, @target_branch, @run_id, @workspace_id, @issue_id, @base_sha, @head_sha, @branch_name,
    @files_json, @patch_text, @truncated, @secret_redacted,
    @total_additions, @total_deletions, @created_at
)
ON CONFLICT (run_id,cumulative) DO UPDATE SET
    base_sha = EXCLUDED.base_sha,
    head_sha = EXCLUDED.head_sha,
    branch_name = EXCLUDED.branch_name,
    files_json = EXCLUDED.files_json,
    patch_text = EXCLUDED.patch_text,
    truncated = EXCLUDED.truncated,
    secret_redacted = EXCLUDED.secret_redacted,
    total_additions = EXCLUDED.total_additions,
    total_deletions = EXCLUDED.total_deletions
WHERE run_diffs.workspace_id = EXCLUDED.workspace_id
RETURNING *;

-- name: GetRunDiff :one
SELECT * FROM run_diffs
WHERE workspace_id = $1 AND run_id = $2 AND cumulative = @cumulative;

-- name: ListRunDiffStatsByRunIDs :many
SELECT
    run_id,
    total_additions,
    total_deletions,
    COALESCE(CASE WHEN jsonb_typeof(files_json) = 'array' THEN jsonb_array_length(files_json) ELSE 0 END, 0)::int AS file_count
FROM run_diffs
WHERE workspace_id = @workspace_id AND run_id = ANY(@run_ids::uuid[]) AND NOT cumulative;

-- name: GetPreviousReviewCumulativeDiff :one
SELECT d.* FROM issue_reviews r
JOIN run_diffs d ON d.workspace_id = r.workspace_id AND d.issue_id = r.issue_id
    AND d.run_id = r.source_run_id AND d.cumulative
WHERE r.workspace_id = @workspace_id AND r.issue_id = @issue_id AND r.round_no = @round_no;

-- name: GetLatestIssueRunDiffAtOrBefore :one
SELECT * FROM run_diffs
WHERE workspace_id = $1 AND issue_id = $2 AND NOT cumulative AND created_at <= $3
ORDER BY created_at DESC, run_id DESC
LIMIT 1;

-- name: DeleteIssueRunDiffs :exec
DELETE FROM run_diffs
WHERE workspace_id = $1 AND issue_id = $2;
