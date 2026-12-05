-- name: GetLatestSkillRevision :one
SELECT revision, content_sha256 FROM skill_revisions
WHERE workspace_id = $1 AND skill_id = $2
ORDER BY revision DESC
LIMIT 1;

-- name: InsertSkillRevision :exec
INSERT INTO skill_revisions (
    workspace_id, skill_id, revision, source_kind, name, description, content, files,
    content_sha256, created_by_type, created_by_id, created_at
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12);

-- name: ListSkillRevisions :many
SELECT id, revision, source_kind, name, description,
       jsonb_array_length(files)::integer AS file_count,
       content_sha256, created_by_type, created_by_id, created_at
FROM skill_revisions
WHERE workspace_id = $1 AND skill_id = $2
ORDER BY revision DESC;

-- name: GetSkillRevision :one
SELECT * FROM skill_revisions
WHERE workspace_id = $1 AND skill_id = $2 AND revision = $3;

-- name: DeleteSkillRevisions :exec
DELETE FROM skill_revisions WHERE workspace_id = $1 AND skill_id = $2;
