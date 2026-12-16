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
    AND (c.doc_id IS NULL AND (c.visibility = 'workspace' OR c.owner_user_id = @owner_user_id) OR c.doc_thread_id IS NOT NULL AND EXISTS (SELECT 1 FROM doc_readers dr WHERE dr.workspace_id=c.workspace_id AND dr.doc_id=c.doc_id AND dr.user_id = @owner_user_id));

-- name: LockChatRun :one
SELECT r.* FROM runs r
JOIN chats c ON c.workspace_id = r.workspace_id AND c.id = r.chat_id
WHERE r.workspace_id = @workspace_id AND r.chat_id = @chat_id AND r.id = @id
    AND (c.doc_id IS NULL AND (c.visibility = 'workspace' OR c.owner_user_id = @owner_user_id) OR c.doc_thread_id IS NOT NULL AND EXISTS (SELECT 1 FROM doc_readers dr WHERE dr.workspace_id=c.workspace_id AND dr.doc_id=c.doc_id AND dr.user_id = @owner_user_id))
FOR UPDATE OF r;

-- name: ListClaimCandidates :many
WITH eligible AS NOT MATERIALIZED (
    SELECT r.* FROM runs r
    JOIN agents a ON a.workspace_id = r.workspace_id AND a.id = r.agent_id
    WHERE r.workspace_id = $1 AND r.status = 'queued' AND EXISTS (SELECT 1 FROM workspaces WHERE workspaces.id = r.workspace_id AND deleted_at IS NULL)
        AND (r.trigger_kind NOT IN ('retry', 'failover') OR r.created_at <= @retry_cutoff::timestamptz OR NOT EXISTS (
            SELECT 1 FROM runs prior WHERE prior.workspace_id = r.workspace_id
                AND prior.id = r.retry_of_run_id AND prior.failure_message = @rate_limit_message::text
        ))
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
SELECT id, agent_id FROM candidates ORDER BY ordinal, branch LIMIT 20 OFFSET @page_offset::int;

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
WHERE runs.workspace_id = $1 AND runs.id = $2 AND EXISTS (SELECT 1 FROM workspaces WHERE workspaces.id = runs.workspace_id AND deleted_at IS NULL)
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
    finished_at = $10, updated_at = $10, directory_wait_blocker_id = NULL,
    pending_completion_status_key = CASE WHEN $3 = 'completed' THEN pending_completion_status_key ELSE '' END
WHERE workspace_id = $1 AND id = $2
RETURNING *;

-- name: MarkRunTranscriptPurged :one
-- A second purge keeps the first purge's time and author.
UPDATE runs SET transcript_purged_at = COALESCE(transcript_purged_at, @purged_at::timestamptz),
    transcript_purged_by = COALESCE(transcript_purged_by, @purged_by::uuid),
    failure_message = @failure_message, updated_at = @purged_at::timestamptz
WHERE workspace_id = @workspace_id AND id = @id AND status IN ('completed', 'failed', 'cancelled')
RETURNING *;

-- name: SetRunVerificationResults :one
UPDATE runs SET verification_results = @verification_results, updated_at = @updated_at
WHERE workspace_id = @workspace_id AND id = @id
RETURNING *;

-- name: SetRunEvidence :one
UPDATE runs SET evidence = @evidence, evidence_checks = @evidence_checks,
    failed_changed_files = @failed_changed_files, updated_at = @updated_at
WHERE workspace_id = @workspace_id AND id = @id
RETURNING *;

-- name: GetPreviousIssueRun :one
-- The issue run finished most recently before this run was created.
SELECT * FROM runs
WHERE workspace_id = @workspace_id AND issue_id = sqlc.arg(issue_id)::uuid AND id <> sqlc.arg(run_id)::uuid
    AND chat_id IS NULL AND status IN ('completed', 'failed', 'cancelled') AND created_at <= @created_at
ORDER BY created_at DESC, id DESC
LIMIT 1;

-- name: RunProducedOutput :one
-- A run produced output when it left a code change, a comment or a deliverable version.
SELECT (
    EXISTS (SELECT 1 FROM run_diffs d WHERE d.workspace_id = @workspace_id AND d.run_id = sqlc.arg(run_id)::uuid
        AND (d.total_additions > 0 OR d.total_deletions > 0 OR d.files_json <> '[]'::jsonb))
    OR EXISTS (SELECT 1 FROM comments c WHERE c.workspace_id = @workspace_id AND c.issue_id = @issue_id
        AND c.source_run_id = sqlc.arg(run_id)::uuid AND c.deleted_at IS NULL)
    OR EXISTS (SELECT 1 FROM issue_deliverable_versions v WHERE v.workspace_id = @workspace_id AND v.issue_id = @issue_id
        AND v.author_type = 'agent' AND v.author_id = @agent_id AND v.created_at >= @since::timestamptz)
)::boolean AS produced;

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
WHERE EXISTS (SELECT 1 FROM workspaces WHERE workspaces.id = t.workspace_id AND deleted_at IS NULL) AND t.token_hash = @token_hash AND t.expires_at > sqlc.arg(now)::timestamptz AND t.revoked_at IS NULL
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
    attempt, retry_of_run_id, created_at, updated_at, delivery_tracking_enabled, wakeup_id, app_user_id, parent_run_id, origin_user_id
) VALUES (
    @workspace_id, sqlc.narg('issue_id')::uuid, @chat_id, @chat_turn_seq, @squad_id, @is_guest, @workflow_step, @trigger_context,
    @run_mode, @agent_id, @runtime_id, @trigger_kind, @triggered_by_type, @triggered_by_id, 'queued',
    @attempt, @retry_of_run_id, @created_at, @created_at, sqlc.narg('issue_id')::uuid IS NOT NULL, sqlc.narg(wakeup_id), sqlc.narg(app_user_id), sqlc.narg(parent_run_id), sqlc.narg(origin_user_id)
)
RETURNING *;

