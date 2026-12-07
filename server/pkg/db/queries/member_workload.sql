-- name: ListMemberWorkIssues :many
SELECT i.id, (w.issue_prefix || '-' || i.number)::text AS identifier, i.title
FROM issues i
JOIN member_visible_issues v ON v.workspace_id = i.workspace_id AND v.issue_id = i.id AND v.user_id = @viewer_id
JOIN issue_statuses st ON st.workspace_id = i.workspace_id AND st.key = i.status_key
JOIN workspaces w ON w.id = i.workspace_id
WHERE i.workspace_id = @workspace_id AND st.category IN ('backlog', 'started', 'unstarted')
    AND (i.owner_id = @user_id::uuid OR (i.assignee_type = 'member' AND i.assignee_id = @user_id::uuid))
ORDER BY (st.category = 'started') DESC, i.updated_at DESC, i.id;

-- name: ListWorkloadAgents :many
SELECT a.id, a.name, a.avatar,
    COALESCE(rt.last_heartbeat_at >= @online_since::timestamptz, false)::boolean AS online,
    (SELECT count(*) FROM runs r WHERE r.workspace_id = a.workspace_id AND r.agent_id = a.id
        AND r.status IN ('claimed', 'running')
        AND (r.issue_id IS NULL OR EXISTS (SELECT 1 FROM member_visible_issues v
            WHERE v.workspace_id = r.workspace_id AND v.issue_id = r.issue_id AND v.user_id = @viewer_id::uuid))) AS active_run_count
FROM agents a LEFT JOIN runtimes rt ON rt.workspace_id = a.workspace_id AND rt.id = a.runtime_id
WHERE a.workspace_id = @workspace_id AND a.archived_at IS NULL
    AND (a.created_by = sqlc.narg(creator_id)::uuid OR a.id = ANY(@agent_ids::uuid[]))
    AND agent_visible_to(a.workspace_id, a.id, a.visibility, a.created_by, @viewer_id::uuid)
ORDER BY lower(a.name), a.id;

-- name: ListSquadMemberWorkIssues :many
WITH candidates AS (
    SELECT sm.member_type, sm.member_id, i.id AS issue_id, false AS running
    FROM squad_members sm JOIN issues i ON i.workspace_id = sm.workspace_id
        AND i.assignee_type = sm.member_type AND i.assignee_id = sm.member_id
    WHERE sm.workspace_id = @workspace_id AND sm.squad_id = @squad_id
    UNION ALL
    SELECT sm.member_type, sm.member_id, r.issue_id AS issue_id, true AS running
    FROM squad_members sm JOIN runs r ON r.workspace_id = sm.workspace_id AND r.agent_id = sm.member_id
    WHERE sm.workspace_id = @workspace_id AND sm.squad_id = @squad_id AND sm.member_type = 'agent'
        AND r.status IN ('claimed', 'running') AND r.issue_id IS NOT NULL
), distinct_issues AS (
    SELECT member_type, member_id, issue_id, bool_or(running) AS running
    FROM candidates GROUP BY member_type, member_id, issue_id
), ranked AS (
    SELECT d.member_type, d.member_id, i.id, (w.issue_prefix || '-' || i.number)::text AS identifier, i.title,
        count(*) OVER (PARTITION BY d.member_type, d.member_id) AS issue_count,
        row_number() OVER (PARTITION BY d.member_type, d.member_id
            ORDER BY d.running DESC, (st.category = 'started') DESC, i.updated_at DESC, i.id) AS position
    FROM distinct_issues d JOIN issues i ON i.id = d.issue_id AND i.workspace_id = @workspace_id
    JOIN member_visible_issues v ON v.workspace_id = i.workspace_id AND v.issue_id = i.id AND v.user_id = @viewer_id
    JOIN issue_statuses st ON st.workspace_id = i.workspace_id AND st.key = i.status_key
    JOIN workspaces w ON w.id = i.workspace_id
    WHERE st.category IN ('started', 'unstarted') OR d.running
)
SELECT member_type, member_id, id, identifier, title, issue_count::bigint AS issue_count
FROM ranked WHERE position <= 3 ORDER BY member_type, member_id, position;
