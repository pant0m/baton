-- name: ListIssueReactionsByIssues :many
SELECT * FROM issue_reactions
WHERE workspace_id = @workspace_id AND issue_id = ANY(@issue_ids::uuid[])
ORDER BY issue_id, created_at ASC, id ASC;

-- name: InsertIssueReaction :exec
INSERT INTO issue_reactions (workspace_id, issue_id, actor_type, actor_id, emoji, created_at)
VALUES (@workspace_id, @issue_id, @actor_type, @actor_id, @emoji, @created_at)
ON CONFLICT (workspace_id, issue_id, actor_type, actor_id, emoji) DO NOTHING;

-- name: DeleteIssueReaction :execrows
DELETE FROM issue_reactions
WHERE workspace_id = @workspace_id
  AND issue_id = @issue_id
  AND actor_type = @actor_type
  AND actor_id = @actor_id
  AND emoji = @emoji;

-- name: DeleteIssueReactionsByIssue :exec
DELETE FROM issue_reactions
WHERE workspace_id = @workspace_id AND issue_id = @issue_id;