-- name: EnqueueFailoverRun :one
INSERT INTO runs (
    workspace_id, issue_id, chat_id, chat_turn_seq, squad_id, is_guest, workflow_step, trigger_context,
    run_mode, agent_id, runtime_id, trigger_kind, triggered_by_type, triggered_by_id, status,
    attempt, retry_of_run_id, route_index, routed_from_run_id, route_reason,
    effective_model, effective_thinking_level, created_at, updated_at, delivery_tracking_enabled, wakeup_id, app_user_id, parent_run_id, origin_user_id
) VALUES (
    @workspace_id, sqlc.narg('issue_id')::uuid, @chat_id, @chat_turn_seq, @squad_id, @is_guest, @workflow_step, @trigger_context,
    @run_mode, @agent_id, @runtime_id, @trigger_kind, @triggered_by_type, @triggered_by_id, 'queued',
    @attempt, @retry_of_run_id, @route_index, @routed_from_run_id, @route_reason,
    @effective_model, @effective_thinking_level, @created_at, @created_at, sqlc.narg('issue_id')::uuid IS NOT NULL, sqlc.narg(wakeup_id), sqlc.narg(app_user_id), sqlc.narg(parent_run_id), sqlc.narg(origin_user_id)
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

-- name: DeleteAgentIssueSessionsByRuntime :exec
DELETE FROM agent_issue_sessions
WHERE workspace_id = @workspace_id AND runtime_id = @runtime_id;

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
    status, attempt, continuation_hop, created_at, updated_at, delivery_tracking_enabled, wakeup_id, app_user_id, parent_run_id, origin_user_id
) VALUES (
    @workspace_id, @issue_id, @squad_id, @is_guest, @workflow_step, @trigger_context,
    @run_mode, @agent_id, @runtime_id, 'checkpoint_continue', @triggered_by_type, @triggered_by_id,
    'queued', 1, @continuation_hop, @created_at, @created_at, true, sqlc.narg(wakeup_id), sqlc.narg(app_user_id), sqlc.narg(parent_run_id), sqlc.narg(origin_user_id)
)
RETURNING *;

-- name: GetLatestFinishedIssueRunEvidence :one
SELECT r.id, r.status, r.evidence
FROM runs r
WHERE r.workspace_id = @workspace_id
    AND r.issue_id = sqlc.arg(issue_id)::uuid
    AND r.chat_id IS NULL
    AND r.status IN ('completed', 'failed', 'cancelled')
    AND NOT EXISTS (
        SELECT 1 FROM issue_reviews rv
        WHERE rv.workspace_id = r.workspace_id
          AND rv.issue_id = r.issue_id
          AND rv.state = 'returned'
          AND COALESCE(rv.decided_at, rv.submitted_at) >= COALESCE(r.finished_at, r.updated_at, r.created_at)
    )
    AND NOT EXISTS (
        SELECT 1 FROM issue_activities act
        JOIN issue_statuses st_from ON st_from.workspace_id = act.workspace_id AND st_from.key = act.details->>'from'
        JOIN issue_statuses st_to ON st_to.workspace_id = act.workspace_id AND st_to.key = act.details->>'to'
        WHERE act.workspace_id = r.workspace_id
          AND act.issue_id = r.issue_id
          AND act.action = 'status_changed'
          AND st_from.category = 'done'
          AND st_to.category <> 'done'
          AND act.created_at >= COALESCE(r.finished_at, r.updated_at, r.created_at)
    )
ORDER BY r.finished_at DESC NULLS LAST, r.created_at DESC, r.id DESC
LIMIT 1;

