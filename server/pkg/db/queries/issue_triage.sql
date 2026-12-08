-- name: UpsertIssueSubscribers :exec
INSERT INTO issue_subscribers (workspace_id, issue_id, user_id, created_at, subscribed_by_agent_id)
SELECT @workspace_id, @issue_id, uid, @created_at, sqlc.narg(subscribed_by_agent_id)
FROM unnest(@user_ids::uuid[]) AS uid
ON CONFLICT (workspace_id, issue_id, user_id) DO NOTHING;

-- name: DeleteIssueSubscriber :execrows
DELETE FROM issue_subscribers
WHERE workspace_id = @workspace_id AND issue_id = @issue_id AND user_id = @user_id;

-- name: ListIssueSubscribersForIssues :many
SELECT s.issue_id, s.user_id, s.subscribed_by_agent_id
FROM issue_subscribers s
JOIN members m ON m.workspace_id = s.workspace_id AND m.user_id = s.user_id
WHERE s.workspace_id = @workspace_id AND s.issue_id = ANY(@issue_ids::uuid[])
ORDER BY s.issue_id, s.created_at ASC, s.user_id ASC;

-- name: DeleteIssueSubscribersByIssue :exec
DELETE FROM issue_subscribers
WHERE workspace_id = @workspace_id AND issue_id = @issue_id;

-- name: DeleteIssueSubscribersForProjectUser :exec
DELETE FROM issue_subscribers
WHERE issue_subscribers.workspace_id = @workspace_id
  AND issue_subscribers.user_id = @user_id
  AND issue_subscribers.issue_id IN (
      SELECT i.id FROM issues i WHERE i.workspace_id = @workspace_id AND i.project_id = @project_id::uuid
  );

-- name: UpsertIssueRead :one
INSERT INTO issue_reads (workspace_id, issue_id, user_id, last_read_at)
VALUES (@workspace_id, @issue_id, @user_id, @now)
ON CONFLICT (workspace_id, issue_id, user_id)
DO UPDATE SET last_read_at = GREATEST(issue_reads.last_read_at, EXCLUDED.last_read_at)
RETURNING last_read_at;

-- name: ListIssueReadsForUser :many
SELECT issue_id, last_read_at
FROM issue_reads
WHERE workspace_id = @workspace_id AND user_id = @user_id AND issue_id = ANY(@issue_ids::uuid[]);

-- name: ListIssueReadsForUsers :many
SELECT user_id, last_read_at
FROM issue_reads
WHERE workspace_id = @workspace_id AND issue_id = @issue_id AND user_id = ANY(@user_ids::uuid[]);

-- name: DeleteIssueReadsByIssue :exec
DELETE FROM issue_reads
WHERE workspace_id = @workspace_id AND issue_id = @issue_id;

-- name: ListIssueNumbersByIDs :many
SELECT id, number
FROM issues
WHERE workspace_id = @workspace_id AND id = ANY(@ids::uuid[]);

-- name: SetIssueDuplicate :one
UPDATE issues
SET duplicate_of_id = sqlc.narg(duplicate_of_id),
    status_key = @status_key,
    position = @position,
    updated_at = @updated_at
WHERE workspace_id = @workspace_id AND id = @id
RETURNING *;

-- name: ClearIssueDuplicatesPointingTo :exec
UPDATE issues
SET duplicate_of_id = NULL, updated_at = @updated_at
WHERE workspace_id = @workspace_id AND duplicate_of_id = @duplicate_of_id::uuid;

-- name: WouldCreateIssueDuplicateCycle :one
WITH RECURSIVE chain AS (
    SELECT i.id, i.duplicate_of_id FROM issues i WHERE i.workspace_id = @workspace_id AND i.id = @canonical_id::uuid
    UNION
    SELECT n.id, n.duplicate_of_id FROM issues n JOIN chain c ON n.id = c.duplicate_of_id
    WHERE n.workspace_id = @workspace_id
)
SELECT EXISTS (SELECT 1 FROM chain WHERE id = @issue_id::uuid);

-- name: ListIssueDuplicatesPointingToIssues :many
SELECT id, duplicate_of_id, number, title, status_key, project_id, is_private
FROM (
    SELECT i.id, i.duplicate_of_id, i.number, i.title, i.status_key, i.project_id,
           COALESCE(p.visibility = 'private', false)::boolean AS is_private,
           ROW_NUMBER() OVER (PARTITION BY i.duplicate_of_id ORDER BY i.number ASC, i.id ASC) AS rn
    FROM issues i
    LEFT JOIN projects p ON p.workspace_id = i.workspace_id AND p.id = i.project_id
    WHERE i.workspace_id = @workspace_id AND i.duplicate_of_id = ANY(@issue_ids::uuid[])
) ranked
WHERE rn <= 200
ORDER BY duplicate_of_id, number ASC, id ASC;
