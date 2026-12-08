-- name: ListPins :many
SELECT sqlc.embed(pin), COALESCE(i.title, p.name, '')::text AS title,
       COALESCE(i.number, 0)::integer AS issue_number, COALESCE(p.icon, '')::text AS icon
FROM pins pin
JOIN members m ON m.workspace_id = pin.workspace_id AND m.user_id = pin.user_id
LEFT JOIN issues i ON pin.item_type = 'issue' AND i.workspace_id = pin.workspace_id AND i.id = pin.item_id
LEFT JOIN projects p ON pin.item_type = 'project' AND p.workspace_id = pin.workspace_id AND p.id = pin.item_id
WHERE pin.workspace_id = $1 AND pin.user_id = $2
    AND (
        (i.id IS NOT NULL AND (
            m.role = 'owner'
            OR EXISTS (SELECT 1 FROM member_visible_issues v WHERE v.workspace_id = pin.workspace_id AND v.issue_id = i.id AND v.user_id = pin.user_id)
        ))
        OR (p.id IS NOT NULL AND (
            m.role = 'owner'
            OR (m.role <> 'guest' AND (
                p.visibility = 'workspace'
                OR (p.creator_type = 'member' AND p.creator_id = pin.user_id)
                OR COALESCE(p.lead_type = 'member' AND p.lead_id = pin.user_id, FALSE)
            ))
            OR EXISTS (SELECT 1 FROM project_members pm WHERE pm.workspace_id = pin.workspace_id AND pm.project_id = p.id AND pm.user_id = pin.user_id)
        ))
    )
ORDER BY pin.position, pin.created_at, pin.id;

-- name: LockPinIssueTarget :one
SELECT title, number FROM issues
WHERE workspace_id = $1 AND id = $2 FOR SHARE;

-- name: LockPinProjectTarget :one
SELECT name, icon FROM projects
WHERE workspace_id = $1 AND id = $2 FOR SHARE;

-- name: GetPinWriteState :one
SELECT count(*) FILTER (WHERE i.id IS NOT NULL OR p.id IS NOT NULL) AS pin_count,
       (COALESCE(max(pin.position), -1) + 1)::integer AS next_position,
       COALESCE(bool_or(pin.item_type = @item_type AND pin.item_id = @item_id), false)::boolean AS already_pinned
FROM pins pin
LEFT JOIN issues i ON pin.item_type = 'issue' AND i.workspace_id = pin.workspace_id AND i.id = pin.item_id
LEFT JOIN projects p ON pin.item_type = 'project' AND p.workspace_id = pin.workspace_id AND p.id = pin.item_id
WHERE pin.workspace_id = @workspace_id AND pin.user_id = @user_id;

-- name: CreatePin :one
INSERT INTO pins (workspace_id, user_id, item_type, item_id, position, created_at)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (workspace_id, user_id, item_type, item_id) DO NOTHING
RETURNING *;

-- name: DeletePin :execrows
DELETE FROM pins
WHERE workspace_id = $1 AND user_id = $2 AND item_type = $3 AND item_id = $4;

-- name: ListPinIDs :many
SELECT pin.id, pin.position FROM pins pin
LEFT JOIN issues i ON pin.item_type = 'issue' AND i.workspace_id = pin.workspace_id AND i.id = pin.item_id
LEFT JOIN projects p ON pin.item_type = 'project' AND p.workspace_id = pin.workspace_id AND p.id = pin.item_id
WHERE pin.workspace_id = $1 AND pin.user_id = $2 AND (i.id IS NOT NULL OR p.id IS NOT NULL);

-- name: ReorderPins :execrows
UPDATE pins
SET position = (ordered.ordinality - 1)::integer
FROM unnest(sqlc.arg(ids)::uuid[]) WITH ORDINALITY AS ordered(id, ordinality)
WHERE pins.workspace_id = sqlc.arg(workspace_id) AND pins.user_id = sqlc.arg(user_id)
  AND pins.id = ordered.id;

-- name: DeletePinsForTarget :exec
DELETE FROM pins
WHERE workspace_id = $1 AND item_type = $2 AND item_id = $3;
