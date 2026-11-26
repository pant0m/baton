-- name: CreateMember :one
INSERT INTO members (workspace_id, user_id, role)
VALUES ($1, $2, $3)
RETURNING *;

-- name: GetMember :one
SELECT * FROM members
WHERE workspace_id = $1
  AND user_id = $2;
