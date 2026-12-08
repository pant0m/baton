-- name: CreateChat :one
INSERT INTO chats (workspace_id, owner_user_id, agent_id, title, visibility, auto_mode, created_at, updated_at,
    issue_creation, issue_creation_project_id, title_is_automatic)
VALUES (@workspace_id, @owner_user_id, @agent_id, @title, @visibility, @auto_mode, @created_at, @created_at,
    @issue_creation, sqlc.narg(issue_creation_project_id), @title_is_automatic)
RETURNING *;

-- name: ListChats :many
SELECT sqlc.embed(chats), (
    SELECT count(*) FROM wakeups w
    WHERE w.workspace_id = chats.workspace_id AND w.chat_id = chats.id AND w.status = 'pending'
)::bigint AS pending_wakeups,
    states.pinned_at,
    EXISTS (
        SELECT 1 FROM runs r
        WHERE r.workspace_id = chats.workspace_id AND r.chat_id = chats.id AND r.status IN ('claimed', 'running')
    ) AS running,
    EXISTS (
        SELECT 1 FROM chat_messages m WHERE m.workspace_id = chats.workspace_id AND m.chat_id = chats.id
            AND m.role = 'assistant' AND m.status = 'committed' AND m.withdrawn_at IS NULL
            AND (states.last_read_at IS NULL OR (m.created_at, m.turn_seq) > (states.last_read_at, states.last_read_turn_seq))
    ) AS unread
FROM chats
LEFT JOIN chat_user_states states ON states.workspace_id = chats.workspace_id AND states.chat_id = chats.id
    AND states.user_id = @owner_user_id
WHERE chats.workspace_id = @workspace_id
    AND doc_id IS NULL
    AND (
        (@visibility_filter::text = '' AND (visibility = 'workspace' OR owner_user_id = @owner_user_id))
        OR (@visibility_filter::text = 'private' AND visibility = 'private' AND owner_user_id = @owner_user_id)
        OR (@visibility_filter::text = 'workspace' AND visibility = 'workspace')
    )
    AND (@include_archived::boolean OR archived_at IS NULL)
    AND (NOT @has_cursor::boolean
        OR (COALESCE(states.pinned_at, '-infinity'), chats.updated_at, chats.id) <
            (COALESCE(sqlc.narg(after_pinned_at)::timestamptz, '-infinity'), @after_updated_at::timestamptz, @after_id::uuid))
ORDER BY COALESCE(states.pinned_at, '-infinity') DESC, chats.updated_at DESC, chats.id DESC LIMIT @page_size;

-- name: GetChat :one
SELECT * FROM chats
WHERE chats.workspace_id = @workspace_id
    AND (chats.doc_id IS NULL AND (chats.visibility = 'workspace' OR chats.owner_user_id = @owner_user_id) OR chats.doc_thread_id IS NOT NULL AND EXISTS (SELECT 1 FROM doc_readers dr WHERE dr.workspace_id=chats.workspace_id AND dr.doc_id=chats.doc_id AND dr.user_id = @owner_user_id))
    AND id = @id;

-- name: GetChatInternal :one
SELECT * FROM chats WHERE workspace_id = @workspace_id AND id = @id;

-- name: LockChat :one
SELECT * FROM chats
WHERE doc_id IS NULL AND workspace_id = @workspace_id
    AND (visibility = 'workspace' OR owner_user_id = @owner_user_id)
    AND id = @id
FOR UPDATE;

-- name: LockChatInternal :one
SELECT * FROM chats WHERE workspace_id = @workspace_id AND id = @id FOR UPDATE;

-- name: LockChatForRunStop :one
SELECT * FROM chats
WHERE chats.workspace_id = @workspace_id AND chats.id = @id
    AND (
        chats.doc_id IS NULL AND (chats.visibility = 'workspace' OR chats.owner_user_id = @owner_user_id)
        OR chats.doc_thread_id IS NOT NULL AND EXISTS (
            SELECT 1 FROM doc_readers dr
            WHERE dr.workspace_id = chats.workspace_id AND dr.doc_id = chats.doc_id AND dr.user_id = @owner_user_id
        )
    )
