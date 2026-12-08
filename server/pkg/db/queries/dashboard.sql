-- name: DashboardSummaryRows :many
WITH matched AS MATERIALIZED (
    SELECT r.id, r.workspace_id, r.agent_id, r.status, r.created_at, r.started_at, r.finished_at, r.updated_at, r.failure_kind, r.failure_message
    FROM runs r
    LEFT JOIN issues i ON i.workspace_id = r.workspace_id AND i.id = r.issue_id
    LEFT JOIN chats c ON c.workspace_id = r.workspace_id AND c.id = r.chat_id
    WHERE r.workspace_id = @workspace_id
      AND r.created_at >= @since
      AND (sqlc.narg(project_id)::uuid IS NULL OR (r.issue_id IS NOT NULL AND i.project_id = sqlc.narg(project_id)::uuid))
      AND (
          (r.issue_id IS NOT NULL AND (
              NOT @filter_viewer::boolean
              OR (i.project_id IS NULL AND NOT @viewer_is_guest::boolean)
              OR EXISTS (
                  SELECT 1 FROM projects p
                  WHERE p.workspace_id = i.workspace_id AND p.id = i.project_id
                    AND (
                        (NOT @viewer_is_guest::boolean AND (p.visibility = 'workspace'
                        OR (p.creator_type = 'member' AND p.creator_id = @viewer_user_id::uuid)
                        OR COALESCE(p.lead_type = 'member' AND p.lead_id = @viewer_user_id::uuid, FALSE)))
                        OR EXISTS (
                            SELECT 1 FROM project_members pm
                            WHERE pm.workspace_id = p.workspace_id AND pm.project_id = p.id AND pm.user_id = @viewer_user_id::uuid
                        )
                    )
              )
          ))
          OR (r.chat_id IS NOT NULL AND sqlc.narg(project_id)::uuid IS NULL AND (
              NOT @filter_viewer::boolean
              OR c.visibility IN ('workspace', 'shared')
              OR c.owner_user_id = @viewer_user_id::uuid
          ))
      )
), usage_by_run AS MATERIALIZED (
    SELECT
        u.run_id,
        COALESCE(sum(u.input_tokens), 0)::bigint AS input_tokens,
        COALESCE(sum(u.output_tokens), 0)::bigint AS output_tokens,
        COALESCE(sum(u.total_tokens), 0)::bigint AS total_tokens,
        COALESCE(sum(
            CASE WHEN rmp.id IS NOT NULL THEN
                ((u.input_tokens::double precision * rmp.input_per_1m
                + u.output_tokens::double precision * rmp.output_per_1m
                + u.cache_read_tokens::double precision * rmp.cache_read_per_1m
                + u.cache_write_tokens::double precision * rmp.cache_write_per_1m) / 1000000.0)
            ELSE COALESCE(u.cost_usd, 0)
            END
        ), 0)::double precision AS cost_usd
    FROM run_usage u
    JOIN matched m ON m.workspace_id = u.workspace_id AND m.id = u.run_id
    LEFT JOIN runtime_model_pricing rmp
        ON rmp.workspace_id = u.workspace_id AND rmp.provider = u.provider AND rmp.model = u.model
    GROUP BY u.run_id
)
SELECT
    'totals'::text AS section,
    ''::text AS day,
    '00000000-0000-0000-0000-000000000000'::uuid AS agent_id,
    ''::text AS agent_name,
    ''::text AS agent_avatar,
    count(*)::bigint AS run_count,
    (count(*) FILTER (WHERE m.status = 'completed'))::bigint AS completed_runs,
    (count(*) FILTER (WHERE m.status = 'failed'))::bigint AS failed_runs,
    (count(*) FILTER (WHERE m.status = 'cancelled'))::bigint AS cancelled_runs,
    COALESCE(sum(CASE WHEN m.started_at IS NOT NULL AND m.finished_at IS NOT NULL
        THEN GREATEST(0, (EXTRACT(EPOCH FROM (m.finished_at - m.started_at)) * 1000))::bigint
        ELSE 0 END), 0)::bigint AS duration_ms,
    0::bigint AS duration_run_count,
    0::bigint AS input_tokens,
    0::bigint AS output_tokens,
    COALESCE(sum(u.total_tokens), 0)::bigint AS total_tokens,
    COALESCE(sum(u.cost_usd), 0)::double precision AS cost_usd,
    ''::text AS failure_kind,
    ''::text AS failure_message,
    to_timestamp(0)::timestamptz AS failed_at
