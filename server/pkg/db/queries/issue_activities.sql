-- name: InsertIssueActivities :exec
INSERT INTO issue_activities (workspace_id, issue_id, actor_type, actor_id, action, details, created_at, source_wakeup_id)
SELECT i.workspace_id, i.id, @actor_type, @actor_id, change.entry->>'action', change.entry->'details', @created_at,
    (SELECT r.wakeup_id FROM runs r WHERE r.workspace_id = i.workspace_id AND r.id = sqlc.narg(source_run_id)::uuid)
FROM issues i
CROSS JOIN jsonb_array_elements(@changes::jsonb) WITH ORDINALITY AS change(entry, ordinal)
WHERE i.workspace_id = @workspace_id AND i.id = ANY(@issue_ids::uuid[])
ORDER BY i.id, change.ordinal;

-- name: ListIssueActivities :many
SELECT * FROM issue_activities
WHERE workspace_id = @workspace_id AND issue_id = @issue_id
ORDER BY created_at DESC, id DESC
LIMIT @page_size;

-- name: ListProjectIssueActivities :many
SELECT sqlc.embed(a), i.number AS issue_number, i.title AS issue_title
FROM issue_activities a
JOIN issues i ON i.workspace_id = a.workspace_id AND i.id = a.issue_id
WHERE a.workspace_id = @workspace_id AND i.project_id = @project_id::uuid
ORDER BY a.created_at DESC, a.id DESC
LIMIT @page_size;

-- name: DeleteIssueActivities :exec
DELETE FROM issue_activities WHERE workspace_id = @workspace_id AND issue_id = @issue_id;
-- name: RecordRunPendingSources :execrows
INSERT INTO issue_activities (workspace_id, issue_id, actor_type, actor_id, action, details, created_at)
SELECT @workspace_id, @issue_id, 'agent', @actor_id, 'sources_pending', @details::jsonb, @created_at
WHERE NOT EXISTS (
    SELECT 1 FROM issue_activities WHERE workspace_id = @workspace_id AND issue_id = @issue_id
    AND action = 'sources_pending' AND details->>'run_id' = (@details::jsonb)->>'run_id'
);
