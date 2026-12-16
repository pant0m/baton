-- name: MemberDepartureImpact :one
WITH owned_runtimes AS (
    SELECT id FROM runtimes WHERE workspace_id = @workspace_id AND owner_user_id = @user_id
)
SELECT
    (SELECT count(*) FROM autopilots WHERE workspace_id = m.workspace_id AND created_by = m.user_id AND enabled)::int AS autopilots,
    (SELECT count(DISTINCT w.id) FROM workflows w JOIN workflow_steps s ON s.workspace_id = w.workspace_id AND s.workflow_id = w.id
        WHERE w.workspace_id = m.workspace_id AND w.deleted_at IS NULL AND s.handler_type = 'member' AND s.handler_id = m.user_id)::int AS workflows,
    (SELECT count(*) FROM issue_reviews WHERE workspace_id = m.workspace_id AND reviewer_id = m.user_id AND state = 'pending')::int AS pending_reviews,
    (SELECT count(*) FROM squad_members WHERE workspace_id = m.workspace_id AND member_type = 'member' AND member_id = m.user_id)::int AS squads,
    (SELECT count(*) FROM agents WHERE workspace_id = m.workspace_id AND created_by = m.user_id AND visibility = 'private' AND archived_at IS NULL)::int AS private_agents,
    (SELECT count(*) FROM owned_runtimes)::int AS runtimes,
    (SELECT count(*) FROM agents a WHERE a.workspace_id = m.workspace_id AND a.archived_at IS NULL
        AND NOT (a.visibility = 'private' AND a.created_by = m.user_id)
        AND agent_visible_to(a.workspace_id, a.id, a.visibility, a.created_by, @viewer_id::uuid) AND
        (a.runtime_id IN (SELECT id FROM owned_runtimes) OR EXISTS (
            SELECT 1 FROM jsonb_array_elements(a.fallback_routes) route JOIN owned_runtimes rt ON rt.id::text = route->>'runtime_id'
        )))::int AS workspace_agents,
    (SELECT count(*) FROM issue_views WHERE workspace_id = m.workspace_id AND owner_id = m.user_id AND NOT shared)::int AS private_views,
    (SELECT count(*) FROM issue_views WHERE workspace_id = m.workspace_id AND owner_id = m.user_id AND shared)::int AS shared_views,
    (SELECT count(*) FROM quick_actions WHERE workspace_id = m.workspace_id AND created_by = m.user_id AND visibility = 'private')::int AS private_quick_actions,
    (SELECT count(*) FROM mcp_personal_connections WHERE workspace_id = m.workspace_id AND user_id = m.user_id)::int AS app_connections,
    (SELECT count(*) FROM runs r
        LEFT JOIN agents a ON a.workspace_id = r.workspace_id AND a.id = r.agent_id
        LEFT JOIN runtimes rt ON rt.workspace_id = r.workspace_id AND rt.id = r.runtime_id
        WHERE r.workspace_id = m.workspace_id AND r.status IN ('queued', 'claimed', 'running')
          AND ((r.triggered_by_type = 'member' AND r.triggered_by_id = m.user_id)
            OR (r.origin_user_id = m.user_id AND a.visibility = 'members')
            OR (a.visibility = 'private' AND a.created_by = m.user_id AND a.archived_at IS NULL)
            OR (r.status = 'queued' AND (r.runtime_id IN (SELECT id FROM owned_runtimes)
                OR (a.runtime_id IN (SELECT id FROM owned_runtimes)
                    AND NOT (a.visibility = 'private' AND a.created_by = m.user_id)
                    AND (r.route_index = 0 OR rt.id IS NULL OR rt.last_heartbeat_at < @online_since)))))
          AND (EXISTS (SELECT 1 FROM member_visible_issues v WHERE v.workspace_id = r.workspace_id
                AND v.issue_id = r.issue_id AND v.user_id = @viewer_id)
            OR EXISTS (SELECT 1 FROM chats c JOIN members viewer ON viewer.workspace_id = c.workspace_id
                AND viewer.user_id = @viewer_id AND viewer.role <> 'guest'
                WHERE c.workspace_id = r.workspace_id AND c.id = r.chat_id AND (
                    (c.doc_id IS NULL AND (c.visibility = 'workspace' OR c.owner_user_id = @viewer_id))
                    OR (c.doc_thread_id IS NOT NULL AND EXISTS (SELECT 1 FROM doc_readers dr
                        WHERE dr.workspace_id = c.workspace_id AND dr.doc_id = c.doc_id AND dr.user_id = @viewer_id))
                ))))::int AS cancelled_runs
FROM members m WHERE m.workspace_id = @workspace_id AND m.user_id = @user_id;

-- name: DeleteDepartureIssueSubscriptions :exec
DELETE FROM issue_subscribers WHERE workspace_id = ANY(@workspace_ids::uuid[]) AND user_id = @user_id;

