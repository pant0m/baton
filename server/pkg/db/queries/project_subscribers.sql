-- name: AddProjectSubscriber :exec
INSERT INTO project_subscribers (workspace_id, project_id, user_id, created_at)
VALUES (@workspace_id, @project_id, @user_id, @created_at)
ON CONFLICT (workspace_id, project_id, user_id) DO NOTHING;

-- name: RemoveProjectSubscriber :exec
DELETE FROM project_subscribers
WHERE workspace_id = @workspace_id AND project_id = @project_id AND user_id = @user_id;

-- name: GetProjectSubscription :one
SELECT
    EXISTS (
        SELECT 1 FROM project_subscribers s
        WHERE s.workspace_id = @workspace_id AND s.project_id = @project_id AND s.user_id = @user_id
    )::boolean AS subscribed,
    (SELECT count(*) FROM project_subscribers s
     JOIN members m ON m.workspace_id = s.workspace_id AND m.user_id = s.user_id
     JOIN projects p ON p.workspace_id = s.workspace_id AND p.id = s.project_id
     WHERE s.workspace_id = @workspace_id AND s.project_id = @project_id
         AND (
             (m.role <> 'guest' AND (m.role = 'owner'
                 OR p.visibility = 'workspace'
                 OR (p.creator_type = 'member' AND p.creator_id = s.user_id)
                 OR COALESCE(p.lead_type = 'member' AND p.lead_id = s.user_id, FALSE)))
             OR EXISTS (
                 SELECT 1 FROM project_members pm
                 WHERE pm.workspace_id = s.workspace_id AND pm.project_id = s.project_id AND pm.user_id = s.user_id
             )
         ))::bigint AS subscriber_count;

-- name: ListVisibleProjectSubscribers :many
SELECT s.user_id
FROM project_subscribers s
JOIN members m ON m.workspace_id = s.workspace_id AND m.user_id = s.user_id
JOIN projects p ON p.workspace_id = s.workspace_id AND p.id = s.project_id
WHERE s.workspace_id = @workspace_id AND s.project_id = @project_id
    AND (
        (m.role <> 'guest' AND (m.role = 'owner'
            OR p.visibility = 'workspace'
            OR (p.creator_type = 'member' AND p.creator_id = s.user_id)
            OR COALESCE(p.lead_type = 'member' AND p.lead_id = s.user_id, FALSE)))
        OR EXISTS (
            SELECT 1 FROM project_members pm
            WHERE pm.workspace_id = s.workspace_id AND pm.project_id = s.project_id AND pm.user_id = s.user_id
        )
    )
ORDER BY s.user_id;

-- name: DeleteProjectSubscribersByProject :exec
DELETE FROM project_subscribers WHERE workspace_id = @workspace_id AND project_id = @project_id;

-- name: DeleteProjectSubscribersByUser :exec
DELETE FROM project_subscribers WHERE workspace_id = @workspace_id AND user_id = @user_id;

-- name: InsertProjectActivity :exec
INSERT INTO project_activities (workspace_id, project_id, actor_type, actor_id, action, details, created_at)
VALUES (@workspace_id, @project_id, @actor_type, @actor_id, @action, @details, @created_at);

-- name: ListProjectActivityEntries :many
SELECT * FROM project_activities
WHERE workspace_id = @workspace_id AND project_id = @project_id
ORDER BY created_at DESC, id DESC
LIMIT @page_size;

-- name: DeleteProjectActivitiesByProject :exec
DELETE FROM project_activities WHERE workspace_id = @workspace_id AND project_id = @project_id;
