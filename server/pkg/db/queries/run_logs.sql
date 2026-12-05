-- name: InsertRunEvent :execrows
INSERT INTO run_events (workspace_id, run_id, seq, kind, payload, created_at)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (run_id, seq) DO NOTHING;

-- name: MatchesRunEvent :one
SELECT EXISTS (
    SELECT 1 FROM run_events WHERE workspace_id = $1 AND run_id = $2 AND seq = $3
        AND kind = $4 AND payload = $5
);

-- name: AdvanceRunEventAck :one
WITH RECURSIVE contiguous(seq) AS (
    SELECT sqlc.arg(after_seq)::bigint
    UNION ALL
    SELECT next_event.seq FROM contiguous c
    CROSS JOIN LATERAL (
        SELECT e.seq FROM run_events e
        WHERE e.workspace_id = @workspace_id AND e.run_id = @run_id
            AND e.seq = NULLIF(c.seq, 9223372036854775807) + 1
        LIMIT 1
    ) next_event
)
UPDATE runs r SET acked_seq = (SELECT max(seq) FROM contiguous)
WHERE r.workspace_id = @workspace_id AND r.id = @run_id
RETURNING r.acked_seq;

-- name: ListRunEventsAfter :many
SELECT e.seq, e.kind, e.payload, e.created_at FROM run_events e
JOIN runs r ON r.workspace_id = e.workspace_id AND r.id = e.run_id
WHERE e.workspace_id = $1 AND e.run_id = $2 AND r.issue_id IS NOT NULL AND e.seq > sqlc.arg(after_seq)
ORDER BY e.seq LIMIT sqlc.arg(page_size);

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
SELECT u.provider, u.model, u.input_tokens, u.output_tokens, u.cache_read_tokens, u.cache_write_tokens,
    u.total_tokens, u.cost_usd, u.observation_seq FROM run_usage u
JOIN runs r ON r.workspace_id = u.workspace_id AND r.id = u.run_id
WHERE u.workspace_id = $1 AND u.run_id = $2 AND r.issue_id IS NOT NULL ORDER BY u.provider, u.model;

-- name: ListChatRunEventsAfter :many
SELECT e.seq, e.kind, e.payload, e.created_at FROM run_events e
JOIN runs r ON r.workspace_id = e.workspace_id AND r.id = e.run_id
JOIN chats c ON c.workspace_id = r.workspace_id AND c.id = r.chat_id
WHERE e.workspace_id = @workspace_id AND e.run_id = @run_id AND r.chat_id = @chat_id
    AND (c.doc_id IS NULL AND (c.visibility = 'workspace' OR c.owner_user_id = @owner_user_id) OR c.doc_thread_id IS NOT NULL AND EXISTS (SELECT 1 FROM doc_readers dr WHERE dr.workspace_id = c.workspace_id AND dr.doc_id = c.doc_id AND dr.user_id = @owner_user_id)) AND e.seq > @after_seq
ORDER BY e.seq LIMIT @page_size;

-- name: ListRunEventsInternal :many
SELECT seq, kind, payload, created_at FROM run_events
WHERE workspace_id = @workspace_id AND run_id = @run_id ORDER BY seq;

-- name: ListRunEventsInternalAfterSeq :many
SELECT seq, kind, payload, created_at FROM run_events
WHERE workspace_id = @workspace_id AND run_id = @run_id AND seq > @after_seq
ORDER BY seq
LIMIT @page_size;

-- name: DeleteRunEvents :execrows
DELETE FROM run_events WHERE workspace_id = @workspace_id AND run_id = @run_id;

-- name: DeleteChatRunEvents :exec
DELETE FROM run_events e USING runs r
WHERE e.workspace_id = @workspace_id AND e.workspace_id = r.workspace_id AND e.run_id = r.id AND r.chat_id = @chat_id;

-- name: DeleteChatRunUsage :exec
DELETE FROM run_usage u USING runs r
WHERE u.workspace_id = @workspace_id AND u.workspace_id = r.workspace_id AND u.run_id = r.id AND r.chat_id = @chat_id;
