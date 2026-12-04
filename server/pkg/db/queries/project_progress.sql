-- name: ListProjectProgressIssues :many
SELECT i.id, i.status_key, i.created_at
FROM issues i
WHERE i.workspace_id = @workspace_id AND i.project_id = @project_id::uuid
ORDER BY i.created_at ASC, i.id ASC;

-- name: ListProjectIssueStatusChangesSince :many
SELECT a.issue_id, a.details, a.created_at
FROM issue_activities a
WHERE a.workspace_id = @workspace_id
    AND a.issue_id = ANY(@issue_ids::uuid[])
    AND a.action = 'status_changed'
    AND a.created_at >= @since::timestamptz
ORDER BY a.created_at ASC, a.id ASC;
