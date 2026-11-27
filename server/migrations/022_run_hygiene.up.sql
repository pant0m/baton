UPDATE runs
SET failure_message = CASE
    WHEN status <> 'failed' THEN ''
    WHEN failure_message = 'run failed (runtime heartbeat expired)' THEN 'run failed (runtime heartbeat expired)'
    WHEN failure_message = 'run failed (runtime generation replaced)' THEN 'run failed (runtime generation replaced)'
    WHEN failure_kind = 'transient' THEN 'run failed (transient error)'
    WHEN failure_kind = 'permanent' THEN 'run failed (permanent error)'
    ELSE 'run failed'
END
WHERE status = 'failed' OR failure_message <> '';

ALTER TABLE runs ADD COLUMN acked_seq bigint NOT NULL DEFAULT 0;

WITH ordered AS (
    SELECT e.workspace_id, e.run_id, e.seq,
        row_number() OVER (PARTITION BY e.workspace_id, e.run_id ORDER BY e.seq) AS ordinal
    FROM run_events e
    WHERE e.seq > 0
), watermarks AS (
    SELECT workspace_id, run_id,
        COALESCE(min(ordinal - 1) FILTER (WHERE seq <> ordinal), max(seq)) AS acked_seq
    FROM ordered
    GROUP BY workspace_id, run_id
)
UPDATE runs r SET acked_seq = w.acked_seq
FROM watermarks w
WHERE r.workspace_id = w.workspace_id AND r.id = w.run_id AND w.acked_seq > 0;
