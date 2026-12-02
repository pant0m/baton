-- name: GetRun :one
SELECT * FROM runs WHERE workspace_id = $1 AND id = $2 AND issue_id IS NOT NULL;

-- name: GetRunInternal :one
SELECT * FROM runs WHERE workspace_id = $1 AND id = $2;

-- name: LockRun :one
SELECT * FROM runs WHERE workspace_id = $1 AND id = $2 FOR UPDATE;

-- name: LockIssueRun :one
SELECT * FROM runs WHERE workspace_id = $1 AND id = $2 AND issue_id IS NOT NULL FOR UPDATE;

-- name: GetChatRun :one
SELECT r.* FROM runs r
JOIN chats c ON c.workspace_id = r.workspace_id AND c.id = r.chat_id
WHERE r.workspace_id = @workspace_id AND r.chat_id = @chat_id AND r.id = @id
    AND (c.visibility = 'workspace' OR c.owner_user_id = @owner_user_id);

-- name: LockChatRun :one
SELECT r.* FROM runs r
JOIN chats c ON c.workspace_id = r.workspace_id AND c.id = r.chat_id
WHERE r.workspace_id = @workspace_id AND r.chat_id = @chat_id AND r.id = @id
    AND (c.visibility = 'workspace' OR c.owner_user_id = @owner_user_id)
FOR UPDATE OF r;

-- name: ListClaimCandidates :many
WITH eligible AS NOT MATERIALIZED (
    SELECT r.* FROM runs r
    JOIN agents a ON a.workspace_id = r.workspace_id AND a.id = r.agent_id
    WHERE r.workspace_id = $1 AND r.status = 'queued'
        AND (r.trigger_kind NOT IN ('retry', 'failover') OR r.created_at <= @retry_cutoff::timestamptz OR NOT EXISTS (
            SELECT 1 FROM runs prior WHERE prior.workspace_id = r.workspace_id
                AND prior.id = r.retry_of_run_id AND prior.failure_message = @rate_limit_message::text
        ))
        AND (NOT (r.trigger_kind = 'children_completed' OR
            (r.trigger_kind IN ('retry', 'failover') AND r.trigger_context ? 'joined_children'))
            OR (EXISTS (
                SELECT 1 FROM issues parent
                JOIN issue_statuses st ON st.workspace_id = parent.workspace_id AND st.key = parent.status_key
                WHERE parent.workspace_id = r.workspace_id AND parent.id = r.issue_id
                    AND st.category NOT IN ('done', 'closed') AND (
                        (parent.assignee_type = 'agent' AND parent.assignee_id = r.agent_id) OR
                        (parent.assignee_type = 'squad' AND parent.assignee_id = r.squad_id AND EXISTS (
                            SELECT 1 FROM squads squad WHERE squad.workspace_id = parent.workspace_id
                                AND squad.id = parent.assignee_id AND squad.leader_agent_id = r.agent_id
                                AND squad.archived_at IS NULL
                        ))
                    )
            ) AND EXISTS (
                SELECT 1 FROM issues c JOIN issue_statuses st ON st.workspace_id = c.workspace_id AND st.key = c.status_key
                WHERE c.workspace_id = r.workspace_id AND c.parent_id = r.issue_id
                HAVING bool_and(st.category IN ('done', 'closed')) AND bool_or(st.category = 'done')
            ) AND NOT EXISTS (
                SELECT 1 FROM issues child JOIN runs pending
                    ON pending.workspace_id = child.workspace_id AND pending.issue_id = child.id
                WHERE child.workspace_id = r.workspace_id AND child.parent_id = r.issue_id
                    AND (pending.status IN ('claimed', 'running') OR (pending.status = 'queued' AND (
                        r.created_at > @join_cutoff::timestamptz OR EXISTS (
                            SELECT 1 FROM agents worker JOIN runtimes rt ON rt.workspace_id = worker.workspace_id
                                AND rt.id = CASE WHEN pending.route_index > 0 THEN pending.runtime_id ELSE worker.runtime_id END
                            WHERE worker.workspace_id = child.workspace_id AND worker.id = pending.agent_id
                                AND worker.archived_at IS NULL AND rt.last_heartbeat_at >= @online_since::timestamptz
                        )
                    )))
            )))
        AND CASE WHEN r.route_index > 0 THEN r.runtime_id = $2 ELSE a.runtime_id = $2 END
        AND a.archived_at IS NULL
        AND (SELECT count(*) FROM runs active WHERE active.workspace_id = r.workspace_id
            AND active.agent_id = r.agent_id AND active.status IN ('claimed', 'running')) < a.max_concurrency
), candidates AS (
    SELECT r.id, r.agent_id, 0 AS branch, row_number() OVER (
        ORDER BY CASE i.priority WHEN 'urgent' THEN 0 WHEN 'high' THEN 1
            WHEN 'medium' THEN 2 WHEN 'low' THEN 3 ELSE 4 END, r.created_at, r.id
    ) AS ordinal
    FROM eligible r
    JOIN issues i ON i.workspace_id = r.workspace_id AND i.id = r.issue_id
    WHERE NOT EXISTS (
        SELECT 1 FROM runs live WHERE live.workspace_id = r.workspace_id
            AND live.agent_id = r.agent_id AND live.issue_id = r.issue_id
            AND live.status IN ('claimed', 'running')
    )
    UNION ALL
    SELECT r.id, r.agent_id, 1 AS branch, row_number() OVER (
        ORDER BY r.chat_turn_seq ASC, r.created_at ASC, r.id ASC
    ) AS ordinal
    FROM eligible r
    JOIN chats c ON c.workspace_id = r.workspace_id AND c.id = r.chat_id
    WHERE c.archived_at IS NULL
        AND NOT EXISTS (
            SELECT 1 FROM runs live WHERE live.workspace_id = r.workspace_id
                AND live.chat_id = r.chat_id
                AND live.status IN ('claimed', 'running')
        )
        AND NOT EXISTS (
            SELECT 1 FROM runs earlier WHERE earlier.workspace_id = r.workspace_id
                AND earlier.chat_id = r.chat_id AND earlier.status = 'queued'
                AND (earlier.chat_turn_seq, earlier.created_at, earlier.id) < (r.chat_turn_seq, r.created_at, r.id)
        )
)
SELECT id, agent_id FROM candidates ORDER BY ordinal, branch LIMIT 20;

