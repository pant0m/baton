-- name: ListSquads :many
SELECT * FROM squads
WHERE workspace_id = @workspace_id AND (@include_archived::boolean OR archived_at IS NULL)
ORDER BY lower(name), id;

-- name: GetSquad :one
SELECT * FROM squads WHERE workspace_id = @workspace_id AND id = @id;

-- name: ListSquadsByIDs :many
SELECT * FROM squads WHERE workspace_id = @workspace_id AND id = ANY(@ids::uuid[]);

-- name: LockSquadsForWrite :many
SELECT * FROM squads WHERE workspace_id = @workspace_id AND id = ANY(@ids::uuid[])
ORDER BY id FOR UPDATE;

-- name: LockActiveSquadsForUse :many
SELECT * FROM squads WHERE workspace_id = @workspace_id AND id = ANY(@ids::uuid[]) AND archived_at IS NULL
ORDER BY id FOR SHARE;

-- name: CreateSquad :one
INSERT INTO squads (workspace_id, name, description, instructions, mode, leader_agent_id, created_by, created_at, updated_at)
VALUES (@workspace_id, @name, @description, @instructions, @mode, @leader_agent_id, @created_by, @created_at, @created_at)
RETURNING *;

-- name: UpdateSquad :one
UPDATE squads SET name = @name, description = @description, instructions = @instructions,
    mode = @mode, leader_agent_id = @leader_agent_id, updated_at = @updated_at
WHERE workspace_id = @workspace_id AND id = @id AND archived_at IS NULL
RETURNING *;

-- name: ArchiveSquad :one
UPDATE squads SET archived_at = @archived_at, updated_at = @archived_at
WHERE workspace_id = @workspace_id AND id = @id AND archived_at IS NULL
RETURNING *;

-- name: ListSquadMembers :many
SELECT * FROM squad_members WHERE workspace_id = @workspace_id AND squad_id = ANY(@squad_ids::uuid[])
ORDER BY squad_id, position, member_type, member_id;

-- name: UpsertSquadMember :exec
INSERT INTO squad_members (workspace_id, squad_id, member_type, member_id, role, position, created_at)
VALUES (@workspace_id, @squad_id, @member_type, @member_id, @role, @position, @created_at)
ON CONFLICT (squad_id, member_type, member_id) DO UPDATE
SET role = excluded.role, position = excluded.position
WHERE squad_members.workspace_id = excluded.workspace_id;

-- name: DeleteSquadMembers :exec
DELETE FROM squad_members WHERE workspace_id = @workspace_id AND squad_id = @squad_id;

-- name: InsertSquadHandoff :one
INSERT INTO squad_handoffs (workspace_id, issue_id, squad_id, from_agent_id, to_type, to_id, comment_id, run_id, outcome, created_at)
VALUES (@workspace_id, @issue_id, @squad_id, @from_agent_id, @to_type, @to_id, @comment_id, @run_id, @outcome, @created_at)
ON CONFLICT (run_id) WHERE outcome = 'escalated_failure' AND run_id IS NOT NULL DO NOTHING
RETURNING *;

-- name: ListSquadHandoffs :many
SELECT * FROM squad_handoffs WHERE workspace_id = @workspace_id AND issue_id = @issue_id
ORDER BY created_at DESC, id DESC LIMIT @page_size;

-- name: CountRecentDirectSquadHandoffs :one
SELECT count(*) FROM squad_handoffs
WHERE workspace_id = @workspace_id AND issue_id = @issue_id AND outcome = 'direct' AND created_at > @since;

-- name: ListSquadHandoffPairLegs :many
WITH reset AS (
    SELECT created_at, id FROM squad_handoffs
    WHERE workspace_id = @workspace_id AND issue_id = @issue_id AND squad_id = @squad_id
        AND outcome = 'leader_intervention'
    ORDER BY created_at DESC, id DESC LIMIT 1
)
SELECT h.* FROM squad_handoffs h
WHERE h.workspace_id = @workspace_id AND h.issue_id = @issue_id AND h.squad_id = @squad_id
    AND h.outcome = 'direct' AND h.to_type = 'agent'
    AND ((h.from_agent_id = @first_agent_id AND h.to_id = @second_agent_id)
        OR (h.from_agent_id = @second_agent_id AND h.to_id = @first_agent_id))
    AND NOT EXISTS (SELECT 1 FROM reset WHERE (h.created_at, h.id) <= (reset.created_at, reset.id))
ORDER BY h.created_at ASC, h.id ASC LIMIT 6;

-- name: DeleteIssueSquadHandoffs :exec
DELETE FROM squad_handoffs WHERE workspace_id = @workspace_id AND issue_id = @issue_id;