-- name: TransferDepartingWorkflowHandlers :many
WITH locked AS MATERIALIZED (
    SELECT w.workspace_id, w.id FROM workflows w
    WHERE w.workspace_id = ANY(@workspace_ids::uuid[]) AND w.deleted_at IS NULL AND EXISTS (
        SELECT 1 FROM workflow_steps s WHERE s.workspace_id = w.workspace_id AND s.workflow_id = w.id
            AND s.handler_type = 'member' AND s.handler_id = @departed
    ) ORDER BY w.id FOR UPDATE
), transferred AS (
    UPDATE workflow_steps s SET handler_id = (SELECT m.user_id FROM members m
        WHERE m.workspace_id = s.workspace_id AND m.role = 'owner' ORDER BY m.created_at, m.user_id LIMIT 1)
    FROM locked w WHERE s.workspace_id = w.workspace_id AND s.workflow_id = w.id
        AND s.handler_type = 'member' AND s.handler_id = @departed
    RETURNING s.workspace_id, s.workflow_id
)
UPDATE workflows w SET updated_at = @updated_at
WHERE (w.workspace_id, w.id) IN (SELECT workspace_id, workflow_id FROM transferred)
RETURNING w.workspace_id, w.id;

-- name: MarkDepartingPrivateDocsPurgePending :many
WITH locked AS MATERIALIZED (
    SELECT d.workspace_id, d.id
    FROM docs d
    WHERE d.workspace_id = ANY(@workspace_ids::uuid[])
      AND d.visibility = 'private'
      AND d.created_by_type = 'member'
      AND d.created_by_id = @user_id
      AND d.purge_pending_at IS NULL
    ORDER BY d.id
    FOR UPDATE
)
UPDATE docs d
SET purge_pending_at = @now,
    updated_at = @now
FROM locked l
WHERE d.workspace_id = l.workspace_id
  AND d.id = l.id
RETURNING d.workspace_id, d.id;

-- name: SettleDepartingIssueOwnersAndReviewers :many
WITH locked AS MATERIALIZED (
    SELECT i.workspace_id, i.id FROM issues i WHERE i.workspace_id = ANY(@workspace_ids::uuid[]) AND
        (i.owner_id = @departed OR EXISTS (SELECT 1 FROM issue_reviews r
            WHERE r.workspace_id = i.workspace_id AND r.issue_id = i.id AND r.reviewer_id = @departed AND r.state = 'pending'))
    ORDER BY i.id FOR UPDATE
), reassigned AS (
    UPDATE issue_reviews r SET reviewer_id = (SELECT m.user_id FROM members m
        JOIN member_visible_issues v ON v.workspace_id = m.workspace_id AND v.user_id = m.user_id AND v.issue_id = r.issue_id
        WHERE m.workspace_id = r.workspace_id AND m.role = 'owner' ORDER BY m.created_at, m.user_id LIMIT 1),
        processing_id = NULL, processing_until = NULL
    FROM locked i WHERE r.workspace_id = i.workspace_id AND r.issue_id = i.id AND r.reviewer_id = @departed AND r.state = 'pending'
    RETURNING r.workspace_id, r.issue_id, r.reviewer_id
)
UPDATE issues i SET owner_id = NULLIF(i.owner_id, @departed),
    assignee_type = CASE WHEN r.reviewer_id IS NULL THEN i.assignee_type ELSE 'member' END,
    assignee_id = COALESCE(r.reviewer_id, i.assignee_id), updated_at = @updated_at
FROM locked l LEFT JOIN reassigned r ON r.workspace_id = l.workspace_id AND r.issue_id = l.id
WHERE i.workspace_id = l.workspace_id AND i.id = l.id
RETURNING i.workspace_id, i.id;

-- name: FenceDepartingRuntimes :many
WITH locked AS MATERIALIZED (
    SELECT r.workspace_id, r.id FROM runtimes r WHERE r.workspace_id = ANY(@workspace_ids::uuid[]) AND r.owner_user_id = @user_id
    ORDER BY r.id FOR UPDATE
)
UPDATE runtimes r SET last_heartbeat_at = TIMESTAMPTZ 'epoch', generation = r.generation + 1, updated_at = @updated_at
FROM locked l WHERE r.workspace_id = l.workspace_id AND r.id = l.id RETURNING r.workspace_id, r.id;

-- name: RemoveDepartingSquadMembers :many
WITH locked AS MATERIALIZED (
    SELECT s.workspace_id, s.id FROM squads s WHERE s.workspace_id = ANY(@workspace_ids::uuid[]) AND EXISTS (
        SELECT 1 FROM squad_members sm WHERE sm.workspace_id = s.workspace_id AND sm.squad_id = s.id
            AND sm.member_type = 'member' AND sm.member_id = @user_id)
    ORDER BY s.id FOR UPDATE
), removed AS (
    DELETE FROM squad_members sm USING locked l WHERE sm.workspace_id = l.workspace_id AND sm.squad_id = l.id
        AND sm.member_type = 'member' AND sm.member_id = @user_id RETURNING sm.workspace_id, sm.squad_id
)
UPDATE squads s SET updated_at = @updated_at FROM removed r WHERE s.workspace_id = r.workspace_id AND s.id = r.squad_id
RETURNING s.workspace_id, s.id;

