-- name: ListSkills :many
SELECT id, workspace_id, name, description, source_kind, source_url, source_ref,
       created_by, created_at, updated_at, auto_bind
FROM skills WHERE workspace_id = $1 ORDER BY name, id;

-- name: GetSkill :one
SELECT * FROM skills WHERE workspace_id = $1 AND id = $2;

-- name: GetSkillIDByName :one
SELECT id FROM skills WHERE workspace_id = $1 AND lower(name) = lower(sqlc.arg(name)::text);

-- name: LockSkillByNameForWrite :one
SELECT * FROM skills WHERE workspace_id = $1 AND lower(name) = lower(sqlc.arg(name)::text)
FOR UPDATE;

-- name: LockSkillForWrite :one
SELECT * FROM skills WHERE workspace_id = $1 AND id = $2 FOR UPDATE;

-- name: LockSkillForBinding :one
SELECT id FROM skills WHERE workspace_id = $1 AND id = $2 FOR SHARE;

-- name: LockAgentForSkillBinding :one
SELECT id FROM agents WHERE workspace_id = $1 AND id = $2 FOR SHARE;

-- name: InsertSkill :one
INSERT INTO skills (workspace_id, name, description, content, source_kind, source_url, source_ref,
                    auto_bind, created_by, created_at, updated_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $10)
ON CONFLICT (workspace_id, lower(name)) DO NOTHING
RETURNING *;

-- name: UpdateSkill :one
UPDATE skills SET name = $3, description = $4, content = $5, source_kind = $6,
                  source_url = $7, source_ref = $8, auto_bind = $9,
                  updated_at = GREATEST(sqlc.arg(updated_at)::timestamptz, updated_at + interval '1 microsecond')
WHERE workspace_id = $1 AND id = $2
RETURNING *;

-- name: TouchSkill :exec
UPDATE skills SET updated_at = GREATEST(sqlc.arg(updated_at)::timestamptz, updated_at + interval '1 microsecond')
WHERE workspace_id = $1 AND id = $2;

-- name: DeleteSkill :exec
DELETE FROM skills WHERE workspace_id = $1 AND id = $2;

-- name: ListSkillFiles :many
SELECT * FROM skill_files WHERE workspace_id = $1 AND skill_id = $2 ORDER BY rel_path;

-- name: ListSkillFilesBySkillIDs :many
SELECT * FROM skill_files
WHERE workspace_id = @workspace_id AND skill_id = ANY(@skill_ids::uuid[])
ORDER BY skill_id, rel_path;

-- name: UpsertSkillFile :one
INSERT INTO skill_files (workspace_id, skill_id, rel_path, content, size_bytes, created_at, updated_at)
VALUES ($1, $2, $3, $4, $5, $6, $6)
ON CONFLICT (skill_id, rel_path) DO UPDATE SET content = excluded.content,
    size_bytes = excluded.size_bytes, updated_at = excluded.updated_at
WHERE skill_files.workspace_id = excluded.workspace_id
RETURNING *;

-- name: DeleteSkillFiles :exec
DELETE FROM skill_files WHERE workspace_id = $1 AND skill_id = $2;

-- name: DeleteSkillFile :execrows
DELETE FROM skill_files WHERE workspace_id = $1 AND skill_id = $2 AND rel_path = $3;

-- name: ListAgentSkillBindings :many
SELECT sqlc.embed(b), s.name, s.description, s.source_kind, s.auto_bind
FROM agent_skills b
JOIN skills s ON s.workspace_id = b.workspace_id AND s.id = b.skill_id
WHERE b.workspace_id = $1 AND b.agent_id = $2 ORDER BY s.name, s.id;

-- name: ListAutoBindSkillIDs :many
SELECT id FROM skills
WHERE workspace_id = $1 AND auto_bind = true
ORDER BY lower(name), id;

-- name: ListEnabledAgentSkills :many
SELECT s.* FROM agent_skills b
JOIN skills s ON s.workspace_id = b.workspace_id AND s.id = b.skill_id
WHERE b.workspace_id = $1 AND b.agent_id = $2 AND b.enabled ORDER BY s.name, s.id;

-- name: UpsertAgentSkill :one
INSERT INTO agent_skills (workspace_id, agent_id, skill_id, enabled, created_at, updated_at)
VALUES ($1, $2, $3, $4, $5, $5)
ON CONFLICT (agent_id, skill_id) DO UPDATE SET enabled = excluded.enabled, updated_at = excluded.updated_at
WHERE agent_skills.workspace_id = excluded.workspace_id
RETURNING *;

-- name: DeleteAgentSkill :execrows
DELETE FROM agent_skills WHERE workspace_id = $1 AND agent_id = $2 AND skill_id = $3;

-- name: DeleteSkillBindings :exec
DELETE FROM agent_skills WHERE workspace_id = $1 AND skill_id = $2;

-- name: ListSkillCatalogHints :many
SELECT id, name, description FROM skills
WHERE workspace_id = $1 ORDER BY name, id LIMIT 200;
