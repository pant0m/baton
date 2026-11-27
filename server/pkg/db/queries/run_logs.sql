-- name: InsertRunEvent :execrows
INSERT INTO run_events (workspace_id, run_id, seq, kind, payload, created_at)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (run_id, seq) DO NOTHING;

-- name: MatchesRunEvent :one
SELECT EXISTS (
    SELECT 1 FROM run_events WHERE workspace_id = $1 AND run_id = $2 AND seq = $3
        AND kind = $4 AND payload = $5
);

-- name: GetRunEventAck :one
SELECT COALESCE(
    (SELECT ordinal - 1 FROM (
        SELECT seq, row_number() OVER (ORDER BY seq) AS ordinal
        FROM run_events e WHERE e.workspace_id = $1 AND e.run_id = $2
    ) AS ordered WHERE seq <> ordinal ORDER BY seq LIMIT 1),
    (SELECT max(e.seq) FROM run_events e WHERE e.workspace_id = $1 AND e.run_id = $2),
    0
)::bigint;

-- name: ListRunEventsAfter :many
SELECT seq, kind, payload, created_at FROM run_events
WHERE workspace_id = $1 AND run_id = $2 AND seq > sqlc.arg(after_seq)
ORDER BY seq LIMIT sqlc.arg(page_size);

-- name: UpsertRunUsage :exec
INSERT INTO run_usage (
    workspace_id, run_id, provider, model, input_tokens, output_tokens,
    cache_read_tokens, cache_write_tokens, total_tokens, cost_usd, observation_seq, updated_at
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
ON CONFLICT (run_id, provider, model) DO UPDATE SET
    input_tokens = excluded.input_tokens, output_tokens = excluded.output_tokens,
    cache_read_tokens = excluded.cache_read_tokens, cache_write_tokens = excluded.cache_write_tokens,
    total_tokens = excluded.total_tokens, cost_usd = excluded.cost_usd,
    observation_seq = excluded.observation_seq, updated_at = excluded.updated_at
WHERE run_usage.workspace_id = excluded.workspace_id
    AND excluded.observation_seq >= run_usage.observation_seq;

-- name: ListRunUsage :many
SELECT provider, model, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens,
    total_tokens, cost_usd, observation_seq FROM run_usage
WHERE workspace_id = $1 AND run_id = $2 ORDER BY provider, model;
