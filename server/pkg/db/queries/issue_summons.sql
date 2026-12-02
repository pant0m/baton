-- name: CreateIssueSummon :one
INSERT INTO issue_summons (workspace_id, issue_id, chat_id, initial_run_id, target_type, target_id, summoned_by, prompt_preview, created_at)
VALUES (@workspace_id, @issue_id, @chat_id, @initial_run_id, @target_type, @target_id, @summoned_by, @prompt_preview, @created_at)
RETURNING *;

-- name: ListIssueSummons :many
SELECT sqlc.embed(s), c.title AS chat_title, r.id AS latest_run_id,
    COALESCE(r.status, '')::text AS latest_run_status
FROM issue_summons s
JOIN chats c ON c.workspace_id = s.workspace_id AND c.id = s.chat_id
LEFT JOIN runs r ON r.workspace_id = c.workspace_id AND r.id = (
    SELECT latest.id FROM runs latest
    WHERE latest.workspace_id = c.workspace_id AND latest.chat_id = c.id
    ORDER BY latest.created_at DESC, latest.id DESC LIMIT 1
)
WHERE s.workspace_id = @workspace_id AND s.issue_id = @issue_id
    AND c.doc_id IS NULL AND (c.visibility = 'workspace' OR c.owner_user_id = sqlc.narg(viewer_id)::uuid)
ORDER BY s.created_at DESC, s.id DESC;

-- name: DeleteIssueSummons :exec
DELETE FROM issue_summons WHERE workspace_id = @workspace_id AND issue_id = @issue_id;

-- name: DeleteChatSummons :exec
DELETE FROM issue_summons WHERE workspace_id = @workspace_id AND chat_id = @chat_id;

-- name: ListVisibleIssueSummonLinks :many
SELECT s.id, c.id AS chat_id, r.id AS latest_run_id, s.initial_run_id
FROM issue_summons s
JOIN chats c ON c.workspace_id = s.workspace_id AND c.id = s.chat_id
LEFT JOIN runs r ON r.workspace_id = c.workspace_id AND r.id = (
    SELECT latest.id FROM runs latest
    WHERE latest.workspace_id = c.workspace_id AND latest.chat_id = c.id
    ORDER BY latest.created_at DESC, latest.id DESC LIMIT 1
)
WHERE s.workspace_id = @workspace_id AND s.issue_id = @issue_id AND s.id = ANY(@summon_ids::uuid[])
    AND c.doc_id IS NULL AND (c.visibility = 'workspace' OR c.owner_user_id = sqlc.narg(viewer_id)::uuid);
