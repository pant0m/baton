-- name: ListCommentReactionsByComments :many
SELECT * FROM comment_reactions
WHERE workspace_id = @workspace_id AND comment_id = ANY(@comment_ids::uuid[])
ORDER BY comment_id, created_at ASC, id ASC;

-- name: InsertCommentReaction :exec
INSERT INTO comment_reactions (workspace_id, issue_id, comment_id, user_id, emoji, created_at)
VALUES (@workspace_id, @issue_id, @comment_id, @user_id, @emoji, @created_at)
ON CONFLICT (comment_id, user_id, emoji) DO NOTHING;

-- name: DeleteCommentReaction :execrows
DELETE FROM comment_reactions
WHERE workspace_id = @workspace_id AND comment_id = @comment_id AND user_id = @user_id AND emoji = @emoji;

-- name: DeleteCommentReactionsByComment :exec
DELETE FROM comment_reactions
WHERE workspace_id = @workspace_id AND comment_id = @comment_id;

-- name: DeleteCommentReactionsByIssue :exec
DELETE FROM comment_reactions
WHERE workspace_id = @workspace_id AND issue_id = @issue_id;
