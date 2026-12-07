-- name: ListAgentWorkload :many
WITH visible_runs AS (
    SELECT r.agent_id, r.id, r.chat_id, r.status, r.created_at, r.failure_kind, r.failure_message, r.finished_at
    FROM runs r
    LEFT JOIN chats c ON c.workspace_id = r.workspace_id AND c.id = r.chat_id
    WHERE r.workspace_id = @workspace_id
        AND (
            (r.chat_id IS NULL AND (
                NOT @filter_viewer::boolean
                OR r.issue_id = sqlc.narg(always_visible_issue_id)::uuid
                OR (NOT EXISTS (SELECT 1 FROM issues i0 WHERE i0.workspace_id = r.workspace_id AND i0.id = r.issue_id)
                    AND NOT EXISTS (SELECT 1 FROM members gm WHERE gm.workspace_id = @workspace_id AND gm.user_id = @viewer_user_id::uuid AND gm.role = 'guest'))
                OR EXISTS (
                    SELECT 1 FROM issues i
                    LEFT JOIN projects p ON p.workspace_id = i.workspace_id AND p.id = i.project_id
                    WHERE i.workspace_id = r.workspace_id AND i.id = r.issue_id
                        AND (
                            (@always_visible_children::boolean AND i.parent_id = sqlc.narg(always_visible_issue_id)::uuid)
                            OR (NOT EXISTS (SELECT 1 FROM members gm WHERE gm.workspace_id = @workspace_id AND gm.user_id = @viewer_user_id::uuid AND gm.role = 'guest')
                                AND (i.project_id IS NULL
                                    OR p.visibility = 'workspace'
                                    OR (p.creator_type = 'member' AND p.creator_id = @viewer_user_id::uuid)
                                    OR COALESCE(p.lead_type = 'member' AND p.lead_id = @viewer_user_id::uuid, FALSE)))
                            OR (p.id IS NOT NULL AND EXISTS (
                                SELECT 1 FROM project_members pm
                                WHERE pm.workspace_id = p.workspace_id AND pm.project_id = p.id AND pm.user_id = @viewer_user_id::uuid
                            ))
                        )
                )
            ))
            OR (c.id IS NOT NULL AND (
                c.owner_user_id = sqlc.narg(chat_owner)::uuid
                OR (sqlc.narg(chat_owner)::uuid IS NOT NULL AND c.visibility = 'workspace')
            ))
        )
), workload AS (
    SELECT r.agent_id,
        count(*) FILTER (WHERE r.status = 'queued') AS queued,
        count(*) FILTER (WHERE r.status IN ('claimed', 'running')) AS running,
        count(*) AS run_count,
        max(r.created_at)::timestamptz AS last_active_at
    FROM visible_runs r
    GROUP BY r.agent_id
), latest AS (
    SELECT DISTINCT ON (r.agent_id) r.agent_id, r.id, r.chat_id, r.status, r.failure_kind, r.failure_message, r.finished_at
    FROM visible_runs r
    ORDER BY r.agent_id, r.created_at DESC, r.id DESC
), visible_runtimes AS (
    SELECT rt.workspace_id, rt.id, rt.machine_name, rt.custom_machine_name, rt.cli_kind
    FROM runtimes rt
    WHERE rt.workspace_id = @workspace_id AND (
        rt.sharing_mode = 'workspace' OR rt.owner_user_id = sqlc.narg(chat_owner)::uuid OR EXISTS (
            SELECT 1 FROM members m WHERE m.workspace_id = rt.workspace_id
                AND m.user_id = sqlc.narg(chat_owner)::uuid AND m.role IN ('owner', 'admin')
        ) OR (rt.sharing_mode = 'members' AND EXISTS (
            SELECT 1 FROM runtime_shared_members m WHERE m.workspace_id = rt.workspace_id
                AND m.runtime_id = rt.id AND m.user_id = sqlc.narg(chat_owner)::uuid
        ))
    )
)
SELECT a.id AS agent_id,
    COALESCE(rt.last_heartbeat_at >= sqlc.arg(online_since)::timestamptz, false)::boolean AS online,
    COALESCE(w.queued, 0)::bigint AS queued,
    COALESCE(w.running, 0)::bigint AS running,
    COALESCE(w.run_count, 0)::bigint AS run_count,
    w.last_active_at,
    COALESCE(NULLIF(vr.custom_machine_name, ''), vr.machine_name, '')::text AS machine_name,
    COALESCE(vr.cli_kind, '')::text AS cli_kind,
    a.model AS configured_model,
    l.id AS last_run_id,
    l.chat_id AS last_run_chat_id,
    COALESCE(l.status, '')::text AS last_run_status,
    COALESCE(l.failure_kind, '')::text AS last_run_failure_kind,
    COALESCE(l.failure_message, '')::text AS last_run_failure_message,
    l.finished_at AS last_run_finished_at
