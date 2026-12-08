-- Usage analytics. Every query matches runs through the same scope predicate:
-- a NULL chat_owner selects issue runs only; a non-NULL chat_owner selects only
-- chat runs whose chat belongs to that user. Private chats never reach issue scope.
-- Issue runs follow the viewer's project visibility, as in ListRuns.

-- name: UsageTotals :one
WITH matched AS (
    SELECT r.id, r.workspace_id, r.status, r.started_at, r.finished_at FROM runs r
    WHERE r.workspace_id = @workspace_id
        AND (sqlc.narg(since)::timestamptz IS NULL OR r.created_at >= sqlc.narg(since)::timestamptz)
        AND CASE WHEN sqlc.narg(chat_owner)::uuid IS NULL THEN r.issue_id IS NOT NULL
            ELSE r.chat_id IS NOT NULL AND EXISTS (
                SELECT 1 FROM chats c
                WHERE c.workspace_id = r.workspace_id AND c.id = r.chat_id AND c.owner_user_id = sqlc.narg(chat_owner)::uuid
            ) END
        AND (
            sqlc.narg(chat_owner)::uuid IS NOT NULL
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
), matched_usage AS (
    SELECT
        u.*,
        CASE WHEN rmp.id IS NOT NULL THEN
            ((u.input_tokens::double precision * rmp.input_per_1m
            + u.output_tokens::double precision * rmp.output_per_1m
            + u.cache_read_tokens::double precision * rmp.cache_read_per_1m
            + u.cache_write_tokens::double precision * rmp.cache_write_per_1m) / 1000000.0)
        ELSE u.cost_usd
        END AS effective_cost_usd
    FROM run_usage u
    JOIN matched m ON m.workspace_id = u.workspace_id AND m.id = u.run_id
    LEFT JOIN runtime_model_pricing rmp
        ON rmp.workspace_id = u.workspace_id AND rmp.provider = u.provider AND rmp.model = u.model
)
SELECT
    (SELECT count(*) FROM matched)::bigint AS run_count,
    (SELECT count(*) FROM matched WHERE status = 'completed')::bigint AS completed_runs,
    (SELECT count(*) FROM matched WHERE status = 'failed')::bigint AS failed_runs,
    (SELECT count(*) FROM matched WHERE status = 'cancelled')::bigint AS cancelled_runs,
    COALESCE((SELECT sum(GREATEST(0, (EXTRACT(EPOCH FROM (finished_at - started_at)) * 1000))::bigint) FROM matched WHERE started_at IS NOT NULL AND finished_at IS NOT NULL), 0)::bigint AS duration_ms,
    COALESCE(sum(matched_usage.input_tokens), 0)::bigint AS input_tokens,
    COALESCE(sum(matched_usage.output_tokens), 0)::bigint AS output_tokens,
    COALESCE(sum(matched_usage.cache_read_tokens), 0)::bigint AS cache_read_tokens,
    COALESCE(sum(matched_usage.cache_write_tokens), 0)::bigint AS cache_write_tokens,
    COALESCE(sum(matched_usage.total_tokens), 0)::bigint AS total_tokens,
    COALESCE(sum(matched_usage.effective_cost_usd), 0)::double precision AS cost_usd,
    count(matched_usage.effective_cost_usd)::bigint AS cost_reported_rows,
    count(*)::bigint AS cost_total_rows
FROM matched_usage;

-- name: UsageSummaryRows :many
WITH matched AS MATERIALIZED (
    SELECT r.id, r.workspace_id, r.agent_id, r.status, r.created_at, r.started_at, r.finished_at
    FROM runs r
    WHERE r.workspace_id = @workspace_id
        AND (sqlc.narg(since)::timestamptz IS NULL OR r.created_at >= sqlc.narg(since)::timestamptz)
        AND CASE WHEN sqlc.narg(chat_owner)::uuid IS NULL THEN r.issue_id IS NOT NULL
            ELSE r.chat_id IS NOT NULL AND EXISTS (
                SELECT 1 FROM chats c
                WHERE c.workspace_id = r.workspace_id AND c.id = r.chat_id AND c.owner_user_id = sqlc.narg(chat_owner)::uuid
            ) END
        AND (
            sqlc.narg(chat_owner)::uuid IS NOT NULL
            OR NOT @filter_viewer::boolean
            OR (NOT EXISTS (SELECT 1 FROM issues i0 WHERE i0.workspace_id = r.workspace_id AND i0.id = r.issue_id)
                AND NOT @viewer_is_guest::boolean)
            OR EXISTS (
                SELECT 1 FROM issues i
                LEFT JOIN projects p ON p.workspace_id = i.workspace_id AND p.id = i.project_id
                WHERE i.workspace_id = r.workspace_id AND i.id = r.issue_id
                    AND (
                        (NOT @viewer_is_guest::boolean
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
), matched_usage AS MATERIALIZED (
    SELECT
        u.run_id,
        u.provider,
        u.model,
        u.input_tokens,
        u.output_tokens,
        u.cache_read_tokens,
        u.cache_write_tokens,
        u.total_tokens,
        m.started_at,
        m.finished_at,
        CASE WHEN rmp.id IS NOT NULL THEN
            ((u.input_tokens::double precision * rmp.input_per_1m
            + u.output_tokens::double precision * rmp.output_per_1m
            + u.cache_read_tokens::double precision * rmp.cache_read_per_1m
            + u.cache_write_tokens::double precision * rmp.cache_write_per_1m) / 1000000.0)
        ELSE u.cost_usd
        END AS effective_cost_usd
    FROM run_usage u
    JOIN matched m ON m.workspace_id = u.workspace_id AND m.id = u.run_id
    LEFT JOIN runtime_model_pricing rmp
        ON rmp.workspace_id = u.workspace_id AND rmp.provider = u.provider AND rmp.model = u.model
), usage_by_run AS MATERIALIZED (
    SELECT
        u.run_id,
        COALESCE(sum(u.input_tokens), 0)::bigint AS input_tokens,
        COALESCE(sum(u.output_tokens), 0)::bigint AS output_tokens,
        COALESCE(sum(u.cache_read_tokens), 0)::bigint AS cache_read_tokens,
        COALESCE(sum(u.cache_write_tokens), 0)::bigint AS cache_write_tokens,
        COALESCE(sum(u.total_tokens), 0)::bigint AS total_tokens,
        COALESCE(sum(u.effective_cost_usd), 0)::double precision AS cost_usd,
        count(u.effective_cost_usd)::bigint AS cost_reported_rows,
        count(*)::bigint AS cost_total_rows
    FROM matched_usage u
    GROUP BY u.run_id
), matched_totals AS (
    SELECT
        count(*)::bigint AS run_count,
        (count(*) FILTER (WHERE status = 'completed'))::bigint AS completed_runs,
        (count(*) FILTER (WHERE status = 'failed'))::bigint AS failed_runs,
        (count(*) FILTER (WHERE status = 'cancelled'))::bigint AS cancelled_runs,
        COALESCE(sum(CASE WHEN started_at IS NOT NULL AND finished_at IS NOT NULL
            THEN GREATEST(0, (EXTRACT(EPOCH FROM (finished_at - started_at)) * 1000))::bigint
            ELSE 0 END), 0)::bigint AS duration_ms
    FROM matched
), usage_totals AS (
    SELECT
        COALESCE(sum(input_tokens), 0)::bigint AS input_tokens,
        COALESCE(sum(output_tokens), 0)::bigint AS output_tokens,
        COALESCE(sum(cache_read_tokens), 0)::bigint AS cache_read_tokens,
        COALESCE(sum(cache_write_tokens), 0)::bigint AS cache_write_tokens,
        COALESCE(sum(total_tokens), 0)::bigint AS total_tokens,
        COALESCE(sum(effective_cost_usd), 0)::double precision AS cost_usd,
        count(effective_cost_usd)::bigint AS cost_reported_rows,
        count(*)::bigint AS cost_total_rows
    FROM matched_usage
)
SELECT
    'totals'::text AS section,
    ''::text AS day,
    ''::text AS provider,
    ''::text AS model,
    '00000000-0000-0000-0000-000000000000'::uuid AS agent_id,
    mt.run_count,
    mt.completed_runs,
    mt.failed_runs,
    mt.cancelled_runs,
    mt.duration_ms,
    ut.input_tokens,
    ut.output_tokens,
    ut.cache_read_tokens,
    ut.cache_write_tokens,
    ut.total_tokens,
    ut.cost_usd,
    ut.cost_reported_rows,
    ut.cost_total_rows,
    0::bigint AS cost_missing_runs
FROM matched_totals mt
CROSS JOIN usage_totals ut
UNION ALL
SELECT
    'daily'::text AS section,
    to_char(m.created_at AT TIME ZONE 'UTC', 'YYYY-MM-DD')::text AS day,
    ''::text AS provider,
    ''::text AS model,
    '00000000-0000-0000-0000-000000000000'::uuid AS agent_id,
    count(*)::bigint AS run_count,
    0::bigint AS completed_runs,
    0::bigint AS failed_runs,
    0::bigint AS cancelled_runs,
    COALESCE(sum(CASE WHEN m.started_at IS NOT NULL AND m.finished_at IS NOT NULL
        THEN GREATEST(0, (EXTRACT(EPOCH FROM (m.finished_at - m.started_at)) * 1000))::bigint
        ELSE 0 END), 0)::bigint AS duration_ms,
    COALESCE(sum(u.input_tokens), 0)::bigint AS input_tokens,
    COALESCE(sum(u.output_tokens), 0)::bigint AS output_tokens,
    COALESCE(sum(u.cache_read_tokens), 0)::bigint AS cache_read_tokens,
    COALESCE(sum(u.cache_write_tokens), 0)::bigint AS cache_write_tokens,
    COALESCE(sum(u.total_tokens), 0)::bigint AS total_tokens,
    COALESCE(sum(u.cost_usd), 0)::double precision AS cost_usd,
    COALESCE(sum(u.cost_reported_rows), 0)::bigint AS cost_reported_rows,
    0::bigint AS cost_total_rows,
    0::bigint AS cost_missing_runs
FROM matched m
LEFT JOIN usage_by_run u ON u.run_id = m.id
GROUP BY to_char(m.created_at AT TIME ZONE 'UTC', 'YYYY-MM-DD')
UNION ALL
SELECT
    'model'::text AS section,
    ''::text AS day,
    u.provider::text AS provider,
    u.model::text AS model,
    '00000000-0000-0000-0000-000000000000'::uuid AS agent_id,
    count(DISTINCT u.run_id)::bigint AS run_count,
    0::bigint AS completed_runs,
    0::bigint AS failed_runs,
    0::bigint AS cancelled_runs,
    COALESCE(sum(CASE WHEN u.started_at IS NOT NULL AND u.finished_at IS NOT NULL
        THEN GREATEST(0, (EXTRACT(EPOCH FROM (u.finished_at - u.started_at)) * 1000))::bigint
        ELSE 0 END), 0)::bigint AS duration_ms,
    sum(u.input_tokens)::bigint AS input_tokens,
    sum(u.output_tokens)::bigint AS output_tokens,
    sum(u.cache_read_tokens)::bigint AS cache_read_tokens,
    sum(u.cache_write_tokens)::bigint AS cache_write_tokens,
    sum(u.total_tokens)::bigint AS total_tokens,
    COALESCE(sum(u.effective_cost_usd), 0)::double precision AS cost_usd,
    count(u.effective_cost_usd)::bigint AS cost_reported_rows,
    count(*)::bigint AS cost_total_rows,
    0::bigint AS cost_missing_runs
FROM matched_usage u
GROUP BY u.provider, u.model
UNION ALL
SELECT
    'agent'::text AS section,
    ''::text AS day,
    ''::text AS provider,
    ''::text AS model,
    m.agent_id::uuid AS agent_id,
    count(*)::bigint AS run_count,
    (count(*) FILTER (WHERE m.status = 'completed'))::bigint AS completed_runs,
    (count(*) FILTER (WHERE m.status = 'failed'))::bigint AS failed_runs,
    0::bigint AS cancelled_runs,
    COALESCE(sum(CASE WHEN m.started_at IS NOT NULL AND m.finished_at IS NOT NULL
        THEN GREATEST(0, (EXTRACT(EPOCH FROM (m.finished_at - m.started_at)) * 1000))::bigint
        ELSE 0 END), 0)::bigint AS duration_ms,
    0::bigint AS input_tokens,
    0::bigint AS output_tokens,
    0::bigint AS cache_read_tokens,
    0::bigint AS cache_write_tokens,
    COALESCE(sum(u.total_tokens), 0)::bigint AS total_tokens,
    COALESCE(sum(u.cost_usd), 0)::double precision AS cost_usd,
    COALESCE(sum(u.cost_reported_rows), 0)::bigint AS cost_reported_rows,
    COALESCE(sum(u.cost_total_rows), 0)::bigint AS cost_total_rows,
    (count(*) FILTER (WHERE COALESCE(u.cost_reported_rows, 0) = 0))::bigint AS cost_missing_runs
FROM matched m
LEFT JOIN usage_by_run u ON u.run_id = m.id
GROUP BY m.agent_id;

-- name: UsageByAgent :many
WITH matched AS (
    SELECT r.id, r.workspace_id, r.agent_id, r.status, r.retry_of_run_id, r.started_at, r.finished_at FROM runs r
    WHERE r.workspace_id = @workspace_id
        AND (sqlc.narg(issue_id)::uuid IS NULL OR r.issue_id = sqlc.narg(issue_id)::uuid)
        AND (sqlc.narg(since)::timestamptz IS NULL OR r.created_at >= sqlc.narg(since)::timestamptz)
        AND CASE WHEN sqlc.narg(chat_owner)::uuid IS NULL THEN r.issue_id IS NOT NULL
            ELSE r.chat_id IS NOT NULL AND EXISTS (
                SELECT 1 FROM chats c
                WHERE c.workspace_id = r.workspace_id AND c.id = r.chat_id AND c.owner_user_id = sqlc.narg(chat_owner)::uuid
            ) END
        AND (
            sqlc.narg(chat_owner)::uuid IS NOT NULL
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
        COALESCE(sum(u.input_tokens), 0)::bigint AS input_tokens,
        COALESCE(sum(u.output_tokens), 0)::bigint AS output_tokens,
        COALESCE(sum(u.cache_read_tokens), 0)::bigint AS cache_read_tokens,
        COALESCE(sum(u.cache_write_tokens), 0)::bigint AS cache_write_tokens,
        COALESCE(sum(u.total_tokens), 0)::bigint AS total_tokens,
        COALESCE(sum(
            CASE WHEN rmp.id IS NOT NULL THEN
                ((u.input_tokens::double precision * rmp.input_per_1m
                + u.output_tokens::double precision * rmp.output_per_1m
                + u.cache_read_tokens::double precision * rmp.cache_read_per_1m
                + u.cache_write_tokens::double precision * rmp.cache_write_per_1m) / 1000000.0)
            ELSE u.cost_usd
            END
        ), 0)::double precision AS cost_usd,
        count(
            CASE WHEN rmp.id IS NOT NULL THEN 1.0::double precision ELSE u.cost_usd END
        )::bigint AS cost_reported_rows,
        count(*)::bigint AS cost_total_rows
    FROM run_usage u
    JOIN matched m ON m.workspace_id = u.workspace_id AND m.id = u.run_id
    LEFT JOIN runtime_model_pricing rmp
        ON rmp.workspace_id = u.workspace_id AND rmp.provider = u.provider AND rmp.model = u.model
    GROUP BY u.run_id
)
SELECT
    COALESCE(m.agent_id, '00000000-0000-0000-0000-000000000000'::uuid)::uuid AS agent_id,
    (GROUPING(m.agent_id) = 1)::boolean AS is_total,
    count(*)::bigint AS run_count,
    (count(*) FILTER (WHERE m.status = 'completed'))::bigint AS completed_runs,
    (count(*) FILTER (WHERE m.status = 'failed'))::bigint AS failed_runs,
    (count(*) FILTER (WHERE m.status = 'cancelled'))::bigint AS cancelled_runs,
    (count(*) FILTER (WHERE m.retry_of_run_id IS NOT NULL))::bigint AS retry_count,
    COALESCE(sum(CASE WHEN m.started_at IS NOT NULL AND m.finished_at IS NOT NULL
        THEN GREATEST(0, (EXTRACT(EPOCH FROM (m.finished_at - m.started_at)) * 1000))::bigint
        ELSE 0 END), 0)::bigint AS duration_ms,
    COALESCE(sum(u.input_tokens), 0)::bigint AS input_tokens,
    COALESCE(sum(u.output_tokens), 0)::bigint AS output_tokens,
    COALESCE(sum(u.cache_read_tokens), 0)::bigint AS cache_read_tokens,
    COALESCE(sum(u.cache_write_tokens), 0)::bigint AS cache_write_tokens,
    COALESCE(sum(u.total_tokens), 0)::bigint AS total_tokens,
    COALESCE(sum(u.cost_usd), 0)::double precision AS cost_usd,
    COALESCE(sum(u.cost_reported_rows), 0)::bigint AS cost_reported_rows,
    COALESCE(sum(u.cost_total_rows), 0)::bigint AS cost_total_rows,
    (count(*) FILTER (WHERE COALESCE(u.cost_reported_rows, 0) = 0))::bigint AS cost_missing_runs
FROM matched m
LEFT JOIN usage_by_run u ON u.run_id = m.id
GROUP BY GROUPING SETS ((m.agent_id), ())
HAVING GROUPING(m.agent_id) = 0 OR sqlc.narg(issue_id)::uuid IS NOT NULL
ORDER BY is_total DESC, total_tokens DESC, run_count DESC, agent_id ASC;

-- name: GetUsageBudget :one
SELECT * FROM workspace_usage_budgets WHERE workspace_id = $1;

-- name: UpsertUsageBudget :one
INSERT INTO workspace_usage_budgets (workspace_id, period, token_limit, cost_usd_limit, updated_at)
VALUES (@workspace_id, @period, @token_limit, @cost_usd_limit, @updated_at)
ON CONFLICT (workspace_id) DO UPDATE SET
    period = excluded.period,
    token_limit = excluded.token_limit,
    cost_usd_limit = excluded.cost_usd_limit,
    updated_at = excluded.updated_at
RETURNING *;

-- name: ListRuntimeModelPricing :many
SELECT * FROM runtime_model_pricing
WHERE workspace_id = @workspace_id
ORDER BY lower(provider) ASC, lower(model) ASC, id ASC;

-- name: UpsertRuntimeModelPricing :one
INSERT INTO runtime_model_pricing (
    workspace_id, provider, model, input_per_1m, output_per_1m, cache_read_per_1m, cache_write_per_1m, updated_by, created_at, updated_at
) VALUES (
    @workspace_id, @provider, @model, @input_per_1m, @output_per_1m, @cache_read_per_1m, @cache_write_per_1m, @updated_by, @now, @now
)
ON CONFLICT (workspace_id, provider, model) DO UPDATE SET
    input_per_1m = excluded.input_per_1m,
    output_per_1m = excluded.output_per_1m,
    cache_read_per_1m = excluded.cache_read_per_1m,
    cache_write_per_1m = excluded.cache_write_per_1m,
    updated_by = excluded.updated_by,
    updated_at = excluded.updated_at
RETURNING *;

-- name: DeleteRuntimeModelPricing :execrows
DELETE FROM runtime_model_pricing
WHERE workspace_id = @workspace_id AND id = @id;

-- name: UsageByAgentForIssues :many
WITH matched AS (
    SELECT r.id, r.workspace_id, r.agent_id, r.status, r.retry_of_run_id, r.started_at, r.finished_at FROM runs r
    WHERE r.workspace_id = @workspace_id
        AND r.issue_id = ANY(@issue_ids::uuid[])
), usage_by_run AS (
    SELECT
        u.run_id,
        COALESCE(sum(u.input_tokens), 0)::bigint AS input_tokens,
        COALESCE(sum(u.output_tokens), 0)::bigint AS output_tokens,
        COALESCE(sum(u.cache_read_tokens), 0)::bigint AS cache_read_tokens,
        COALESCE(sum(u.cache_write_tokens), 0)::bigint AS cache_write_tokens,
        COALESCE(sum(u.total_tokens), 0)::bigint AS total_tokens,
        COALESCE(sum(
            CASE WHEN rmp.id IS NOT NULL THEN
                ((u.input_tokens::double precision * rmp.input_per_1m
                + u.output_tokens::double precision * rmp.output_per_1m
                + u.cache_read_tokens::double precision * rmp.cache_read_per_1m
                + u.cache_write_tokens::double precision * rmp.cache_write_per_1m) / 1000000.0)
            ELSE u.cost_usd
            END
        ), 0)::double precision AS cost_usd,
        count(
            CASE WHEN rmp.id IS NOT NULL THEN 1.0::double precision ELSE u.cost_usd END
        )::bigint AS cost_reported_rows,
        count(*)::bigint AS cost_total_rows
    FROM run_usage u
    JOIN matched m ON m.workspace_id = u.workspace_id AND m.id = u.run_id
    LEFT JOIN runtime_model_pricing rmp
        ON rmp.workspace_id = u.workspace_id AND rmp.provider = u.provider AND rmp.model = u.model
    GROUP BY u.run_id
)
SELECT
    COALESCE(m.agent_id, '00000000-0000-0000-0000-000000000000'::uuid)::uuid AS agent_id,
    (GROUPING(m.agent_id) = 1)::boolean AS is_total,
    count(*)::bigint AS run_count,
    (count(*) FILTER (WHERE m.status = 'completed'))::bigint AS completed_runs,
    (count(*) FILTER (WHERE m.status = 'failed'))::bigint AS failed_runs,
    (count(*) FILTER (WHERE m.status = 'cancelled'))::bigint AS cancelled_runs,
    (count(*) FILTER (WHERE m.retry_of_run_id IS NOT NULL))::bigint AS retry_count,
    COALESCE(sum(CASE WHEN m.started_at IS NOT NULL AND m.finished_at IS NOT NULL
        THEN GREATEST(0, (EXTRACT(EPOCH FROM (m.finished_at - m.started_at)) * 1000))::bigint
        ELSE 0 END), 0)::bigint AS duration_ms,
    COALESCE(sum(u.input_tokens), 0)::bigint AS input_tokens,
    COALESCE(sum(u.output_tokens), 0)::bigint AS output_tokens,
    COALESCE(sum(u.cache_read_tokens), 0)::bigint AS cache_read_tokens,
    COALESCE(sum(u.cache_write_tokens), 0)::bigint AS cache_write_tokens,
    COALESCE(sum(u.total_tokens), 0)::bigint AS total_tokens,
    COALESCE(sum(u.cost_usd), 0)::double precision AS cost_usd,
    COALESCE(sum(u.cost_reported_rows), 0)::bigint AS cost_reported_rows,
    COALESCE(sum(u.cost_total_rows), 0)::bigint AS cost_total_rows,
    (count(*) FILTER (WHERE COALESCE(u.cost_reported_rows, 0) = 0))::bigint AS cost_missing_runs
FROM matched m
LEFT JOIN usage_by_run u ON u.run_id = m.id
GROUP BY GROUPING SETS ((m.agent_id), ())
HAVING GROUPING(m.agent_id) = 0 OR cardinality(@issue_ids::uuid[]) > 0
ORDER BY is_total DESC, total_tokens DESC, run_count DESC, agent_id ASC;
