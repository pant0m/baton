-- name: UpsertRunDiff :one
INSERT INTO run_diffs (
    run_id, workspace_id, issue_id, base_sha, head_sha, branch_name,
    files_json, patch_text, truncated, secret_redacted,
    total_additions, total_deletions, created_at
) VALUES (
    @run_id, @workspace_id, @issue_id, @base_sha, @head_sha, @branch_name,
    @files_json, @patch_text, @truncated, @secret_redacted,
    @total_additions, @total_deletions, @created_at
)
ON CONFLICT (run_id) DO UPDATE SET
    base_sha = EXCLUDED.base_sha,
    head_sha = EXCLUDED.head_sha,
    branch_name = EXCLUDED.branch_name,
    files_json = EXCLUDED.files_json,
    patch_text = EXCLUDED.patch_text,
    truncated = EXCLUDED.truncated,
    secret_redacted = EXCLUDED.secret_redacted,
    total_additions = EXCLUDED.total_additions,
    total_deletions = EXCLUDED.total_deletions,
    created_at = EXCLUDED.created_at
WHERE run_diffs.workspace_id = EXCLUDED.workspace_id
RETURNING *;

-- name: GetRunDiff :one
SELECT * FROM run_diffs
WHERE workspace_id = $1 AND run_id = $2;

-- name: GetLatestIssueRunDiff :one
SELECT * FROM run_diffs
WHERE workspace_id = $1 AND issue_id = $2
ORDER BY created_at DESC, run_id DESC
LIMIT 1;

-- name: DeleteIssueRunDiffs :exec
DELETE FROM run_diffs
WHERE workspace_id = $1 AND issue_id = $2;