FROM matched m
LEFT JOIN usage_by_run u ON u.run_id = m.id
UNION ALL
SELECT
    'daily'::text AS section,
    to_char(m.created_at AT TIME ZONE 'UTC', 'YYYY-MM-DD')::text AS day,
    '00000000-0000-0000-0000-000000000000'::uuid AS agent_id,
    ''::text AS agent_name,
    ''::text AS agent_avatar,
    count(*)::bigint AS run_count,
    (count(*) FILTER (WHERE m.status = 'completed'))::bigint AS completed_runs,
    (count(*) FILTER (WHERE m.status = 'failed'))::bigint AS failed_runs,
    0::bigint AS cancelled_runs,
    COALESCE(sum(CASE WHEN m.started_at IS NOT NULL AND m.finished_at IS NOT NULL
        THEN GREATEST(0, (EXTRACT(EPOCH FROM (m.finished_at - m.started_at)) * 1000))::bigint
        ELSE 0 END), 0)::bigint AS duration_ms,
    0::bigint AS duration_run_count,
    COALESCE(sum(u.input_tokens), 0)::bigint AS input_tokens,
    COALESCE(sum(u.output_tokens), 0)::bigint AS output_tokens,
    COALESCE(sum(u.total_tokens), 0)::bigint AS total_tokens,
    COALESCE(sum(u.cost_usd), 0)::double precision AS cost_usd,
    ''::text AS failure_kind,
    ''::text AS failure_message,
    to_timestamp(0)::timestamptz AS failed_at
FROM matched m
LEFT JOIN usage_by_run u ON u.run_id = m.id
GROUP BY to_char(m.created_at AT TIME ZONE 'UTC', 'YYYY-MM-DD')
UNION ALL
SELECT
    'leaderboard'::text AS section,
    ''::text AS day,
    m.agent_id::uuid AS agent_id,
    COALESCE(a.name, '')::text AS agent_name,
    COALESCE(a.avatar, '')::text AS agent_avatar,
    count(*)::bigint AS run_count,
    (count(*) FILTER (WHERE m.status = 'completed'))::bigint AS completed_runs,
    (count(*) FILTER (WHERE m.status = 'failed'))::bigint AS failed_runs,
    0::bigint AS cancelled_runs,
    COALESCE(sum(CASE WHEN m.started_at IS NOT NULL AND m.finished_at IS NOT NULL
        THEN GREATEST(0, (EXTRACT(EPOCH FROM (m.finished_at - m.started_at)) * 1000))::bigint
        ELSE 0 END), 0)::bigint AS duration_ms,
    (count(*) FILTER (WHERE m.started_at IS NOT NULL AND m.finished_at IS NOT NULL))::bigint AS duration_run_count,
    0::bigint AS input_tokens,
    0::bigint AS output_tokens,
    COALESCE(sum(u.total_tokens), 0)::bigint AS total_tokens,
    COALESCE(sum(u.cost_usd), 0)::double precision AS cost_usd,
    ''::text AS failure_kind,
    ''::text AS failure_message,
    to_timestamp(0)::timestamptz AS failed_at
FROM matched m
LEFT JOIN usage_by_run u ON u.run_id = m.id
LEFT JOIN agents a ON a.workspace_id = m.workspace_id AND a.id = m.agent_id
GROUP BY m.agent_id, a.name, a.avatar
UNION ALL
SELECT
    'failed'::text AS section,
    ''::text AS day,
    m.agent_id::uuid AS agent_id,
    COALESCE(a.name, '')::text AS agent_name,
    ''::text AS agent_avatar,
    count(*)::bigint AS run_count,
    0::bigint AS completed_runs,
    0::bigint AS failed_runs,
    0::bigint AS cancelled_runs,
    0::bigint AS duration_ms,
    0::bigint AS duration_run_count,
    0::bigint AS input_tokens,
    0::bigint AS output_tokens,
    0::bigint AS total_tokens,
    0::double precision AS cost_usd,
    m.failure_kind::text AS failure_kind,
    m.failure_message::text AS failure_message,
    max(COALESCE(m.finished_at, m.updated_at))::timestamptz AS failed_at
