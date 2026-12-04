-- A delivered steer belongs to the turn it interrupted, even with a higher sequence.
-- name: GetLatestChatTurnMessage :one
SELECT * FROM chat_messages
WHERE workspace_id = @workspace_id AND chat_id = @chat_id AND withdrawn_at IS NULL
    AND (steered_run_id IS NULL OR run_id IS NOT NULL)
ORDER BY turn_seq DESC, (role = 'assistant') DESC, created_at DESC, id DESC LIMIT 1;

-- name: GetChatAssistUserBody :one
SELECT m.body FROM chat_messages m
WHERE m.workspace_id = @workspace_id AND m.chat_id = @chat_id
    AND m.role = 'user' AND m.author_type = 'member' AND m.withdrawn_at IS NULL AND m.wakeup_id IS NULL
    AND (
        (m.turn_seq <= @turn_seq AND (m.steered_run_id IS NULL OR m.run_id IS NOT NULL))
        OR (m.steered_run_id = sqlc.narg(run_id) AND EXISTS (
            SELECT 1 FROM run_inputs i WHERE i.workspace_id = m.workspace_id AND i.run_id = m.steered_run_id
                AND i.source_chat_message_id = m.id AND i.status = 'delivered'
        ))
    )
ORDER BY m.turn_seq DESC, m.created_at DESC, m.id DESC LIMIT 1;

-- name: SetChatAssistFollowUps :one
UPDATE chat_messages
SET assist_follow_ups = @suggestions
WHERE workspace_id = @workspace_id AND chat_id = @chat_id AND id = @id
    AND role = 'assistant' AND status = 'committed' AND withdrawn_at IS NULL
    AND assist_follow_ups IS NOT DISTINCT FROM sqlc.narg(previous)::jsonb
RETURNING *;