-- name: SettleDepartureAgents :many
WITH locked AS MATERIALIZED (
    SELECT a.workspace_id, a.id, (a.visibility = 'private' AND a.created_by = @user_id AND a.archived_at IS NULL)::boolean AS archive,
        COALESCE(a.runtime_id = ANY(@runtime_ids::uuid[]), false)::boolean AS unbind
    FROM agents a WHERE a.workspace_id = ANY(@workspace_ids::uuid[]) AND (
        (a.visibility = 'private' AND a.created_by = @user_id AND a.archived_at IS NULL)
        OR (NOT (a.visibility = 'private' AND a.created_by = @user_id) AND (a.runtime_id = ANY(@runtime_ids::uuid[]) OR EXISTS (
            SELECT 1 FROM jsonb_array_elements(a.fallback_routes) route WHERE route->>'runtime_id' IN (SELECT id::text FROM unnest(@runtime_ids::uuid[]) id)
        )))
    ) ORDER BY a.id FOR UPDATE
)
UPDATE agents a SET archived_at = CASE WHEN l.archive THEN @updated_at::timestamptz ELSE a.archived_at END,
    runtime_id = CASE WHEN l.unbind AND NOT l.archive THEN NULL ELSE a.runtime_id END,
    fallback_routes = CASE WHEN l.archive THEN a.fallback_routes ELSE COALESCE((
        SELECT jsonb_agg(f.route ORDER BY f.position) FROM jsonb_array_elements(a.fallback_routes) WITH ORDINALITY f(route, position)
        WHERE NOT COALESCE(f.route->>'runtime_id' IN (SELECT id::text FROM unnest(@runtime_ids::uuid[]) id), false)
    ), '[]'::jsonb) END, updated_at = @updated_at
FROM locked l WHERE a.workspace_id = l.workspace_id AND a.id = l.id
RETURNING a.workspace_id, a.id, a.visibility, a.created_by, l.archive, l.unbind;

-- name: LockDepartureRuns :many
SELECT r.* FROM runs r WHERE r.workspace_id = ANY(@workspace_ids::uuid[]) AND r.status IN ('queued','claimed','running') AND (
    (r.triggered_by_type = 'member' AND r.triggered_by_id = @user_id)
    OR (r.origin_user_id = @user_id AND EXISTS (
        SELECT 1 FROM agents a WHERE a.workspace_id = r.workspace_id AND a.id = r.agent_id AND a.visibility = 'members'
    ))
    OR r.agent_id = ANY(@archived_agents::uuid[])
    OR (r.chat_id IS NOT NULL AND EXISTS (
        SELECT 1 FROM chats c
        JOIN docs d ON d.workspace_id = c.workspace_id AND d.id = c.doc_id
        WHERE c.workspace_id = r.workspace_id
          AND c.id = r.chat_id
          AND d.purge_pending_at IS NOT NULL
    ))
    OR (r.status = 'queued' AND (r.runtime_id = ANY(@runtime_ids::uuid[]) OR
        (r.agent_id = ANY(@unbound_agents::uuid[]) AND (r.route_index = 0 OR NOT EXISTS (
            SELECT 1 FROM runtimes rt WHERE rt.workspace_id = r.workspace_id AND rt.id = r.runtime_id AND rt.last_heartbeat_at >= @online_since
        )))))
) ORDER BY r.id FOR UPDATE OF r;

-- name: FailDepartureRunInputs :many
WITH locked AS MATERIALIZED (
    SELECT i.workspace_id, i.id, r.failure_message FROM run_inputs i JOIN runs r ON r.workspace_id = i.workspace_id AND r.id = i.run_id
    WHERE i.workspace_id = ANY(@workspace_ids::uuid[]) AND i.run_id = ANY(@run_ids::uuid[]) AND i.status = 'pending'
    ORDER BY i.id FOR UPDATE OF i
)
UPDATE run_inputs i SET status = 'failed', failure_reason = l.failure_message, updated_at = @updated_at
FROM locked l WHERE i.workspace_id = l.workspace_id AND i.id = l.id RETURNING i.*;

-- name: CancelDepartureWakeups :many
WITH locked AS MATERIALIZED (
    SELECT w.workspace_id, w.id FROM wakeups w WHERE w.workspace_id = ANY(@workspace_ids::uuid[]) AND w.status = 'pending'
        AND ((w.created_by_type = 'member' AND w.created_by_id = @user_id) OR w.agent_id = ANY(@archived_agents::uuid[]))
    ORDER BY w.id FOR UPDATE
)
UPDATE wakeups w SET status = 'cancelled', updated_at = @updated_at,
    failure_reason = CASE WHEN w.agent_id = ANY(@archived_agents::uuid[]) THEN 'agent archived' ELSE 'trigger_member_removed' END
FROM locked l WHERE w.workspace_id = l.workspace_id AND w.id = l.id RETURNING w.*;