FROM matched m
LEFT JOIN agents a ON a.workspace_id = m.workspace_id AND a.id = m.agent_id
WHERE m.status = 'failed'
GROUP BY m.agent_id, a.name, m.failure_kind, m.failure_message;

-- name: RuntimeDailyMetrics :many
WITH matched AS (
    SELECT r.id, r.workspace_id, r.status, r.created_at
    FROM runs r
    WHERE r.workspace_id = @workspace_id
      AND r.runtime_id = ANY(@runtime_ids::uuid[])
      AND r.created_at >= @since
      AND (
          r.issue_id IS NULL
          OR NOT @filter_viewer::boolean
          OR (NOT EXISTS (SELECT 1 FROM issues i0 WHERE i0.workspace_id = r.workspace_id AND i0.id = r.issue_id)
              AND NOT EXISTS (SELECT 1 FROM members gm WHERE gm.workspace_id = @workspace_id AND gm.user_id = @viewer_user_id::uuid AND gm.role = 'guest'))
          OR EXISTS (
              SELECT 1 FROM issues i
              LEFT JOIN projects p ON p.workspace_id = i.workspace_id AND p.id = i.project_id
              WHERE i.workspace_id = r.workspace_id AND i.id = r.issue_id
                  AND (
                      (NOT EXISTS (SELECT 1 FROM members gm WHERE gm.workspace_id = @workspace_id AND gm.user_id = @viewer_user_id::uuid AND gm.role = 'guest')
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
      )
), usage_by_run AS (
    SELECT
        u.run_id,
        COALESCE(sum(u.total_tokens), 0)::bigint AS total_tokens,
        COALESCE(sum(
            CASE WHEN rmp.id IS NOT NULL THEN
                ((u.input_tokens::double precision * rmp.input_per_1m
                + u.output_tokens::double precision * rmp.output_per_1m
                + u.cache_read_tokens::double precision * rmp.cache_read_per_1m
                + u.cache_write_tokens::double precision * rmp.cache_write_per_1m) / 1000000.0)
            ELSE COALESCE(u.cost_usd, 0)
            END
        ), 0)::double precision AS cost_usd
    FROM run_usage u
    JOIN matched m ON m.workspace_id = u.workspace_id AND m.id = u.run_id
    LEFT JOIN runtime_model_pricing rmp
        ON rmp.workspace_id = u.workspace_id AND rmp.provider = u.provider AND rmp.model = u.model
    GROUP BY u.run_id
)
SELECT
    to_char(m.created_at AT TIME ZONE 'UTC', 'YYYY-MM-DD')::text AS day,
    count(*)::bigint AS run_count,
    (count(*) FILTER (WHERE m.status = 'completed'))::bigint AS completed_runs,
    (count(*) FILTER (WHERE m.status = 'failed'))::bigint AS failed_runs,
    COALESCE(sum(u.total_tokens), 0)::bigint AS total_tokens,
    COALESCE(sum(u.cost_usd), 0)::double precision AS cost_usd
FROM matched m
LEFT JOIN usage_by_run u ON u.run_id = m.id
GROUP BY day
ORDER BY day;

-- name: ListRuntimeRateLimitsByRuntimes :many
SELECT * FROM runtime_rate_limits
WHERE workspace_id = @workspace_id AND runtime_id = ANY(@runtime_ids::uuid[])
ORDER BY window_kind ASC, runtime_id ASC;

-- name: UpsertRuntimeRateLimit :one
INSERT INTO runtime_rate_limits (
    workspace_id, runtime_id, window_kind, utilization_pct, resets_at, detail, updated_at
) VALUES (
    @workspace_id, @runtime_id, @window_kind, @utilization_pct, sqlc.narg(resets_at), @detail, @updated_at
)
ON CONFLICT (runtime_id, window_kind) DO UPDATE SET
    utilization_pct = excluded.utilization_pct,
    resets_at = excluded.resets_at,
    detail = excluded.detail,
    updated_at = excluded.updated_at
RETURNING *;

-- name: DeleteRuntimeRateLimitsByRuntime :exec
DELETE FROM runtime_rate_limits
WHERE workspace_id = @workspace_id AND runtime_id = @runtime_id;
