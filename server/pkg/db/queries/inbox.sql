-- name: CreateInboxItem :one
INSERT INTO inbox_items (
    workspace_id, user_id, issue_id, kind, title, body, actor_type, actor_id, details, created_at
) VALUES (
    @workspace_id, @user_id, @issue_id, @kind, @title, @body, @actor_type, @actor_id, @details, @created_at
)
RETURNING *;

-- name: ListInboxItems :many
SELECT
    i.id, i.workspace_id, i.user_id, i.issue_id, i.kind, i.title,
    CASE WHEN length(i.body) = 500 AND i.kind IN ('doc_comment','doc_mentioned','comment_mention')
        THEN coalesce((SELECT c.body FROM doc_comments c WHERE i.kind IN ('doc_comment','doc_mentioned')
            AND c.workspace_id=i.workspace_id AND c.id::text=i.details->>'comment_id'),
            (SELECT c.body FROM comments c WHERE i.kind='comment_mention' AND c.deleted_at IS NULL
            AND c.workspace_id=i.workspace_id AND c.id::text=i.details->>'comment_id'), '')
        ELSE i.body END::text AS body,
    i.actor_type, i.actor_id, i.details, i.read_at, i.archived_at,
    i.snoozed_until, i.returned_at, i.created_at,
    CASE WHEN iss.id IS NOT NULL THEN ws.issue_prefix || '-' || iss.number::text ELSE '' END AS issue_identifier,
    COALESCE(iss.title, '') AS issue_title,
    COALESCE(
        CASE i.actor_type
            WHEN 'member' THEN u.name
            WHEN 'agent' THEN a.name
            WHEN 'squad' THEN s.name
            ELSE 'System'
        END,
        ''
    )::text AS actor_name
FROM inbox_items i
JOIN workspaces ws ON ws.id = i.workspace_id
LEFT JOIN issues iss ON iss.workspace_id = i.workspace_id AND iss.id = i.issue_id
LEFT JOIN users u ON i.actor_type = 'member' AND u.id = i.actor_id
LEFT JOIN agents a ON i.actor_type = 'agent' AND a.workspace_id = i.workspace_id AND a.id = i.actor_id
LEFT JOIN squads s ON i.actor_type = 'squad' AND s.workspace_id = i.workspace_id AND s.id = i.actor_id
WHERE (i.kind NOT IN ('doc_comment','doc_mentioned','doc_agent_wakeup') OR EXISTS (SELECT 1 FROM doc_readers dr
 WHERE dr.workspace_id=i.workspace_id AND dr.user_id=i.user_id AND dr.doc_id::text=i.details->>'doc_id'))
 AND i.workspace_id = @workspace_id
    AND i.user_id = @user_id
    AND i.archived_at IS NULL
    AND (i.snoozed_until IS NULL OR i.snoozed_until <= @now)
ORDER BY GREATEST(i.created_at, COALESCE(i.returned_at, i.created_at)) DESC, i.id DESC
LIMIT @page_size;

-- name: ListSnoozedInboxItems :many
SELECT
    i.id, i.workspace_id, i.user_id, i.issue_id, i.kind, i.title,
    CASE WHEN length(i.body) = 500 AND i.kind IN ('doc_comment','doc_mentioned','comment_mention')
        THEN coalesce((SELECT c.body FROM doc_comments c WHERE i.kind IN ('doc_comment','doc_mentioned')
            AND c.workspace_id=i.workspace_id AND c.id::text=i.details->>'comment_id'),
            (SELECT c.body FROM comments c WHERE i.kind='comment_mention' AND c.deleted_at IS NULL
            AND c.workspace_id=i.workspace_id AND c.id::text=i.details->>'comment_id'), '')
        ELSE i.body END::text AS body,
    i.actor_type, i.actor_id, i.details, i.read_at, i.archived_at,
    i.snoozed_until, i.returned_at, i.created_at,
    CASE WHEN iss.id IS NOT NULL THEN ws.issue_prefix || '-' || iss.number::text ELSE '' END AS issue_identifier,
    COALESCE(iss.title, '') AS issue_title,
    COALESCE(
        CASE i.actor_type
            WHEN 'member' THEN u.name
            WHEN 'agent' THEN a.name
            WHEN 'squad' THEN s.name
            ELSE 'System'
        END,
        ''
    )::text AS actor_name