-- name: HasEarlierQueuedChatRun :one
SELECT EXISTS (
    SELECT 1 FROM runs r JOIN runs earlier ON earlier.workspace_id = r.workspace_id AND earlier.chat_id = r.chat_id
    WHERE r.workspace_id = @workspace_id AND r.chat_id = @chat_id AND r.id = @id AND earlier.status = 'queued'
        AND (earlier.chat_turn_seq, earlier.created_at, earlier.id) < (r.chat_turn_seq, r.created_at, r.id)
);

-- name: HasActiveChatRun :one
SELECT EXISTS (
    SELECT 1 FROM runs WHERE workspace_id = @workspace_id AND chat_id = @chat_id
        AND status IN ('claimed', 'running')
);

-- name: CountActiveRuntimeRuns :one
SELECT count(*) FROM runs WHERE workspace_id = $1 AND runtime_id = $2
    AND status IN ('claimed', 'running');

-- name: CountActiveAgentRuns :one
SELECT count(*) FROM runs WHERE workspace_id = $1 AND agent_id = $2
    AND status IN ('claimed', 'running');

-- name: HasActiveAgentIssueRun :one
SELECT EXISTS (
    SELECT 1 FROM runs WHERE workspace_id = $1 AND agent_id = $2 AND issue_id = $3
        AND status IN ('claimed', 'running')
);

-- name: LockQueuedRun :one
SELECT * FROM runs WHERE workspace_id = $1 AND id = $2 AND status = 'queued'
FOR UPDATE SKIP LOCKED;

