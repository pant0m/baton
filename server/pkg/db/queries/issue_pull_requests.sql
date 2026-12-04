-- name: ListIssuePullRequests :many
SELECT * FROM issue_pull_requests
WHERE workspace_id = $1 AND issue_id = $2
ORDER BY created_at DESC, id DESC;

-- name: GetIssuePullRequestByURL :one
SELECT * FROM issue_pull_requests
WHERE workspace_id = $1 AND issue_id = $2 AND url = $3;

-- name: UpsertIssuePullRequest :one
INSERT INTO issue_pull_requests (
    workspace_id, issue_id, provider, repo_full_name, number, title, url, head_branch,
    state, ci_status, additions, deletions, changed_files, link_source, merged_at, created_at, updated_at
)
SELECT w.id, @issue_id, @provider, @repo_full_name, @number, @title, @url, @head_branch,
    @state, @ci_status, @additions, @deletions, @changed_files, @link_source, @merged_at, @created_at, @created_at
FROM workspaces w WHERE w.id = @workspace_id AND w.deleted_at IS NULL
FOR SHARE OF w
ON CONFLICT (workspace_id, issue_id, url) DO UPDATE SET
    provider = EXCLUDED.provider,
    repo_full_name = CASE WHEN EXCLUDED.repo_full_name <> '' THEN EXCLUDED.repo_full_name ELSE issue_pull_requests.repo_full_name END,
    number = CASE WHEN EXCLUDED.number > 0 THEN EXCLUDED.number ELSE issue_pull_requests.number END,
    title = CASE WHEN EXCLUDED.title <> '' THEN EXCLUDED.title ELSE issue_pull_requests.title END,
    head_branch = CASE WHEN EXCLUDED.head_branch <> '' THEN EXCLUDED.head_branch ELSE issue_pull_requests.head_branch END,
    state = CASE WHEN issue_pull_requests.state = 'merged' OR EXCLUDED.link_source = 'ship' THEN issue_pull_requests.state ELSE EXCLUDED.state END,
    ci_status = CASE WHEN EXCLUDED.ci_status <> 'unknown' THEN EXCLUDED.ci_status ELSE issue_pull_requests.ci_status END,
    additions = CASE WHEN EXCLUDED.additions > 0 OR EXCLUDED.deletions > 0 OR EXCLUDED.changed_files > 0 THEN EXCLUDED.additions ELSE issue_pull_requests.additions END,
    deletions = CASE WHEN EXCLUDED.additions > 0 OR EXCLUDED.deletions > 0 OR EXCLUDED.changed_files > 0 THEN EXCLUDED.deletions ELSE issue_pull_requests.deletions END,
    changed_files = CASE WHEN EXCLUDED.additions > 0 OR EXCLUDED.deletions > 0 OR EXCLUDED.changed_files > 0 THEN EXCLUDED.changed_files ELSE issue_pull_requests.changed_files END,
    merged_at = COALESCE(EXCLUDED.merged_at, issue_pull_requests.merged_at),
    updated_at = EXCLUDED.updated_at
RETURNING *;

-- name: DeleteIssuePullRequest :execrows
DELETE FROM issue_pull_requests
WHERE workspace_id = $1 AND issue_id = $2 AND id = $3;

-- name: DeleteIssuePullRequestsByIssue :exec
DELETE FROM issue_pull_requests
WHERE workspace_id = $1 AND issue_id = $2;

-- name: MarkLinkedPullRequestReady :exec
UPDATE issue_pull_requests SET state = 'open', updated_at = @updated_at
WHERE workspace_id = @workspace_id AND issue_id = @issue_id AND id = @id AND state = 'draft';

-- name: ListIssuesLinkedToPullRequest :many
SELECT i.number FROM issue_pull_requests p JOIN issues i ON i.id = p.issue_id AND i.workspace_id = p.workspace_id
WHERE p.workspace_id = @workspace_id AND p.url = @url ORDER BY i.number;

-- name: ListIssuePullRequestSummaries :many
SELECT issue_id,
    count(*) AS pr_count,
    (ARRAY_AGG(state ORDER BY CASE state WHEN 'open' THEN 0 WHEN 'draft' THEN 1 WHEN 'merged' THEN 2 ELSE 3 END, updated_at DESC, id DESC))[1]::text AS pr_state
FROM issue_pull_requests
WHERE workspace_id = @workspace_id AND issue_id = ANY(@issue_ids::uuid[])
GROUP BY issue_id;