FROM inbox_items i
JOIN workspaces ws ON ws.id = i.workspace_id
LEFT JOIN issues iss ON iss.workspace_id = i.workspace_id AND iss.id = i.issue_id
LEFT JOIN users u ON i.actor_type = 'member' AND u.id = i.actor_id
LEFT JOIN agents a ON i.actor_type = 'agent' AND a.workspace_id = i.workspace_id AND a.id = i.actor_id
LEFT JOIN squads s ON i.actor_type = 'squad' AND s.workspace_id = i.workspace_id AND s.id = i.actor_id
WHERE (i.kind NOT IN ('doc_comment','doc_mentioned','doc_agent_wakeup') OR EXISTS (SELECT 1 FROM doc_readers dr
 WHERE dr.workspace_id=i.workspace_id AND dr.user_id=i.user_id AND dr.doc_id::text=i.details->>'doc_id'))
 AND i.workspace_id = @workspace_id
    AND i.user_id = @user_id
    AND i.archived_at IS NULL
    AND i.snoozed_until > @now
ORDER BY i.snoozed_until ASC, i.id ASC
LIMIT @page_size;

-- name: ListArchivedInboxItems :many
SELECT
    i.id, i.workspace_id, i.user_id, i.issue_id, i.kind, i.title,
    CASE WHEN length(i.body) = 500 AND i.kind IN ('doc_comment','doc_mentioned','comment_mention')
        THEN coalesce((SELECT c.body FROM doc_comments c WHERE i.kind IN ('doc_comment','doc_mentioned')
            AND c.workspace_id=i.workspace_id AND c.id::text=i.details->>'comment_id'),
            (SELECT c.body FROM comments c WHERE i.kind='comment_mention' AND c.deleted_at IS NULL
            AND c.workspace_id=i.workspace_id AND c.id::text=i.details->>'comment_id'), '')
        ELSE i.body END::text AS body,
    i.actor_type, i.actor_id, i.details, i.read_at, i.archived_at,
    i.snoozed_until, i.returned_at, i.created_at,
    CASE WHEN iss.id IS NOT NULL THEN ws.issue_prefix || '-' || iss.number::text ELSE '' END AS issue_identifier,
    COALESCE(iss.title, '') AS issue_title,
    COALESCE(
        CASE i.actor_type
            WHEN 'member' THEN u.name
            WHEN 'agent' THEN a.name
            WHEN 'squad' THEN s.name
            ELSE 'System'
        END,
        ''
    )::text AS actor_name
FROM inbox_items i
JOIN workspaces ws ON ws.id = i.workspace_id
LEFT JOIN issues iss ON iss.workspace_id = i.workspace_id AND iss.id = i.issue_id
LEFT JOIN users u ON i.actor_type = 'member' AND u.id = i.actor_id
LEFT JOIN agents a ON i.actor_type = 'agent' AND a.workspace_id = i.workspace_id AND a.id = i.actor_id
LEFT JOIN squads s ON i.actor_type = 'squad' AND s.workspace_id = i.workspace_id AND s.id = i.actor_id
WHERE (i.kind NOT IN ('doc_comment','doc_mentioned','doc_agent_wakeup') OR EXISTS (SELECT 1 FROM doc_readers dr
 WHERE dr.workspace_id=i.workspace_id AND dr.user_id=i.user_id AND dr.doc_id::text=i.details->>'doc_id'))
 AND i.workspace_id = @workspace_id
    AND i.user_id = @user_id
    AND i.archived_at IS NOT NULL
ORDER BY i.archived_at DESC, i.id DESC
LIMIT @page_size;

-- name: CountUnreadInboxItems :one
SELECT count(*)::bigint
FROM inbox_items i
WHERE (i.kind NOT IN ('doc_comment','doc_mentioned','doc_agent_wakeup') OR EXISTS (SELECT 1 FROM doc_readers dr
 WHERE dr.workspace_id=i.workspace_id AND dr.user_id=i.user_id AND dr.doc_id::text=i.details->>'doc_id'))
 AND i.workspace_id = @workspace_id
    AND i.user_id = @user_id
    AND read_at IS NULL
    AND archived_at IS NULL
    AND (snoozed_until IS NULL OR snoozed_until <= @now);