-- name: ClaimRun :one
UPDATE runs SET status = 'claimed', runtime_id = $3, generation = $4,
    claimed_at = $5, last_heartbeat_at = $5, updated_at = $5,
    context_seq = CASE
        WHEN runs.issue_id IS NOT NULL THEN COALESCE((SELECT i.activity_seq FROM issues i WHERE i.workspace_id = $1 AND i.id = runs.issue_id), 0)
        ELSE 0
    END
WHERE runs.workspace_id = $1 AND runs.id = $2
        AND (NOT (runs.trigger_kind = 'children_completed' OR
            (runs.trigger_kind IN ('retry', 'failover') AND runs.trigger_context ? 'joined_children'))
            OR (EXISTS (
                SELECT 1 FROM issues parent
                JOIN issue_statuses st ON st.workspace_id = parent.workspace_id AND st.key = parent.status_key
                WHERE parent.workspace_id = runs.workspace_id AND parent.id = runs.issue_id
                    AND st.category NOT IN ('done', 'closed') AND (
                        (parent.assignee_type = 'agent' AND parent.assignee_id = runs.agent_id) OR
                        (parent.assignee_type = 'squad' AND parent.assignee_id = runs.squad_id AND EXISTS (
                            SELECT 1 FROM squads squad WHERE squad.workspace_id = parent.workspace_id
                                AND squad.id = parent.assignee_id AND squad.leader_agent_id = runs.agent_id
                                AND squad.archived_at IS NULL
                        ))
                    )
            ) AND EXISTS (
                SELECT 1 FROM issues c JOIN issue_statuses st ON st.workspace_id = c.workspace_id AND st.key = c.status_key
                WHERE c.workspace_id = runs.workspace_id AND c.parent_id = runs.issue_id
                HAVING bool_and(st.category IN ('done', 'closed')) AND bool_or(st.category = 'done')
            ) AND NOT EXISTS (
                SELECT 1 FROM issues child JOIN runs pending
                    ON pending.workspace_id = child.workspace_id AND pending.issue_id = child.id
                WHERE child.workspace_id = runs.workspace_id AND child.parent_id = runs.issue_id
                    AND (pending.status IN ('claimed', 'running') OR (pending.status = 'queued' AND (
                        runs.created_at > ($5::timestamptz - interval '2 minutes') OR EXISTS (
                            SELECT 1 FROM agents worker JOIN runtimes rt ON rt.workspace_id = worker.workspace_id
                                AND rt.id = CASE WHEN pending.route_index > 0 THEN pending.runtime_id ELSE worker.runtime_id END
                            WHERE worker.workspace_id = child.workspace_id AND worker.id = pending.agent_id
                                AND worker.archived_at IS NULL AND rt.last_heartbeat_at >= ($5::timestamptz - interval '1 minute')
                        )
                    )))
            )))
RETURNING *;

-- name: RequeueUndeliveredRun :one
UPDATE runs SET status = 'queued', generation = 0,
    claimed_at = NULL, last_heartbeat_at = NULL, updated_at = @updated_at,
    squad_id = @squad_id, is_guest = @is_guest, context_receipt = NULL, directory_wait_blocker_id = NULL
WHERE workspace_id = @workspace_id AND id = @id
RETURNING *;

-- name: SetRunContextReceipt :execrows
UPDATE runs SET context_receipt = @context_receipt
WHERE workspace_id = @workspace_id AND id = @id AND status = 'claimed' AND generation = @generation;

-- name: UpdateRunContextReceipt :one
UPDATE runs SET context_receipt = @context_receipt, updated_at = @updated_at
WHERE workspace_id = @workspace_id AND id = @id
RETURNING *;

-- name: StartRun :one
UPDATE runs SET status = 'running', started_at = $3, directory_wait_blocker_id = NULL,
    last_heartbeat_at = $3, updated_at = $3
WHERE workspace_id = $1 AND id = $2
RETURNING *;

-- name: HeartbeatRun :exec
UPDATE runs SET last_heartbeat_at = $3, updated_at = $3
WHERE workspace_id = $1 AND id = $2;

