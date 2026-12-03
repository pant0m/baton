-- A delivered steer belongs to the turn it interrupted, even with a higher sequence.
-- name: ListLatestChatTurnMessages :many
SELECT * FROM chat_messages
WHERE workspace_id = @workspace_id AND chat_id = @chat_id AND withdrawn_at IS NULL
    AND (steered_run_id IS NULL OR run_id IS NOT NULL)
ORDER BY turn_seq DESC, (role = 'assistant') DESC, created_at DESC, id DESC LIMIT 2;