-- name: GetInboxItemEnriched :one
SELECT
    i.id, i.workspace_id, i.user_id, i.issue_id, i.kind, i.title,
    CASE WHEN length(i.body) = 500 AND i.kind IN ('doc_comment','doc_mentioned','comment_mention')
        THEN coalesce((SELECT c.body FROM doc_comments c WHERE i.kind IN ('doc_comment','doc_mentioned')
            AND c.workspace_id=i.workspace_id AND c.id::text=i.details->>'comment_id'),
            (SELECT c.body FROM comments c WHERE i.kind='comment_mention' AND c.deleted_at IS NULL
            AND c.workspace_id=i.workspace_id AND c.id::text=i.details->>'comment_id'), '')
        ELSE i.body END::text AS body,
    i.actor_type, i.actor_id, i.details, i.read_at, i.archived_at,
    i.snoozed_until, i.returned_at, i.created_at,
    CASE WHEN iss.id IS NOT NULL THEN ws.issue_prefix || '-' || iss.number::text ELSE '' END AS issue_identifier,
    COALESCE(iss.title, '') AS issue_title,
    COALESCE(
        CASE i.actor_type
            WHEN 'member' THEN u.name
            WHEN 'agent' THEN a.name
            WHEN 'squad' THEN s.name
            ELSE 'System'
        END,
        ''
    )::text AS actor_name
FROM inbox_items i
JOIN workspaces ws ON ws.id = i.workspace_id
LEFT JOIN issues iss ON iss.workspace_id = i.workspace_id AND iss.id = i.issue_id
LEFT JOIN users u ON i.actor_type = 'member' AND u.id = i.actor_id
LEFT JOIN agents a ON i.actor_type = 'agent' AND a.workspace_id = i.workspace_id AND a.id = i.actor_id
LEFT JOIN squads s ON i.actor_type = 'squad' AND s.workspace_id = i.workspace_id AND s.id = i.actor_id
WHERE (i.kind NOT IN ('doc_comment','doc_mentioned','doc_agent_wakeup') OR EXISTS (SELECT 1 FROM doc_readers dr
 WHERE dr.workspace_id=i.workspace_id AND dr.user_id=i.user_id AND dr.doc_id::text=i.details->>'doc_id'))
 AND i.workspace_id = @workspace_id
    AND i.user_id = @user_id
    AND i.id = @id;

-- name: MarkInboxItemRead :execrows
UPDATE inbox_items
SET read_at = COALESCE(read_at, @now)
WHERE workspace_id = @workspace_id AND user_id = @user_id AND id = @id;

-- name: MarkInboxItemUnread :execrows
UPDATE inbox_items
SET read_at = NULL
WHERE workspace_id = @workspace_id AND user_id = @user_id AND id = @id;

-- name: ArchiveInboxItem :execrows
UPDATE inbox_items
SET archived_at = COALESCE(archived_at, @now), read_at = COALESCE(read_at, @now)
WHERE workspace_id = @workspace_id AND user_id = @user_id AND id = @id;

-- name: UnarchiveInboxItem :execrows
UPDATE inbox_items
SET archived_at = NULL
WHERE workspace_id = @workspace_id AND user_id = @user_id AND id = @id;

-- name: SnoozeInboxItem :execrows
UPDATE inbox_items
SET snoozed_until = @until, returned_at = @until, archived_at = NULL, read_at = NULL
WHERE workspace_id = @workspace_id AND user_id = @user_id AND id = @id;

-- name: UnsnoozeInboxItem :execrows
UPDATE inbox_items
SET snoozed_until = NULL, returned_at = @now
WHERE workspace_id = @workspace_id AND user_id = @user_id AND id = @id;

-- name: MarkAllInboxItemsRead :execrows
UPDATE inbox_items
SET read_at = @now
WHERE workspace_id = @workspace_id
    AND user_id = @user_id
    AND read_at IS NULL
    AND archived_at IS NULL
    AND (snoozed_until IS NULL OR snoozed_until <= @now);

-- name: DeleteInboxItemsByIssue :exec
DELETE FROM inbox_items WHERE workspace_id = $1 AND issue_id = $2;