-- name: SetRunTerminal :one
UPDATE runs SET status = $3, failure_kind = $4, failure_message = $5,
    session_id = $6, branch_name = $7, leftover_ref = $8, pr_url = $9,
    finished_at = $10, updated_at = $10, directory_wait_blocker_id = NULL
WHERE workspace_id = $1 AND id = $2
RETURNING *;

-- name: SetRunVerificationResults :one
UPDATE runs SET verification_results = @verification_results, updated_at = @updated_at
WHERE workspace_id = @workspace_id AND id = @id
RETURNING *;

-- name: SetCancelledRunDelivery :one
UPDATE runs
SET branch_name = CASE WHEN branch_name = '' THEN @branch_name ELSE branch_name END,
    leftover_ref = CASE WHEN leftover_ref = '' THEN @leftover_ref ELSE leftover_ref END,
    pr_url = CASE WHEN pr_url = '' THEN @pr_url ELSE pr_url END,
    updated_at = @updated_at
WHERE workspace_id = @workspace_id AND id = @id AND status = 'cancelled'
RETURNING *;

-- name: InsertRunToken :exec
INSERT INTO run_tokens (
    workspace_id, run_id, agent_id, issue_id, chat_id, scope, token_hash, expires_at, created_at
) VALUES (@workspace_id, @run_id, @agent_id, @issue_id, @chat_id, @scope, @token_hash, @expires_at, @created_at);

-- name: RevokeRunTokens :exec
UPDATE run_tokens SET revoked_at = $3 WHERE workspace_id = $1 AND run_id = $2 AND revoked_at IS NULL;

-- name: FindActiveRunTokenInternal :one
SELECT t.* FROM run_tokens t JOIN runs r ON r.workspace_id = t.workspace_id AND r.id = t.run_id
WHERE t.token_hash = @token_hash AND t.expires_at > sqlc.arg(now)::timestamptz AND t.revoked_at IS NULL
    AND t.agent_id = r.agent_id AND t.issue_id IS NOT DISTINCT FROM r.issue_id
    AND t.chat_id IS NOT DISTINCT FROM r.chat_id AND r.status IN ('claimed', 'running');

-- name: GetAgentIssueSession :one
SELECT * FROM agent_issue_sessions WHERE workspace_id = $1 AND agent_id = $2 AND issue_id = $3 AND runtime_id = $4;

-- name: ListRunProjectResources :many
SELECT * FROM project_resources WHERE workspace_id = $1 AND project_id = $2
ORDER BY position, id;

-- name: LockAgentForRun :one
SELECT * FROM agents WHERE workspace_id = $1 AND id = $2 FOR SHARE;

-- name: EnqueueRun :one
INSERT INTO runs (
    workspace_id, issue_id, chat_id, chat_turn_seq, squad_id, is_guest, workflow_step, trigger_context,
    run_mode, agent_id, runtime_id, trigger_kind, triggered_by_type, triggered_by_id, status,
    attempt, retry_of_run_id, created_at, updated_at, delivery_tracking_enabled
) VALUES (
    @workspace_id, sqlc.narg('issue_id')::uuid, @chat_id, @chat_turn_seq, @squad_id, @is_guest, @workflow_step, @trigger_context,
    @run_mode, @agent_id, @runtime_id, @trigger_kind, @triggered_by_type, @triggered_by_id, 'queued',
    @attempt, @retry_of_run_id, @created_at, @created_at, sqlc.narg('issue_id')::uuid IS NOT NULL
)
RETURNING *;

-- name: EnqueueFailoverRun :one
INSERT INTO runs (
    workspace_id, issue_id, chat_id, chat_turn_seq, squad_id, is_guest, workflow_step, trigger_context,
    run_mode, agent_id, runtime_id, trigger_kind, triggered_by_type, triggered_by_id, status,
    attempt, retry_of_run_id, route_index, routed_from_run_id, route_reason,
    effective_model, effective_thinking_level, created_at, updated_at, delivery_tracking_enabled
) VALUES (
    @workspace_id, sqlc.narg('issue_id')::uuid, @chat_id, @chat_turn_seq, @squad_id, @is_guest, @workflow_step, @trigger_context,
    @run_mode, @agent_id, @runtime_id, @trigger_kind, @triggered_by_type, @triggered_by_id, 'queued',
    @attempt, @retry_of_run_id, @route_index, @routed_from_run_id, @route_reason,
    @effective_model, @effective_thinking_level, @created_at, @created_at, sqlc.narg('issue_id')::uuid IS NOT NULL
)
RETURNING *;