-- name: SetRunPendingCompletion :one
UPDATE runs
SET pending_completion_status_key = @pending_completion_status_key, updated_at = @updated_at
WHERE workspace_id = @workspace_id AND id = @id
RETURNING *;

-- name: ListPendingCompletionRunIDs :many
SELECT id
FROM runs
WHERE workspace_id = @workspace_id
    AND status = 'completed'
    AND pending_completion_status_key <> ''
ORDER BY finished_at ASC NULLS LAST, id ASC
LIMIT 100;

-- name: ListRuns :many
SELECT r.* FROM runs r
WHERE r.workspace_id = $1 AND r.issue_id IS NOT NULL
    AND (sqlc.narg(issue_id)::uuid IS NULL OR r.issue_id = sqlc.narg(issue_id))
    AND (sqlc.narg(agent_id)::uuid IS NULL OR r.agent_id = sqlc.narg(agent_id))
    AND (sqlc.arg(filter_status)::text = '' OR r.status = sqlc.arg(filter_status))
    AND (
        NOT sqlc.arg(filter_viewer)::boolean
        OR r.issue_id = sqlc.narg(always_visible_issue_id)::uuid
        OR (NOT EXISTS (SELECT 1 FROM issues i0 WHERE i0.workspace_id = r.workspace_id AND i0.id = r.issue_id)
            AND NOT EXISTS (SELECT 1 FROM members gm WHERE gm.workspace_id = $1 AND gm.user_id = sqlc.arg(viewer_user_id)::uuid AND gm.role = 'guest'))
        OR EXISTS (
            SELECT 1 FROM issues i
            LEFT JOIN projects p ON p.workspace_id = i.workspace_id AND p.id = i.project_id
            WHERE i.workspace_id = r.workspace_id AND i.id = r.issue_id
                AND (
                    (sqlc.arg(always_visible_children)::boolean AND i.parent_id = sqlc.narg(always_visible_issue_id)::uuid)
                    OR (NOT EXISTS (SELECT 1 FROM members gm WHERE gm.workspace_id = $1 AND gm.user_id = sqlc.arg(viewer_user_id)::uuid AND gm.role = 'guest')
                        AND (i.project_id IS NULL
                            OR p.visibility = 'workspace'
                            OR (p.creator_type = 'member' AND p.creator_id = sqlc.arg(viewer_user_id)::uuid)
                            OR COALESCE(p.lead_type = 'member' AND p.lead_id = sqlc.arg(viewer_user_id)::uuid, FALSE)))
                    OR (p.id IS NOT NULL AND EXISTS (
                        SELECT 1 FROM project_members pm
                        WHERE pm.workspace_id = p.workspace_id AND pm.project_id = p.id AND pm.user_id = sqlc.arg(viewer_user_id)::uuid
                    ))
                )
        )
    )
    AND (NOT sqlc.arg(has_cursor)::boolean OR (r.created_at, r.id) < (sqlc.arg(after_created_at)::timestamptz, sqlc.arg(after_id)::uuid))
ORDER BY r.created_at DESC, r.id DESC
LIMIT sqlc.arg(page_size);

-- name: GetIssueColumnTopPosition :one
SELECT position FROM issues
WHERE workspace_id = $1 AND status_key = $2
ORDER BY position, id LIMIT 1;

-- name: LockRunStatusForShare :one
SELECT status FROM runs WHERE workspace_id = $1 AND id = $2 FOR SHARE;

