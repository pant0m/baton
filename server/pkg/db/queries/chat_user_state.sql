-- name: GetChatSummary :one
SELECT
    count(*) FILTER (WHERE EXISTS (
        SELECT 1 FROM chat_messages m WHERE m.workspace_id = c.workspace_id AND m.chat_id = c.id
            AND m.role = 'assistant' AND m.status = 'committed' AND m.withdrawn_at IS NULL
            AND (states.last_read_at IS NULL OR (m.created_at, m.turn_seq) > (states.last_read_at, states.last_read_turn_seq))
    )) AS unread_count,
    count(*) FILTER (WHERE EXISTS (
        SELECT 1 FROM runs r WHERE r.workspace_id = c.workspace_id AND r.chat_id = c.id
            AND r.status IN ('claimed', 'running')
    )) AS running_count
FROM chats c
LEFT JOIN chat_user_states states ON states.workspace_id = c.workspace_id AND states.chat_id = c.id
    AND states.user_id = @user_id
WHERE c.workspace_id = @workspace_id AND c.archived_at IS NULL AND c.doc_id IS NULL
    AND (c.visibility = 'workspace' OR c.owner_user_id = @user_id);

-- name: LatestUnreadChatReply :one
SELECT m.id
FROM chat_messages m
LEFT JOIN chat_user_states states ON states.workspace_id = m.workspace_id AND states.chat_id = m.chat_id
    AND states.user_id = @user_id
WHERE m.workspace_id = @workspace_id AND m.chat_id = @chat_id
    AND m.role = 'assistant' AND m.status = 'committed' AND m.withdrawn_at IS NULL
    AND (states.last_read_at IS NULL OR (m.created_at, m.turn_seq) > (states.last_read_at, states.last_read_turn_seq))
ORDER BY m.created_at DESC, m.turn_seq DESC, m.id DESC LIMIT 1;

-- name: MarkChatRead :execrows
INSERT INTO chat_user_states (workspace_id, chat_id, user_id, last_read_at, last_read_turn_seq)
VALUES (@workspace_id, @chat_id, @user_id, @last_read_at, @last_read_turn_seq)
ON CONFLICT (workspace_id, chat_id, user_id) DO UPDATE
SET last_read_at = EXCLUDED.last_read_at, last_read_turn_seq = EXCLUDED.last_read_turn_seq
WHERE chat_user_states.last_read_at IS NULL
    OR (chat_user_states.last_read_at, chat_user_states.last_read_turn_seq) < (EXCLUDED.last_read_at, EXCLUDED.last_read_turn_seq);

-- name: SetChatPinned :execrows
INSERT INTO chat_user_states (workspace_id, chat_id, user_id, pinned_at)
VALUES (@workspace_id, @chat_id, @user_id, @pinned_at)
ON CONFLICT (workspace_id, chat_id, user_id) DO UPDATE SET pinned_at = EXCLUDED.pinned_at
WHERE (chat_user_states.pinned_at IS NULL) <> (EXCLUDED.pinned_at IS NULL);

-- name: DeleteChatUserStates :exec
DELETE FROM chat_user_states WHERE workspace_id = @workspace_id AND chat_id = @chat_id;
