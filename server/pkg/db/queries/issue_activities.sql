-- name: InsertIssueActivities :exec
WITH changes AS (
    SELECT entry->>'action' AS action, entry->'details' AS details, ordinal
    FROM jsonb_array_elements(@changes::jsonb) WITH ORDINALITY AS change(entry, ordinal)
), named_assignees AS (
    SELECT c.ordinal, c.details || jsonb_object_agg(side.field || '_name', person.name) AS details
    FROM changes c
    CROSS JOIN LATERAL (VALUES ('from', c.details->'from'), ('to', c.details->'to')) AS side(field, assignee)
    CROSS JOIN LATERAL (
        SELECT u.name FROM members m JOIN users u ON u.id = m.user_id
        WHERE side.assignee->>'type' = 'member' AND m.workspace_id = @workspace_id AND m.user_id = (side.assignee->>'id')::uuid
        UNION ALL
        SELECT a.name FROM agents a
        WHERE side.assignee->>'type' = 'agent' AND a.workspace_id = @workspace_id AND a.id = (side.assignee->>'id')::uuid
        UNION ALL
        SELECT s.name FROM squads s
        WHERE side.assignee->>'type' = 'squad' AND s.workspace_id = @workspace_id AND s.id = (side.assignee->>'id')::uuid
    ) person
    WHERE c.action = 'assignee_changed'
    GROUP BY c.ordinal, c.details
)
INSERT INTO issue_activities (workspace_id, issue_id, actor_type, actor_id, action, details, created_at, source_wakeup_id)
SELECT i.workspace_id, i.id, @actor_type, @actor_id, c.action, COALESCE(n.details, c.details), @created_at,
    (SELECT r.wakeup_id FROM runs r WHERE r.workspace_id = i.workspace_id AND r.id = sqlc.narg(source_run_id)::uuid)
FROM issues i
CROSS JOIN changes c
LEFT JOIN named_assignees n ON n.ordinal = c.ordinal
WHERE i.workspace_id = @workspace_id AND i.id = ANY(@issue_ids::uuid[])
ORDER BY i.id, c.ordinal;

-- name: RedactedAssigneeActivityDetails :many
SELECT activity.id, (activity.details - array_agg(side.field || '_name'))::jsonb AS details
FROM issue_activities activity
CROSS JOIN (VALUES ('from'), ('to')) AS side(field)
WHERE activity.workspace_id = @workspace_id AND activity.id = ANY(@ids::bigint[]) AND activity.action = 'assignee_changed'
    AND activity.details ? (side.field || '_name') AND activity.details->side.field->>'type' = 'agent'
    AND NOT EXISTS (
        SELECT 1 FROM agents a
        WHERE a.workspace_id = activity.workspace_id AND a.id = (activity.details->side.field->>'id')::uuid
            AND agent_visible_to(a.workspace_id, a.id, a.visibility, a.created_by, @viewer_id::uuid)
    )
GROUP BY activity.id;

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