-- name: ListLatestRunsForIssues :many
SELECT DISTINCT ON (issue_id) *
FROM runs
WHERE workspace_id = $1 AND issue_id = ANY(sqlc.arg(issue_ids)::uuid[])
ORDER BY issue_id, created_at DESC, id DESC;

-- name: GetRunRetry :one
SELECT id FROM runs WHERE workspace_id = $1 AND retry_of_run_id = $2;

-- name: HasUnfinishedIssueRun :one
SELECT EXISTS (
    SELECT 1 FROM runs WHERE workspace_id = $1 AND issue_id = $2 AND status IN ('queued', 'claimed', 'running')
);

-- name: LockUnfinishedIssueRuns :many
SELECT * FROM runs WHERE workspace_id = $1 AND issue_id = $2 AND status IN ('queued', 'claimed', 'running')
ORDER BY id FOR UPDATE;

-- name: LockUnfinishedAgentRuns :many
SELECT * FROM runs WHERE workspace_id = $1 AND agent_id = $2 AND status IN ('queued', 'claimed', 'running')
ORDER BY id FOR UPDATE;

-- name: UpsertAgentIssueSession :exec
INSERT INTO agent_issue_sessions (
    workspace_id, agent_id, issue_id, runtime_id, session_id,
    synced_issue_seq, synced_status_key, synced_description_sha, updated_at
)
VALUES (
    @workspace_id, @agent_id, @issue_id, @runtime_id, @session_id,
    @synced_issue_seq, @synced_status_key, @synced_description_sha, @updated_at
)
ON CONFLICT (agent_id, issue_id, runtime_id) DO UPDATE SET
    session_id = excluded.session_id,
    synced_issue_seq = CASE
        WHEN agent_issue_sessions.session_id = excluded.session_id
        THEN GREATEST(agent_issue_sessions.synced_issue_seq, excluded.synced_issue_seq)
        ELSE excluded.synced_issue_seq
    END,
    synced_status_key = excluded.synced_status_key,
    synced_description_sha = excluded.synced_description_sha,
    updated_at = excluded.updated_at
WHERE agent_issue_sessions.workspace_id = excluded.workspace_id;

-- name: DeleteAgentIssueSession :exec
DELETE FROM agent_issue_sessions
WHERE workspace_id = @workspace_id AND agent_id = @agent_id AND issue_id = @issue_id;

-- name: DeleteAgentIssueSessionForRuntime :exec
DELETE FROM agent_issue_sessions
WHERE workspace_id = @workspace_id AND agent_id = @agent_id AND issue_id = @issue_id AND runtime_id = @runtime_id;

-- name: ExtendRunTokensExpiry :exec
UPDATE run_tokens
SET expires_at = GREATEST(expires_at, @min_expires_at::timestamptz)
WHERE workspace_id = @workspace_id AND run_id = @run_id AND revoked_at IS NULL;

-- name: SetRunContinuation :one
UPDATE runs
SET continuation_summary = @continuation_summary,
    continuation_fresh_session = @continuation_fresh_session,
    updated_at = @updated_at
WHERE workspace_id = @workspace_id AND id = @id
RETURNING *;

-- name: EnqueueContinuationRun :one
INSERT INTO runs (
    workspace_id, issue_id, squad_id, is_guest, workflow_step, trigger_context,
    run_mode, agent_id, runtime_id, trigger_kind, triggered_by_type, triggered_by_id,
    status, attempt, continuation_hop, created_at, updated_at, delivery_tracking_enabled
) VALUES (
    @workspace_id, @issue_id, @squad_id, @is_guest, @workflow_step, @trigger_context,
    @run_mode, @agent_id, @runtime_id, 'checkpoint_continue', @triggered_by_type, @triggered_by_id,
    'queued', 1, @continuation_hop, @created_at, @created_at, true
)
RETURNING *;