FOR UPDATE;

-- name: UpdateChatSettings :one
UPDATE chats
SET title = @title, visibility = @visibility, auto_mode = @auto_mode, updated_at = @updated_at,
    title_is_automatic = title_is_automatic AND NOT @manual_title::boolean
WHERE workspace_id = @workspace_id AND id = @id
    AND (owner_user_id = @actor_user_id OR (visibility = 'workspace' AND @can_manage_shared::boolean))
RETURNING *;

-- name: SetChatAutomaticTitle :one
UPDATE chats SET title = @new_title, title_is_automatic = false
WHERE workspace_id = @workspace_id AND id = @id AND title_is_automatic AND title = @old_title
    AND archived_at IS NULL AND doc_id IS NULL
RETURNING *;

-- name: SetChatArchivedAt :one
UPDATE chats SET archived_at = @archived_at, updated_at = @updated_at
WHERE workspace_id = @workspace_id AND id = @id
    AND (owner_user_id = @owner_user_id OR (visibility = 'workspace' AND @can_manage_shared::boolean))
RETURNING *;

-- name: NextChatTurnSeq :one
UPDATE chats SET next_turn_seq = next_turn_seq + 1, updated_at = @updated_at
WHERE workspace_id = @workspace_id
    AND (visibility = 'workspace' OR owner_user_id = @owner_user_id)
    AND id = @id AND archived_at IS NULL
RETURNING next_turn_seq;

-- name: SetChatPendingDraftRecovery :one
UPDATE chats SET pending_draft_recovery = $4, updated_at = $5
WHERE workspace_id = $1 AND (visibility = 'workspace' OR owner_user_id = $2) AND id = $3
RETURNING *;

-- name: ClearChatPendingDraftRecovery :exec
UPDATE chats SET pending_draft_recovery = NULL
WHERE workspace_id = @workspace_id
    AND (visibility = 'workspace' OR owner_user_id = @owner_user_id)
    AND id = @id
    AND pending_draft_recovery->>'run_id' = CAST(sqlc.arg(run_id)::uuid AS text);

-- name: DeleteChat :exec
DELETE FROM chats
WHERE workspace_id = @workspace_id AND id = @id
    AND (owner_user_id = @owner_user_id OR (visibility = 'workspace' AND @can_manage_shared::boolean));

-- name: InsertChatMessage :one
INSERT INTO chat_messages (
    workspace_id, chat_id, turn_seq, role, author_type, author_id, body, run_id, steered_run_id,
    client_op_id, status, created_at, updated_at, wakeup_id
)
VALUES (
    @workspace_id, @chat_id, @turn_seq, @role, @author_type, @author_id, @body, @run_id, @steered_run_id,
    @client_op_id, @status, @created_at, @created_at, sqlc.narg(wakeup_id)
)
RETURNING *;

-- name: SetChatMessageRun :one
UPDATE chat_messages SET run_id = @run_id, updated_at = @updated_at
WHERE workspace_id = @workspace_id AND chat_id = @chat_id AND id = @id AND role = 'user'
RETURNING *;

-- name: GetChatMessageInternal :one
SELECT * FROM chat_messages
WHERE workspace_id = @workspace_id AND chat_id = @chat_id AND id = @id AND withdrawn_at IS NULL;

-- name: SetChatIssueReceipt :one
UPDATE chat_messages SET published_issue_id = @issue_id, updated_at = @updated_at
WHERE workspace_id = @workspace_id AND chat_id = @chat_id AND id = @id AND withdrawn_at IS NULL
    AND published_issue_id IS NOT DISTINCT FROM sqlc.narg('previous_issue_id')::uuid
RETURNING *;

-- name: GetOwnedChatIssueReceipt :one
SELECT m.published_issue_id, (m.published_issue_id IS NOT NULL AND i.id IS NULL)::boolean AS issue_deleted
FROM chats c JOIN chat_messages m
    ON m.workspace_id = c.workspace_id AND m.chat_id = c.id
