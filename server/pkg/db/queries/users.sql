-- name: CreateUser :one
INSERT INTO users (email, name)
VALUES ($1, $2)
RETURNING *;

-- name: GetUserByEmail :one
SELECT * FROM users
WHERE email = $1;

-- name: GetUserByID :one
SELECT * FROM users
WHERE id = $1;

-- name: UpdateUserName :one
UPDATE users
SET name = $2
WHERE id = $1
RETURNING *;

-- name: UpdateUserAboutMe :one
UPDATE users
SET about_me = $2
WHERE id = $1
RETURNING *;

-- name: UpdateUserAvatar :one
UPDATE users
SET avatar = $2
WHERE id = $1
RETURNING *;

-- name: UpdateUserNotificationPreferences :one
UPDATE users
SET notification_preferences = $2
WHERE id = $1
RETURNING *;