-- name: ListRuns :many
SELECT * FROM runs
WHERE workspace_id = $1 AND issue_id IS NOT NULL
    AND (sqlc.narg(issue_id)::uuid IS NULL OR issue_id = sqlc.narg(issue_id))
    AND (sqlc.narg(agent_id)::uuid IS NULL OR agent_id = sqlc.narg(agent_id))
    AND (sqlc.arg(filter_status)::text = '' OR status = sqlc.arg(filter_status))
    AND (NOT sqlc.arg(has_cursor)::boolean OR (created_at, id) < (sqlc.arg(after_created_at)::timestamptz, sqlc.arg(after_id)::uuid))
ORDER BY created_at DESC, id DESC
LIMIT sqlc.arg(page_size);

-- name: GetIssueColumnTopPosition :one
SELECT position FROM issues
WHERE workspace_id = $1 AND status_key = $2
ORDER BY position, id LIMIT 1;

-- name: LockRunStatusForShare :one
SELECT status FROM runs WHERE workspace_id = $1 AND id = $2 FOR SHARE;

-- name: CheckRunTokenForWrite :one
SELECT EXISTS (
    SELECT 1 FROM run_tokens WHERE workspace_id = $1 AND run_id = $2
        AND token_hash = $3 AND revoked_at IS NULL AND expires_at > sqlc.arg(now)::timestamptz
);

-- name: SetRunSession :exec
UPDATE runs SET session_id = $3, updated_at = $4 WHERE workspace_id = $1 AND id = $2;

-- name: ListOrphanRunCandidates :many
SELECT r.id, r.generation FROM runs r
LEFT JOIN runtimes rt ON rt.workspace_id = r.workspace_id AND rt.id = r.runtime_id
WHERE r.workspace_id = $1 AND r.status IN ('claimed', 'running')
  AND (rt.id IS NULL OR r.generation < rt.generation OR r.last_heartbeat_at IS NULL
       OR r.last_heartbeat_at < sqlc.arg(heartbeat_cutoff))
ORDER BY r.id;

-- name: ListSupersededRunCandidates :many
SELECT id, generation FROM runs
WHERE workspace_id = $1 AND runtime_id = $2 AND generation < $3
  AND status IN ('claimed', 'running')
ORDER BY id;

-- name: ListQueuedRoutedRunsForRuntime :many
SELECT id FROM runs
WHERE workspace_id = $1 AND runtime_id = $2 AND status = 'queued' AND route_index > 0
ORDER BY id;

-- name: ListStrandedFailoverRunCandidates :many
SELECT r.id FROM runs r
LEFT JOIN runtimes rt ON rt.workspace_id = r.workspace_id AND rt.id = r.runtime_id
WHERE r.workspace_id = $1 AND r.status = 'queued' AND r.route_index > 0
  AND (
      r.runtime_id IS NULL
      OR rt.id IS NULL
      OR (rt.last_heartbeat_at < sqlc.arg(heartbeat_cutoff) AND r.created_at <= sqlc.arg(created_cutoff))
  )
ORDER BY r.id;

-- name: LockRunsByID :many
SELECT * FROM runs WHERE workspace_id = @workspace_id AND id = ANY(@ids::uuid[])
ORDER BY id FOR UPDATE;

-- name: LockQueuedSquadRuns :many
SELECT * FROM runs WHERE workspace_id = @workspace_id AND squad_id = @squad_id AND status = 'queued'
ORDER BY id FOR UPDATE;

-- name: CancelQueuedSquadRuns :many
WITH locked AS MATERIALIZED (
    SELECT r.id FROM runs r
    WHERE r.workspace_id = @workspace_id AND r.squad_id = @squad_id AND status = 'queued' AND id = ANY(@ids::uuid[])
    ORDER BY id FOR UPDATE
)
UPDATE runs r SET status = 'cancelled', finished_at = @finished_at, updated_at = @finished_at
WHERE r.workspace_id = @workspace_id AND r.id IN (SELECT id FROM locked)
RETURNING *;