LEFT JOIN issues i ON i.workspace_id = m.workspace_id AND i.id = m.published_issue_id
WHERE c.workspace_id = @workspace_id
    AND (c.visibility = 'workspace' OR c.owner_user_id = @owner_user_id)
    AND c.doc_id IS NULL AND c.id = @chat_id
    AND m.id = @message_id AND m.withdrawn_at IS NULL;

-- name: GetChatMessageByClientOpID :one
SELECT * FROM chat_messages
WHERE workspace_id = @workspace_id AND chat_id = @chat_id AND author_id = @author_id AND client_op_id = @client_op_id;

-- name: ListChatMessages :many
WITH eligible AS NOT MATERIALIZED (
    SELECT m.* FROM chats c
    JOIN chat_messages m ON m.workspace_id = c.workspace_id AND m.chat_id = c.id
    WHERE c.workspace_id = $1 AND (c.doc_id IS NULL AND (c.visibility = 'workspace' OR c.owner_user_id = $2) OR c.doc_thread_id IS NOT NULL AND EXISTS (SELECT 1 FROM doc_readers dr WHERE dr.workspace_id=c.workspace_id AND dr.doc_id=c.doc_id AND dr.user_id=$2)) AND c.id = $3
        AND m.withdrawn_at IS NULL
        AND (sqlc.narg(before_turn_seq)::bigint IS NULL OR m.turn_seq < sqlc.narg(before_turn_seq))
)
SELECT m.* FROM eligible m
WHERE m.turn_seq >= (
    SELECT min(page.turn_seq)
    FROM (SELECT e.turn_seq FROM eligible e ORDER BY e.turn_seq DESC LIMIT @page_size) page
)
ORDER BY m.turn_seq DESC, m.created_at DESC, m.id DESC;

-- Within one turn the prompt sorts before the reply even when both carry the same timestamp.
-- name: ListChatMessagesUpToTurnSeqInternal :many
SELECT recent.* FROM (
    SELECT * FROM chat_messages
    WHERE workspace_id = @workspace_id AND chat_id = @chat_id AND turn_seq <= @turn_seq
        AND withdrawn_at IS NULL AND (steered_run_id IS NULL OR steered_run_id = @run_id OR status = 'committed')
    ORDER BY turn_seq DESC, created_at DESC, (role = 'assistant') DESC, id DESC LIMIT 40
) recent
ORDER BY turn_seq ASC, created_at ASC, (role = 'assistant') ASC, id ASC;

-- name: ListChatDeltaMessagesInternal :many
SELECT recent.* FROM (
    SELECT m.* FROM chat_messages m
    LEFT JOIN runs r ON r.workspace_id = m.workspace_id AND r.id = COALESCE(m.steered_run_id, m.run_id)
    WHERE m.workspace_id = @workspace_id
        AND m.chat_id = @chat_id
        AND m.turn_seq > @after_turn_seq
        AND m.turn_seq <= @up_to_turn_seq
        AND m.id <> @trigger_message_id
        AND m.withdrawn_at IS NULL
        AND m.status = 'committed'
        AND (r.id IS NULL OR r.agent_id <> @agent_id OR r.runtime_id IS DISTINCT FROM sqlc.arg('runtime_id')::uuid)
    ORDER BY m.turn_seq DESC, m.created_at DESC, (m.role = 'assistant') DESC, m.id DESC LIMIT 40
) recent
ORDER BY turn_seq ASC, created_at ASC, (role = 'assistant') ASC, id ASC;

-- name: UpsertAssistantChatMessage :one
INSERT INTO chat_messages (
    workspace_id, chat_id, turn_seq, role, author_type, author_id, body, run_id, status, created_at, updated_at
)
VALUES (@workspace_id, @chat_id, @turn_seq, 'assistant', 'agent', @author_id, @body, @run_id, @status, @created_at, @created_at)
ON CONFLICT (workspace_id, run_id) WHERE role = 'assistant' AND run_id IS NOT NULL DO UPDATE
SET body = excluded.body, status = excluded.status, updated_at = excluded.updated_at
WHERE chat_messages.chat_id = excluded.chat_id
RETURNING *;