-- name: CheckRunTokenForWrite :one
SELECT EXISTS (
    SELECT 1 FROM run_tokens JOIN agents a ON a.workspace_id = run_tokens.workspace_id AND a.id = run_tokens.agent_id
    WHERE run_tokens.workspace_id = $1 AND run_tokens.run_id = $2
        AND (a.visibility <> 'members' OR agent_visible_to(a.workspace_id, a.id, a.visibility, a.created_by, @viewer_id::uuid))
        AND EXISTS (SELECT 1 FROM workspaces WHERE workspaces.id = run_tokens.workspace_id AND deleted_at IS NULL)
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

-- name: LockIssueRunsForChange :many
SELECT * FROM runs
WHERE workspace_id = @workspace_id AND (
    id = sqlc.narg(source_run_id)::uuid OR
    (issue_id = @issue_id AND status = 'queued' AND
        (sqlc.narg(previous_agent_id)::uuid IS NULL OR
            (agent_id = sqlc.narg(previous_agent_id) AND trigger_kind IN ('assign', 'workflow'))))
)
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

-- name: GetLatestIssueCIFixRun :one
-- The latest CI fix run of an issue with the CI report that started it.
SELECT sqlc.embed(r), ri.body AS ci_report
FROM runs r
JOIN run_inputs ri ON ri.workspace_id = r.workspace_id AND ri.run_id = r.id AND ri.kind = 'initial_comment'
WHERE r.workspace_id = @workspace_id AND r.issue_id = sqlc.arg(issue_id)::uuid AND r.trigger_kind = 'ci_fix'
ORDER BY r.created_at DESC, r.id DESC
LIMIT 1;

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
    r.transcript_purged_at,
    COALESCE(sum(u.total_tokens), 0)::bigint AS total_tokens,
    COALESCE(sum(u.cost_usd), 0)::double precision AS cost_usd,
    count(u.cost_usd)::bigint AS cost_reported_rows,
    (SELECT count(*) FROM run_events e WHERE e.workspace_id = r.workspace_id AND e.run_id = r.id AND e.kind = 'tool_start')::bigint AS tool_count
FROM runs r
LEFT JOIN run_usage u ON u.workspace_id = r.workspace_id AND u.run_id = r.id
WHERE r.workspace_id = @workspace_id AND r.id = ANY(@ids::uuid[])
GROUP BY r.id, r.workspace_id, r.status, r.trigger_kind, r.created_at, r.started_at, r.finished_at, r.transcript_purged_at
ORDER BY r.created_at ASC, r.id ASC;

-- name: ListRunCosts :many
SELECT run_id, sum(cost_usd)::double precision AS cost_usd
FROM run_usage
WHERE workspace_id = @workspace_id AND run_id = ANY(@run_ids::uuid[]) AND cost_usd IS NOT NULL
GROUP BY run_id;

-- name: CheckChatClaimDelivery :one
SELECT (r.status = 'claimed' AND r.runtime_id = @runtime_id AND r.generation = @generation
    AND r.claimed_at = @claimed_at AND rt.generation = r.generation)::boolean AS same_attempt,
    (r.triggered_by_type <> 'member' OR EXISTS (SELECT 1 FROM members m
        WHERE m.workspace_id = r.workspace_id AND m.user_id = r.triggered_by_id))::boolean AS member_present
FROM runs r JOIN runtimes rt ON rt.workspace_id = r.workspace_id AND rt.id = r.runtime_id
WHERE r.workspace_id = @workspace_id AND r.id = @id;

-- name: ListSynthesisChildren :many
-- A synthesis is owed for child deliveries that no synthesis has consumed and
-- that the responsible agent has not already failed on. A failed attempt is
-- not repeated: it is tried again when a child delivers something new, when
-- the parent moves to another agent, or when a run is queued for it by hand.
-- An attempt that failed before it was claimed has no record of what it
-- covered, so it covers every delivery made up to its creation.
WITH parent AS (
    SELECT i.workspace_id, i.id, a.id AS agent_id, a.runtime_id, sq.id AS squad_id, w.issue_prefix,
        COALESCE(last_synthesis.context_receipt->'child_deliveries','[]'::jsonb) AS consumed,
        last_failed.deliveries AS failed_deliveries, last_failed.created_at AS failed_at,
        COALESCE((last_synthesis.context_receipt->>'synthesis_sequence')::bigint,0)+1 AS sequence
    FROM issues i JOIN workspaces w ON w.id=i.workspace_id AND w.deleted_at IS NULL
    JOIN issue_statuses st ON st.workspace_id=i.workspace_id AND st.key=i.status_key
    LEFT JOIN squads sq ON sq.workspace_id=i.workspace_id AND i.assignee_type='squad' AND sq.id=i.assignee_id AND sq.archived_at IS NULL
    JOIN agents a ON a.workspace_id=i.workspace_id AND a.archived_at IS NULL
        AND a.id=CASE WHEN i.assignee_type='agent' THEN i.assignee_id ELSE sq.leader_agent_id END
    LEFT JOIN LATERAL (
        SELECT r.context_receipt FROM runs r WHERE r.workspace_id=i.workspace_id AND r.issue_id=i.id
            AND r.status='completed' AND r.context_receipt ? 'synthesis_sequence'
        ORDER BY (r.context_receipt->>'synthesis_sequence')::bigint DESC LIMIT 1
    ) last_synthesis ON true
    LEFT JOIN LATERAL (
        SELECT r.context_receipt->'child_deliveries' AS deliveries, r.created_at FROM runs r
        WHERE r.workspace_id=i.workspace_id AND r.issue_id=i.id AND r.agent_id=a.id AND r.status='failed'
            AND (r.trigger_kind='children_completed' OR r.trigger_context ? 'joined_children')
            AND NOT EXISTS (SELECT 1 FROM runs next WHERE next.workspace_id=r.workspace_id AND next.issue_id=r.issue_id
                AND next.status IN ('queued','claimed','running')
                AND (next.trigger_kind='children_completed' OR next.trigger_context ? 'joined_children'))
        ORDER BY r.created_at DESC, r.id DESC LIMIT 1
    ) last_failed ON true
    WHERE i.workspace_id = @workspace_id AND i.id = @parent_id AND st.category NOT IN ('closed','done')
)
SELECT c.id,c.number,c.title,c.status_key,st.category,p.agent_id,p.runtime_id,p.squad_id,p.issue_prefix,p.sequence::bigint AS sequence,
    delivery.ids::text[] AS deliveries,
    bool_or(NOT (p.consumed || COALESCE(p.failed_deliveries,'[]'::jsonb)) @> to_jsonb(delivery.ids)
        AND (p.failed_at IS NULL OR p.failed_deliveries IS NOT NULL OR delivery.at > p.failed_at)) OVER ()::boolean AS owed,
    bool_and(st.category IN ('closed','done')) OVER ()::boolean AS finished,
    COALESCE(pending.grace_hold,false)::boolean AS grace_hold,
    COALESCE(pending.can_start,false)::boolean AS hold
FROM parent p JOIN issues c ON c.workspace_id=p.workspace_id AND c.parent_id=p.id
JOIN issue_statuses st ON st.workspace_id=c.workspace_id AND st.key=c.status_key
CROSS JOIN LATERAL (
    SELECT ARRAY(SELECT r.id::text FROM runs r WHERE r.workspace_id=c.workspace_id AND r.issue_id=c.id AND r.status='completed'
        UNION ALL SELECT c.id::text || '/' || COALESCE((SELECT max(act.id) FROM issue_activities act
            WHERE act.workspace_id=c.workspace_id AND act.issue_id=c.id AND act.action='status_changed'),0)::text WHERE st.category IN ('closed','done')) AS ids,
        GREATEST(c.created_at,
            (SELECT max(r.finished_at) FROM runs r WHERE r.workspace_id=c.workspace_id AND r.issue_id=c.id AND r.status='completed'),
            (SELECT max(act.created_at) FROM issue_activities act
                WHERE act.workspace_id=c.workspace_id AND act.issue_id=c.id AND act.action='status_changed')) AS at
) delivery
LEFT JOIN LATERAL (
    SELECT count(*) > 0 AS grace_hold,
        bool_or(r.status IN ('claimed','running') OR rt.last_heartbeat_at >= @online_since) AS can_start
    FROM runs r
    LEFT JOIN agents worker ON worker.workspace_id=r.workspace_id AND worker.id=r.agent_id
    LEFT JOIN runtimes rt ON rt.workspace_id=r.workspace_id AND rt.id=CASE WHEN r.route_index>0 THEN r.runtime_id ELSE worker.runtime_id END
    WHERE r.workspace_id=c.workspace_id AND r.issue_id=c.id AND (r.status IN ('claimed','running') OR (
        r.status='queued' AND worker.id IS NOT NULL AND worker.archived_at IS NULL
        AND r.trigger_kind <> 'children_completed' AND NOT r.trigger_context ? 'joined_children'
        AND (r.trigger_kind <> 'peer_ask' OR EXISTS (SELECT 1 FROM peer_asks ask WHERE ask.workspace_id=r.workspace_id AND ask.target_run_id=r.id AND ask.status='pending'))
        AND (r.squad_id IS NULL OR EXISTS (
            SELECT 1 FROM squads team JOIN agents leader ON leader.workspace_id=team.workspace_id AND leader.id=team.leader_agent_id AND leader.archived_at IS NULL
            WHERE team.workspace_id=r.workspace_id AND team.id=r.squad_id AND team.archived_at IS NULL AND (team.leader_agent_id=r.agent_id OR (
                NOT (r.trigger_kind IN ('squad_escalation','retry','failover') AND COALESCE(r.trigger_context->>'identifier','') <> ''
                    AND COALESCE(r.trigger_context->>'run_id','') NOT IN ('','00000000-0000-0000-0000-000000000000'))
                AND EXISTS (SELECT 1 FROM squad_members member WHERE member.workspace_id=r.workspace_id
                    AND member.squad_id=team.id AND member.member_type='agent' AND member.member_id=r.agent_id)))))
    ))
) pending ON true
ORDER BY c.number,c.id;

-- name: ListSynthesisParents :many
SELECT i.id FROM issues i
JOIN issue_statuses st ON st.workspace_id=i.workspace_id AND st.key=i.status_key
WHERE i.workspace_id = @workspace_id
    AND (sqlc.narg(squad_id)::uuid IS NULL OR (i.assignee_type='squad' AND i.assignee_id = sqlc.narg(squad_id)))
    AND (sqlc.narg(agent_id)::uuid IS NULL OR (i.assignee_type='agent' AND i.assignee_id = sqlc.narg(agent_id))
        OR (i.assignee_type='squad' AND EXISTS (
            SELECT 1 FROM squads sq WHERE sq.workspace_id=i.workspace_id AND sq.id=i.assignee_id AND sq.leader_agent_id = sqlc.narg(agent_id)
        )))
    AND (EXISTS (SELECT 1 FROM issues c WHERE c.workspace_id=i.workspace_id AND c.parent_id=i.id)
        OR EXISTS (SELECT 1 FROM runs r WHERE r.workspace_id=i.workspace_id AND r.issue_id=i.id AND r.status='queued' AND (r.trigger_kind='children_completed' OR r.trigger_context ? 'joined_children')))
    AND (st.category NOT IN ('closed','done')
        OR EXISTS (SELECT 1 FROM runs r WHERE r.workspace_id=i.workspace_id AND r.issue_id=i.id AND r.status='queued' AND (r.trigger_kind='children_completed' OR r.trigger_context ? 'joined_children')));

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

-- name: IsSquadLeaderRoleRun :one
WITH RECURSIVE chain AS (
    SELECT r.id, r.workspace_id, r.trigger_kind, r.trigger_context, r.is_guest, r.retry_of_run_id, r.routed_from_run_id, 0 AS depth
    FROM runs r
    WHERE r.workspace_id = @workspace_id AND r.id = @id
    UNION ALL
    SELECT p.id, p.workspace_id, p.trigger_kind, p.trigger_context, p.is_guest, p.retry_of_run_id, p.routed_from_run_id, chain.depth + 1
    FROM runs p
    JOIN chain ON p.workspace_id = chain.workspace_id
      AND p.id = COALESCE(chain.retry_of_run_id, chain.routed_from_run_id)
    WHERE chain.trigger_kind IN ('retry', 'failover') AND chain.depth < 10
),
root AS (
    SELECT * FROM chain ORDER BY depth DESC LIMIT 1
)
SELECT COALESCE((
    SELECT (
        root.trigger_kind IN ('squad_escalation', 'squad_review', 'squad_synthesis', 'children_completed')
        OR root.trigger_context ? 'joined_children'
        OR (NOT root.is_guest AND root.trigger_kind IN ('assign', 'workflow', 'dependency', 'ci_fix', 'schedule', 'webhook', 'issue_status', 'comment_phrase', 'multi'))
        OR (root.trigger_kind = 'squad_handoff' AND EXISTS (
            SELECT 1 FROM squad_handoffs sh
            WHERE sh.workspace_id = root.workspace_id AND sh.run_id = root.id
              AND sh.outcome IN ('leader_return', 'escalated_no_next')
        ))
    )::boolean
    FROM root
), FALSE)::boolean AS is_leader_role;

-- name: ListWarmSessionsToClose :many
SELECT s.runtime_id,s.session_id FROM agent_issue_sessions s
JOIN issues i ON i.workspace_id=s.workspace_id AND i.id=s.issue_id
JOIN issue_statuses st ON st.workspace_id=i.workspace_id AND st.key=i.status_key
WHERE s.workspace_id = @workspace_id AND (s.agent_id=sqlc.narg(agent_id)::uuid OR
 (s.issue_id=sqlc.narg(issue_id)::uuid AND (st.category IN ('done','closed') OR EXISTS (
 SELECT 1 FROM issue_activities a WHERE a.workspace_id=i.workspace_id AND a.issue_id=i.id
 AND (a.action='assignee_changed' OR (a.action='status_changed' AND a.details ? 'handoff')) AND a.created_at >= s.updated_at))))
UNION
SELECT c.runtime_id,c.session_id FROM agent_chat_sessions c
WHERE c.workspace_id = @workspace_id AND c.agent_id=sqlc.narg(agent_id)::uuid;

-- name: ShouldKeepIssueSession :one
SELECT (
    st.category NOT IN ('done', 'closed')
    AND NOT EXISTS (
        SELECT 1 FROM issue_activities a
        WHERE a.workspace_id = i.workspace_id AND a.issue_id = i.id
          AND (a.action = 'assignee_changed' OR (a.action = 'status_changed' AND a.details ? 'handoff'))
          AND a.created_at > @claimed_at
    )
    AND NOT EXISTS (
        SELECT 1 FROM squad_handoffs sh
        LEFT JOIN comments c ON c.workspace_id = sh.workspace_id AND c.id = sh.comment_id
        WHERE sh.workspace_id = i.workspace_id AND sh.issue_id = i.id
          AND sh.from_agent_id = @agent_id
          AND (sh.to_type <> 'agent' OR sh.to_id <> @agent_id)
          AND (sh.run_id = sqlc.arg('run_id')::uuid OR c.source_run_id = sqlc.arg('run_id')::uuid OR sh.created_at > @claimed_at)
    )
)::boolean AS keep
FROM issues i
JOIN issue_statuses st ON st.workspace_id = i.workspace_id AND st.key = i.status_key
WHERE i.workspace_id = @workspace_id AND i.id = @issue_id;

-- name: HasAgentConfigChangedAfter :one
SELECT (
    EXISTS (
        SELECT 1 FROM agent_skills ask
        LEFT JOIN skills sk ON sk.workspace_id = ask.workspace_id AND sk.id = ask.skill_id
        LEFT JOIN skill_files sf ON sf.workspace_id = ask.workspace_id AND sf.skill_id = ask.skill_id
        WHERE ask.workspace_id = @workspace_id AND ask.agent_id = @agent_id
          AND (ask.updated_at > @claimed_at OR (ask.enabled AND (sk.updated_at > @claimed_at OR sf.updated_at > @claimed_at)))
    )
    OR EXISTS (
        SELECT 1 FROM agent_plugins apl
        LEFT JOIN plugins pl ON pl.workspace_id = apl.workspace_id AND pl.id = apl.plugin_id
        WHERE apl.workspace_id = @workspace_id AND apl.agent_id = @agent_id
          AND (apl.updated_at > @claimed_at OR (apl.enabled AND pl.updated_at > @claimed_at))
    )
    OR EXISTS (
        SELECT 1 FROM agent_mcp_servers ams
        LEFT JOIN mcp_servers ms ON ms.workspace_id = ams.workspace_id AND ms.id = ams.mcp_server_id
        WHERE ams.workspace_id = @workspace_id AND ams.agent_id = @agent_id
          AND (ams.updated_at > @claimed_at OR (ams.enabled AND ms.updated_at > @claimed_at))
    )
    OR EXISTS (
        SELECT 1 FROM agent_private_mcp_servers pms
        WHERE pms.workspace_id = @workspace_id AND pms.agent_id = @agent_id
          AND pms.updated_at > @claimed_at
    )
    OR EXISTS (
        SELECT 1 FROM runtimes rt
        JOIN runtime_profiles rp ON rp.workspace_id = rt.workspace_id AND ('prof_' || rp.slug) = rt.cli_kind AND rp.machine_id = rt.machine_id
        WHERE rt.workspace_id = @workspace_id AND rt.id = @runtime_id
          AND rp.updated_at > @claimed_at
    )
)::boolean AS changed;

-- name: LatestTaskDeliveries :many
SELECT DISTINCT ON (r.issue_id) r.issue_id, r.id, r.finished_at, r.branch_name,
 (r.branch_name='' AND COALESCE(r.context_receipt->'daemon_ack'->>'worktree_branch','')<>'')::boolean AS empty_delivery,
 COALESCE((SELECT d.head_sha FROM run_diffs d WHERE d.workspace_id=r.workspace_id AND d.run_id=r.id
 AND d.head_sha <> '' ORDER BY d.cumulative LIMIT 1),'')::text AS head_sha,
 ((r.branch_name='' AND COALESCE(r.context_receipt->'daemon_ack'->>'worktree_branch','')=''
  AND NOT EXISTS (SELECT 1 FROM run_diffs d WHERE d.workspace_id=r.workspace_id AND d.run_id=r.id AND d.head_sha <> '')) OR
 EXISTS (SELECT 1 FROM runs later WHERE later.workspace_id=r.workspace_id AND later.issue_id=r.issue_id
 AND later.status<>'completed' AND later.trigger_kind<>'squad_parallel'
 AND COALESCE(later.finished_at,later.updated_at)>=r.finished_at
 AND (later.branch_name=r.branch_name AND later.branch_name<>'' OR
 later.context_receipt->'daemon_ack'->>'worktree_branch'=r.branch_name OR
 (r.branch_name='' AND COALESCE(later.context_receipt->'daemon_ack'->>'worktree_branch','')<>'') OR
 (later.claimed_at IS NOT NULL AND later.context_receipt->'daemon_ack'->>'worktree_branch' IS NULL))))::boolean AS uncertain
FROM runs r WHERE r.workspace_id = @workspace_id AND r.issue_id = ANY(@issue_ids::uuid[]) AND r.status='completed'
AND r.trigger_kind<>'squad_parallel'
AND (r.branch_name<>'' OR r.context_receipt->'daemon_ack'->>'worktree_branch'<>'' OR r.context_receipt->'daemon_ack'->>'workspace_strategy' IS NULL)
ORDER BY r.issue_id,r.finished_at DESC,r.id DESC;

-- name: ListActiveIssueRuns :many
SELECT DISTINCT ON (r.issue_id) r.issue_id, r.status, COALESCE(a.name, '')::text AS agent_name
FROM runs r
LEFT JOIN agents a ON a.workspace_id = r.workspace_id AND a.id = r.agent_id
WHERE r.workspace_id = @workspace_id
  AND r.issue_id = ANY(@issue_ids::uuid[])
  AND r.status IN ('queued', 'claimed', 'running')
ORDER BY r.issue_id,
  CASE r.status WHEN 'running' THEN 0 WHEN 'claimed' THEN 1 ELSE 2 END,
  r.created_at DESC, r.id DESC;

-- name: RecordRunSilentCheckin :one
UPDATE runs
SET silent_checkin_at = @checked_in_at, silent_checkin_note = @note, updated_at = @checked_in_at
WHERE workspace_id = @workspace_id AND id = @id
RETURNING *;

-- name: ListIssueDescendants :many
WITH RECURSIVE tree AS (
    SELECT i.id, i.number, i.title, 0 AS depth, ARRAY[i.id] AS path
    FROM issues i
    WHERE i.workspace_id = @workspace_id AND i.id = @root_id::uuid
    UNION ALL
    SELECT c.id, c.number, c.title, t.depth + 1 AS depth, t.path || c.id
    FROM issues c
    JOIN tree t ON c.parent_id = t.id
    LEFT JOIN projects p ON p.workspace_id = c.workspace_id AND p.id = c.project_id
    WHERE c.workspace_id = @workspace_id
      AND t.depth < @max_depth::int
      AND NOT (c.id = ANY(t.path))
      AND (
          NOT @filter_visibility::boolean
          OR (NOT EXISTS (SELECT 1 FROM members gm WHERE gm.workspace_id = @workspace_id AND gm.user_id = @viewer_user_id::uuid AND gm.role = 'guest')
              AND (c.project_id IS NULL
                  OR p.visibility IS DISTINCT FROM 'private'
                  OR (p.creator_type = 'member' AND p.creator_id = @viewer_user_id::uuid)
                  OR (p.lead_type = 'member' AND p.lead_id = @viewer_user_id::uuid)))
          OR EXISTS (
              SELECT 1 FROM project_members pm
              WHERE pm.workspace_id = c.workspace_id
                AND pm.project_id = c.project_id
                AND pm.user_id = @viewer_user_id::uuid
          )
      )
)
SELECT id, number, title, depth
FROM tree
ORDER BY depth ASC, number ASC, id ASC
LIMIT @max_issues::int;

-- name: ListRunsForIssues :many
SELECT * FROM runs
WHERE workspace_id = @workspace_id AND issue_id = ANY(@issue_ids::uuid[])
    AND (sqlc.narg(agent_id)::uuid IS NULL OR agent_id = sqlc.narg(agent_id))
    AND (sqlc.arg(filter_status)::text = '' OR status = sqlc.arg(filter_status))
    AND (NOT sqlc.arg(has_cursor)::boolean OR (created_at, id) < (sqlc.arg(after_created_at)::timestamptz, sqlc.arg(after_id)::uuid))
ORDER BY created_at DESC, id DESC
LIMIT sqlc.arg(page_size);

-- name: ListRunUsageSummary :many
SELECT
    u.run_id,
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
    count(CASE WHEN rmp.id IS NOT NULL THEN 1.0::double precision ELSE u.cost_usd END)::bigint AS cost_reported_rows
FROM run_usage u
LEFT JOIN runtime_model_pricing rmp
    ON rmp.workspace_id = u.workspace_id AND rmp.provider = u.provider AND rmp.model = u.model
WHERE u.workspace_id = @workspace_id AND u.run_id = ANY(@run_ids::uuid[])
GROUP BY u.run_id;

-- name: ListIssueHeadersByIDs :many
SELECT id, number, title
FROM issues
WHERE workspace_id = @workspace_id AND id = ANY(@ids::uuid[]);

-- name: IssueHasOtherStartedRun :one
SELECT EXISTS (
    SELECT 1 FROM runs
    WHERE workspace_id = @workspace_id AND issue_id = @issue_id AND id <> @run_id AND started_at IS NOT NULL
);

-- name: ListIssueDoneCheckRuns :many
SELECT id, claimed_at, verification_results FROM runs
WHERE workspace_id = @workspace_id AND issue_id = @issue_id AND claimed_at IS NOT NULL
  AND verification_results @> '[{"source":"issue"}]'::jsonb
ORDER BY claimed_at DESC, id DESC
LIMIT 20;

-- name: GetIssueDoneCheckBaselineRun :one
SELECT id, claimed_at, verification_results FROM runs
WHERE workspace_id = @workspace_id AND issue_id = @issue_id AND claimed_at IS NOT NULL
  AND verification_results @> '[{"baseline":true}]'::jsonb
ORDER BY claimed_at, id
LIMIT 1;

-- name: ListCommentSourceRunIssues :many
SELECT id, issue_id
FROM runs
WHERE workspace_id = @workspace_id
  AND id = ANY(@run_ids::uuid[])
  AND chat_id IS NULL
  AND issue_id IS NOT NULL;