-- name: TransferQueuedSquadLeaderRuns :many
WITH locked AS MATERIALIZED (
    SELECT r.id FROM runs r
    WHERE r.workspace_id = @workspace_id AND r.squad_id = @squad_id AND r.agent_id = @agent_id AND r.status = 'queued'
    ORDER BY id FOR UPDATE
)
UPDATE runs r SET squad_id = NULL, is_guest = false, updated_at = @updated_at
WHERE r.workspace_id = @workspace_id AND r.id IN (SELECT id FROM locked)
RETURNING *;

-- name: UpgradeRunSteerable :one
UPDATE runs SET steerable = true, updated_at = @updated_at
WHERE workspace_id = @workspace_id AND id = @id AND status = 'running' AND NOT steerable
RETURNING *;

-- name: ListUnfinishedChatRuns :many
SELECT * FROM runs WHERE workspace_id = @workspace_id AND chat_id = @chat_id
    AND status IN ('queued', 'claimed', 'running')
ORDER BY chat_turn_seq ASC, created_at ASC, id ASC;

-- name: LockChatRuns :many
SELECT * FROM runs WHERE workspace_id = @workspace_id AND chat_id = @chat_id
ORDER BY id FOR UPDATE;

-- name: DeleteChatRunTokens :exec
DELETE FROM run_tokens WHERE workspace_id = @workspace_id AND chat_id = @chat_id;

-- name: DeleteChatRuns :exec
WITH locked AS MATERIALIZED (
    SELECT r.id FROM runs r WHERE r.workspace_id = @workspace_id AND r.chat_id = @chat_id
    ORDER BY id FOR UPDATE
)
DELETE FROM runs r WHERE r.workspace_id = @workspace_id AND r.id IN (SELECT id FROM locked);

-- name: ListUnfinishedIssueRunsByAgentIDs :many
SELECT * FROM runs
WHERE workspace_id = @workspace_id AND issue_id = @issue_id AND agent_id = ANY(@agent_ids::uuid[])
    AND status IN ('queued', 'claimed', 'running')
ORDER BY id;

-- name: MarkQueuedIssueRunRestart :one
UPDATE runs SET trigger_kind = 'restart', updated_at = @updated_at
WHERE workspace_id = @workspace_id AND id = @id AND issue_id IS NOT NULL AND status = 'queued'
RETURNING *;

-- name: SetLatestIssueRunPRURL :one
WITH latest AS MATERIALIZED (
    SELECT r.id FROM runs r
    WHERE r.workspace_id = @workspace_id AND r.issue_id = @issue_id
    ORDER BY r.created_at DESC, r.id DESC
    LIMIT 1
    FOR UPDATE
)
UPDATE runs r
SET pr_url = @pr_url, updated_at = @updated_at
WHERE r.workspace_id = @workspace_id AND r.id IN (SELECT id FROM latest)
RETURNING *;

-- name: CountIssueCIFixRuns :one
SELECT count(*) FROM runs
WHERE workspace_id = @workspace_id AND issue_id = @issue_id AND trigger_kind = 'ci_fix';

-- name: CountUnfinishedSquadParallelRuns :one
WITH RECURSIVE parallel_tree(id, status) AS (
    SELECT r.id, r.status
    FROM runs r
    WHERE r.workspace_id = @workspace_id
      AND r.issue_id = @issue_id
      AND r.squad_id = @squad_id
      AND r.trigger_kind = 'squad_parallel'
    UNION
    SELECT child.id, child.status
    FROM runs child
    JOIN parallel_tree pt
      ON child.retry_of_run_id = pt.id OR child.routed_from_run_id = pt.id
    WHERE child.workspace_id = @workspace_id
      AND child.issue_id = @issue_id
      AND child.squad_id = @squad_id
      AND child.trigger_kind IN ('retry', 'failover')
)
SELECT count(*) FROM parallel_tree
WHERE status IN ('queued', 'claimed', 'running');

