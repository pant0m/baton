-- name: CreateMember :one
INSERT INTO members (workspace_id, user_id, role)
VALUES ($1, $2, $3)
RETURNING *;

-- name: GetMember :one
SELECT * FROM members
WHERE workspace_id = $1
  AND user_id = $2;

-- name: ListWorkspaceMembers :many
SELECT m.user_id, u.name, u.email, m.role
FROM members m
JOIN users u ON u.id = m.user_id
WHERE m.workspace_id = @workspace_id
ORDER BY lower(u.name), m.user_id
LIMIT sqlc.arg(limit_rows);

-- name: LockPinMember :one
SELECT user_id FROM members
WHERE workspace_id = $1 AND user_id = $2
FOR UPDATE;
