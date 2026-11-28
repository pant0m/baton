-- Usage analytics. Every query matches runs through the same scope predicate:
-- a NULL chat_owner selects issue runs only; a non-NULL chat_owner selects only
-- chat runs whose chat belongs to that user. Private chats never reach issue scope.

-- name: UsageTotals :one
WITH matched AS (
    SELECT r.id, r.workspace_id, r.status FROM runs r
    WHERE r.workspace_id = @workspace_id
        AND (sqlc.narg(since)::timestamptz IS NULL OR r.created_at >= sqlc.narg(since)::timestamptz)
        AND CASE WHEN sqlc.narg(chat_owner)::uuid IS NULL THEN r.issue_id IS NOT NULL
            ELSE r.chat_id IS NOT NULL AND EXISTS (
                SELECT 1 FROM chats c
                WHERE c.workspace_id = r.workspace_id AND c.id = r.chat_id AND c.owner_user_id = sqlc.narg(chat_owner)::uuid
            ) END
), matched_usage AS (
    SELECT u.* FROM run_usage u
    JOIN matched m ON m.workspace_id = u.workspace_id AND m.id = u.run_id
)
SELECT
    (SELECT count(*) FROM matched)::bigint AS run_count,
    (SELECT count(*) FROM matched WHERE status = 'completed')::bigint AS completed_runs,
    (SELECT count(*) FROM matched WHERE status = 'failed')::bigint AS failed_runs,
    (SELECT count(*) FROM matched WHERE status = 'cancelled')::bigint AS cancelled_runs,
    COALESCE(sum(matched_usage.input_tokens), 0)::bigint AS input_tokens,
    COALESCE(sum(matched_usage.output_tokens), 0)::bigint AS output_tokens,
    COALESCE(sum(matched_usage.cache_read_tokens), 0)::bigint AS cache_read_tokens,
    COALESCE(sum(matched_usage.cache_write_tokens), 0)::bigint AS cache_write_tokens,
    COALESCE(sum(matched_usage.total_tokens), 0)::bigint AS total_tokens,
    COALESCE(sum(matched_usage.cost_usd), 0)::double precision AS cost_usd,
    count(matched_usage.cost_usd)::bigint AS cost_reported_rows,
    count(*)::bigint AS cost_total_rows
FROM matched_usage;

-- name: UsageDaily :many
WITH matched AS (
    SELECT r.id, r.workspace_id, r.created_at FROM runs r
    WHERE r.workspace_id = @workspace_id
        AND (sqlc.narg(since)::timestamptz IS NULL OR r.created_at >= sqlc.narg(since)::timestamptz)
        AND CASE WHEN sqlc.narg(chat_owner)::uuid IS NULL THEN r.issue_id IS NOT NULL
            ELSE r.chat_id IS NOT NULL AND EXISTS (
                SELECT 1 FROM chats c
                WHERE c.workspace_id = r.workspace_id AND c.id = r.chat_id AND c.owner_user_id = sqlc.narg(chat_owner)::uuid
            ) END
)
SELECT
    to_char(m.created_at AT TIME ZONE 'UTC', 'YYYY-MM-DD')::text AS day,
    count(DISTINCT m.id)::bigint AS run_count,
    COALESCE(sum(u.total_tokens), 0)::bigint AS total_tokens,
    COALESCE(sum(u.cost_usd), 0)::double precision AS cost_usd,
    count(u.cost_usd)::bigint AS cost_reported_rows
FROM matched m
LEFT JOIN run_usage u ON u.workspace_id = m.workspace_id AND u.run_id = m.id
GROUP BY day
ORDER BY day;