-- name: IsSquadParallelDescendant :one
WITH RECURSIVE ancestors(id, trigger_kind, retry_of_run_id, routed_from_run_id) AS (
    SELECT r.id, r.trigger_kind, r.retry_of_run_id, r.routed_from_run_id
    FROM runs r
    WHERE r.workspace_id = @workspace_id AND r.id = @id
    UNION
    SELECT parent.id, parent.trigger_kind, parent.retry_of_run_id, parent.routed_from_run_id
    FROM runs parent
    JOIN ancestors a
      ON parent.id = a.retry_of_run_id OR parent.id = a.routed_from_run_id
    WHERE parent.workspace_id = @workspace_id
      AND a.trigger_kind IN ('retry', 'failover')
)
SELECT EXISTS (
    SELECT 1 FROM ancestors WHERE trigger_kind = 'squad_parallel'
);

-- name: HasActiveOrQueuedSquadSynthesisRun :one
SELECT EXISTS (
    SELECT 1 FROM runs
    WHERE workspace_id = @workspace_id AND issue_id = @issue_id AND squad_id = @squad_id
        AND trigger_kind = 'squad_synthesis' AND status IN ('queued', 'claimed', 'running')
);

-- name: ListRunSummariesByIDs :many
SELECT
    r.id,
    r.status,
    r.trigger_kind,
    r.created_at,
    r.started_at,
    r.finished_at,
    COALESCE(sum(u.total_tokens), 0)::bigint AS total_tokens,
    COALESCE(sum(u.cost_usd), 0)::double precision AS cost_usd,
    count(u.cost_usd)::bigint AS cost_reported_rows,
    (SELECT count(*) FROM run_events e WHERE e.workspace_id = r.workspace_id AND e.run_id = r.id AND e.kind = 'tool_start')::bigint AS tool_count
FROM runs r
LEFT JOIN run_usage u ON u.workspace_id = r.workspace_id AND u.run_id = r.id
WHERE r.workspace_id = @workspace_id AND r.id = ANY(@ids::uuid[])
GROUP BY r.id, r.workspace_id, r.status, r.trigger_kind, r.created_at, r.started_at, r.finished_at
ORDER BY r.created_at ASC, r.id ASC;

-- name: ListOutstandingChildRuns :many
SELECT pending.id, child.id AS child_id, pending.status
FROM issues child JOIN runs pending ON pending.workspace_id = child.workspace_id AND pending.issue_id = child.id
WHERE child.workspace_id = @workspace_id AND child.parent_id = @parent_id
    AND pending.status IN ('queued', 'claimed', 'running')
ORDER BY child.id, pending.created_at, pending.id;

-- name: HasChildFailureTakeover :one
SELECT EXISTS (
    SELECT 1 FROM runs wake JOIN runs failed ON failed.workspace_id = wake.workspace_id
        AND failed.id::text = wake.trigger_context->>'run_id'
    WHERE wake.workspace_id = @workspace_id AND wake.issue_id = @root_id
        AND wake.status <> 'cancelled' AND wake.trigger_kind IN ('squad_escalation','retry','failover')
        AND failed.issue_id = @child_id AND NOT EXISTS (
            SELECT 1 FROM runs recovery WHERE recovery.workspace_id = failed.workspace_id
                AND recovery.issue_id = failed.issue_id AND recovery.status = 'completed'
                AND recovery.finished_at > failed.finished_at
        )
);

-- name: RetargetQueuedTakeover :one
UPDATE runs SET agent_id = @agent_id, runtime_id = (SELECT a.runtime_id FROM agents a
    WHERE a.workspace_id = @workspace_id AND a.id = @agent_id), route_index = 0,
    effective_model = '', effective_thinking_level = '', updated_at = @updated_at
WHERE runs.workspace_id = @workspace_id AND runs.id = @id AND runs.status = 'queued'
RETURNING *;