-- name: WithdrawUnansweredChatMessagesForRun :many
WITH withdrawn AS (
    UPDATE chat_messages m
    SET withdrawn_at = @updated_at, updated_at = @updated_at, status = 'cancelled',
        run_id = COALESCE(m.steered_run_id, r.retry_of_run_id, r.id)
    FROM runs r
    WHERE r.workspace_id = m.workspace_id AND r.chat_id = m.chat_id AND r.id = @run_id
        AND m.workspace_id = @workspace_id AND m.chat_id = @chat_id AND m.role = 'user'
        AND m.withdrawn_at IS NULL
        AND (m.run_id = @run_id OR (m.run_id IS NULL AND m.steered_run_id = @run_id))
        AND NOT EXISTS (
            SELECT 1 FROM chat_messages a
            WHERE a.workspace_id = m.workspace_id AND a.chat_id = m.chat_id AND a.run_id = @run_id AND a.role = 'assistant'
        )
    RETURNING m.*
)
SELECT * FROM withdrawn ORDER BY turn_seq ASC, created_at ASC, id ASC;

-- name: DeleteChatMessages :exec
DELETE FROM chat_messages WHERE workspace_id = @workspace_id AND chat_id = @chat_id;

-- name: GetAgentChatSession :one
SELECT * FROM agent_chat_sessions
WHERE workspace_id = @workspace_id AND chat_id = @chat_id
    AND agent_id = @agent_id AND runtime_id = @runtime_id;

-- name: UpsertAgentChatSession :exec
INSERT INTO agent_chat_sessions (
    workspace_id, chat_id, owner_user_id, agent_id, runtime_id, session_id, synced_turn_seq, updated_at
)
VALUES (
    @workspace_id, @chat_id, @owner_user_id, @agent_id, @runtime_id, @session_id, @synced_turn_seq, @updated_at
)
ON CONFLICT (chat_id, agent_id, runtime_id) DO UPDATE
SET session_id = excluded.session_id,
    synced_turn_seq = CASE
        WHEN agent_chat_sessions.session_id = excluded.session_id
        THEN GREATEST(agent_chat_sessions.synced_turn_seq, excluded.synced_turn_seq)
        ELSE excluded.synced_turn_seq
    END,
    updated_at = excluded.updated_at
WHERE agent_chat_sessions.workspace_id = excluded.workspace_id;

-- name: DeleteAgentChatSessionForRuntime :exec
DELETE FROM agent_chat_sessions
WHERE workspace_id = @workspace_id AND chat_id = @chat_id AND agent_id = @agent_id AND runtime_id = @runtime_id;

-- name: DeleteAgentChatSession :exec
DELETE FROM agent_chat_sessions WHERE workspace_id = @workspace_id AND chat_id = @chat_id;

-- name: DeleteAgentChatSessionsByRuntime :exec
DELETE FROM agent_chat_sessions WHERE workspace_id = @workspace_id AND runtime_id = @runtime_id;

-- name: ListChatMessagesForRun :many
WITH eligible AS NOT MATERIALIZED (
    SELECT m.* FROM chat_messages m
    WHERE m.workspace_id = @workspace_id AND m.chat_id = @chat_id
        AND m.withdrawn_at IS NULL
        AND (sqlc.narg(before_turn_seq)::bigint IS NULL OR m.turn_seq < sqlc.narg(before_turn_seq))
)
SELECT m.* FROM eligible m
WHERE m.turn_seq >= (
    SELECT min(page.turn_seq)
    FROM (SELECT e.turn_seq FROM eligible e ORDER BY e.turn_seq DESC LIMIT @page_size) page
)
ORDER BY m.turn_seq DESC, m.created_at DESC, (m.role = 'assistant') DESC, m.id DESC;

-- name: WithdrawSilentCheckinChatMessages :many
UPDATE chat_messages
SET withdrawn_at = @updated_at, updated_at = @updated_at
WHERE workspace_id = @workspace_id AND chat_id = @chat_id AND run_id = @run_id
    AND role = 'user' AND wakeup_id IS NOT NULL AND withdrawn_at IS NULL
RETURNING *;