-- name: UsageByModel :many
WITH matched AS (
    SELECT r.id, r.workspace_id FROM runs r
    WHERE r.workspace_id = @workspace_id
        AND (sqlc.narg(since)::timestamptz IS NULL OR r.created_at >= sqlc.narg(since)::timestamptz)
        AND CASE WHEN sqlc.narg(chat_owner)::uuid IS NULL THEN r.issue_id IS NOT NULL
            ELSE r.chat_id IS NOT NULL AND EXISTS (
                SELECT 1 FROM chats c
                WHERE c.workspace_id = r.workspace_id AND c.id = r.chat_id AND c.owner_user_id = sqlc.narg(chat_owner)::uuid
            ) END
)
SELECT
    u.provider,
    u.model,
    count(DISTINCT u.run_id)::bigint AS run_count,
    sum(u.input_tokens)::bigint AS input_tokens,
    sum(u.output_tokens)::bigint AS output_tokens,
    sum(u.cache_read_tokens)::bigint AS cache_read_tokens,
    sum(u.cache_write_tokens)::bigint AS cache_write_tokens,
    sum(u.total_tokens)::bigint AS total_tokens,
    COALESCE(sum(u.cost_usd), 0)::double precision AS cost_usd,
    count(u.cost_usd)::bigint AS cost_reported_rows,
    count(*)::bigint AS cost_total_rows
FROM run_usage u
JOIN matched m ON m.workspace_id = u.workspace_id AND m.id = u.run_id
GROUP BY u.provider, u.model
ORDER BY total_tokens DESC, u.provider ASC, u.model ASC;

-- name: UsageByAgent :many
WITH matched AS (
    SELECT r.id, r.workspace_id, r.agent_id, r.status, r.retry_of_run_id FROM runs r
    WHERE r.workspace_id = @workspace_id
        AND (sqlc.narg(issue_id)::uuid IS NULL OR r.issue_id = sqlc.narg(issue_id)::uuid)
        AND (sqlc.narg(since)::timestamptz IS NULL OR r.created_at >= sqlc.narg(since)::timestamptz)
        AND CASE WHEN sqlc.narg(chat_owner)::uuid IS NULL THEN r.issue_id IS NOT NULL
            ELSE r.chat_id IS NOT NULL AND EXISTS (
                SELECT 1 FROM chats c
                WHERE c.workspace_id = r.workspace_id AND c.id = r.chat_id AND c.owner_user_id = sqlc.narg(chat_owner)::uuid
            ) END
)
SELECT
    COALESCE(m.agent_id, '00000000-0000-0000-0000-000000000000'::uuid)::uuid AS agent_id,
    (GROUPING(m.agent_id) = 1)::boolean AS is_total,
    count(DISTINCT m.id)::bigint AS run_count,
    (count(DISTINCT m.id) FILTER (WHERE m.status = 'completed'))::bigint AS completed_runs,
    (count(DISTINCT m.id) FILTER (WHERE m.status = 'failed'))::bigint AS failed_runs,
    (count(DISTINCT m.id) FILTER (WHERE m.status = 'cancelled'))::bigint AS cancelled_runs,
    (count(DISTINCT m.id) FILTER (WHERE m.retry_of_run_id IS NOT NULL))::bigint AS retry_count,
    COALESCE(sum(u.input_tokens), 0)::bigint AS input_tokens,
    COALESCE(sum(u.output_tokens), 0)::bigint AS output_tokens,
    COALESCE(sum(u.cache_read_tokens), 0)::bigint AS cache_read_tokens,
    COALESCE(sum(u.cache_write_tokens), 0)::bigint AS cache_write_tokens,
    COALESCE(sum(u.total_tokens), 0)::bigint AS total_tokens,
    COALESCE(sum(u.cost_usd), 0)::double precision AS cost_usd,
    count(u.cost_usd)::bigint AS cost_reported_rows,
    count(u.run_id)::bigint AS cost_total_rows,
    (count(DISTINCT m.id) - count(DISTINCT m.id) FILTER (WHERE u.cost_usd IS NOT NULL))::bigint AS cost_missing_runs
FROM matched m
LEFT JOIN run_usage u ON u.workspace_id = m.workspace_id AND u.run_id = m.id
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
