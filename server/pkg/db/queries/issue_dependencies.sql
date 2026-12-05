-- name: ListIssueDependencyLinks :many
SELECT d.issue_id, d.blocker_id, i.number, i.title, i.status_key, s.category
FROM issue_dependencies d
JOIN issues i ON i.workspace_id = d.workspace_id
    AND i.id = CASE WHEN d.issue_id = @id THEN d.blocker_id ELSE d.issue_id END
JOIN issue_statuses s ON s.workspace_id = i.workspace_id AND s.key = i.status_key
WHERE d.workspace_id = @workspace_id AND (d.issue_id = @id OR d.blocker_id = @id)
ORDER BY i.number;

-- name: IssueDependencyCounts :many
SELECT d.issue_id, count(*) AS waiting_count, bool_or(s.category = 'closed')::boolean AS has_cancelled_blocker
FROM issue_dependencies d
JOIN issues b ON b.workspace_id = d.workspace_id AND b.id = d.blocker_id
JOIN issue_statuses s ON s.workspace_id = b.workspace_id AND s.key = b.status_key
WHERE d.workspace_id = @workspace_id AND d.issue_id = ANY(@issue_ids::uuid[]) AND s.category <> 'done'
GROUP BY d.issue_id;

-- name: CountIssueDependencies :one
SELECT count(*) FROM issue_dependencies WHERE workspace_id = @workspace_id AND issue_id = @issue_id;

-- name: WouldCreateIssueDependencyCycle :one
WITH RECURSIVE blockers(id) AS (
    SELECT @blocker_id::uuid
    UNION
    SELECT d.blocker_id FROM issue_dependencies d JOIN blockers b ON d.issue_id = b.id WHERE d.workspace_id = @workspace_id
)
SELECT EXISTS (SELECT 1 FROM blockers WHERE id = @issue_id::uuid);

-- name: InsertIssueDependency :execrows
INSERT INTO issue_dependencies (workspace_id, issue_id, blocker_id, created_by_type, created_by_id, created_at)
VALUES (@workspace_id, @issue_id, @blocker_id, @created_by_type, @created_by_id, @created_at)
ON CONFLICT (issue_id, blocker_id) DO NOTHING;

-- name: DeleteIssueDependency :execrows
DELETE FROM issue_dependencies WHERE workspace_id = @workspace_id AND issue_id = @issue_id AND blocker_id = @blocker_id;

-- name: DeleteIssueDependencyLinks :many
DELETE FROM issue_dependencies WHERE workspace_id = @workspace_id AND (issue_id = @id OR blocker_id = @id)
RETURNING issue_id, blocker_id;

-- name: ListIssueDependents :many
SELECT DISTINCT issue_id FROM issue_dependencies
WHERE workspace_id = @workspace_id AND blocker_id = ANY(@blocker_ids::uuid[])
ORDER BY issue_id;

-- name: SetIssueDependencyStartHeld :exec
UPDATE issues SET dependency_start_held = @held, dependency_start_user_id = sqlc.narg(user_id)::uuid
WHERE workspace_id = @workspace_id AND id = @id;

-- name: SetIssueStartDeferred :exec
UPDATE issues SET start_deferred = @deferred,
    dependency_start_held = dependency_start_held AND NOT @deferred,
    dependency_start_user_id = CASE WHEN @deferred THEN NULL ELSE dependency_start_user_id END
WHERE workspace_id = @workspace_id AND id = @id;

-- name: ListReadyHeldIssues :many
SELECT i.id
FROM issues i
JOIN issue_statuses s ON s.workspace_id = i.workspace_id AND s.key = i.status_key
WHERE i.workspace_id = @workspace_id AND i.dependency_start_held AND NOT i.start_deferred
    AND (NOT @filter_ids::boolean OR i.id = ANY(@ids::uuid[]))
    AND i.status_key <> 'backlog' AND s.category NOT IN ('backlog', 'done', 'closed')
    AND i.assignee_type IN ('agent', 'squad')
    AND NOT EXISTS (
        SELECT 1 FROM issue_dependencies d
        JOIN issues b ON b.workspace_id = d.workspace_id AND b.id = d.blocker_id
        JOIN issue_statuses bs ON bs.workspace_id = b.workspace_id AND bs.key = b.status_key
        WHERE d.workspace_id = i.workspace_id AND d.issue_id = i.id AND bs.category <> 'done'
    )
    AND NOT EXISTS (
        SELECT 1 FROM runs r WHERE r.workspace_id = i.workspace_id AND r.issue_id = i.id
            AND r.status IN ('queued', 'claimed', 'running')
    )
ORDER BY i.id;

-- name: ListDependenciesAmongIssues :many
SELECT d.issue_id, d.blocker_id, bs.category AS blocker_category
FROM issue_dependencies d
JOIN issues b ON b.workspace_id = d.workspace_id AND b.id = d.blocker_id
JOIN issue_statuses bs ON bs.workspace_id = b.workspace_id AND bs.key = b.status_key
WHERE d.workspace_id = @workspace_id
    AND d.issue_id = ANY(@issue_ids::uuid[])
    AND d.blocker_id = ANY(@issue_ids::uuid[])
ORDER BY d.blocker_id, d.issue_id;