FROM agents a
LEFT JOIN runtimes rt ON rt.workspace_id = a.workspace_id AND rt.id = a.runtime_id
LEFT JOIN visible_runtimes vr ON vr.workspace_id = a.workspace_id AND vr.id = a.runtime_id
LEFT JOIN workload w ON w.agent_id = a.id
LEFT JOIN latest l ON l.agent_id = a.id
WHERE a.workspace_id = @workspace_id
    AND agent_visible_to(a.workspace_id, a.id, a.visibility, a.created_by, sqlc.narg(chat_owner)::uuid)
ORDER BY a.id;

-- name: ListRunWaitReasons :many
SELECT r.id,
    (CASE
        WHEN r.status = 'queued' AND i.dependency_start_held THEN 'prerequisites'
        WHEN rt.id IS NULL OR rt.last_heartbeat_at < sqlc.arg(online_since)::timestamptz THEN 'runtime_offline'
        WHEN r.status = 'claimed' AND r.generation = rt.generation AND r.directory_wait_blocker_id IS NOT NULL THEN 'working_directory'
        WHEN r.status = 'queued' AND (SELECT count(*) FROM runs active WHERE active.workspace_id = r.workspace_id
            AND active.agent_id = r.agent_id AND active.status IN ('claimed', 'running')) >= a.max_concurrency THEN 'agent_at_capacity'
        WHEN r.status = 'queued' AND (SELECT count(*) FROM runs active WHERE active.workspace_id = r.workspace_id
            AND active.runtime_id = rt.id AND active.status IN ('claimed', 'running')) >= rt.max_concurrency THEN 'runtime_at_capacity'
        ELSE ''
    END)::text AS reason,
    COALESCE(blocker_issue.number, 0)::integer AS blocker_issue_number
FROM runs r
LEFT JOIN issues i ON i.workspace_id = r.workspace_id AND i.id = r.issue_id
LEFT JOIN agents a ON a.workspace_id = r.workspace_id AND a.id = r.agent_id
LEFT JOIN runtimes rt ON rt.workspace_id = r.workspace_id
    AND rt.id = CASE WHEN r.status = 'queued' THEN a.runtime_id ELSE r.runtime_id END
LEFT JOIN runs blocker ON blocker.workspace_id = r.workspace_id AND blocker.id = r.directory_wait_blocker_id
    AND blocker.status IN ('claimed', 'running')
LEFT JOIN issues blocker_issue ON blocker_issue.workspace_id = blocker.workspace_id AND blocker_issue.id = blocker.issue_id
WHERE r.workspace_id = @workspace_id AND r.id = ANY(sqlc.arg(ids)::uuid[])
    AND r.status IN ('queued', 'claimed');

-- name: SetRunDirectoryWait :one
UPDATE runs SET directory_wait_blocker_id = sqlc.narg(blocker_id), updated_at = @updated_at
WHERE workspace_id = @workspace_id AND id = @id
RETURNING *;

-- name: ClearSupersededDirectoryWaits :exec
WITH locked AS MATERIALIZED (
    SELECT r.id FROM runs r
    WHERE r.workspace_id = @workspace_id AND r.runtime_id = ANY(sqlc.arg(runtime_ids)::uuid[])
        AND r.generation < @generation AND r.directory_wait_blocker_id IS NOT NULL
    ORDER BY r.id FOR UPDATE
)
UPDATE runs r SET directory_wait_blocker_id = NULL
WHERE r.workspace_id = @workspace_id AND r.id IN (SELECT id FROM locked);
