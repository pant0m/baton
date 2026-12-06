-- name: CreateInboxItem :one
INSERT INTO inbox_items (
    workspace_id, user_id, issue_id, kind, title, body, actor_type, actor_id, details, created_at
)
SELECT @workspace_id, @user_id, sqlc.narg(issue_id)::uuid, @kind, @title, @body, @actor_type, sqlc.narg(actor_id)::uuid, @details, @created_at
WHERE (sqlc.narg(issue_id)::uuid IS NULL OR EXISTS (
    SELECT 1 FROM member_visible_issues v
    WHERE v.workspace_id = @workspace_id AND v.issue_id = sqlc.narg(issue_id) AND v.user_id = @user_id
))
AND (@kind::text <> 'review_requested' OR EXISTS (
    SELECT 1 FROM issue_reviews r
    WHERE r.workspace_id = @workspace_id AND r.issue_id = sqlc.narg(issue_id)
        AND r.reviewer_id = @user_id AND r.id::text = @details::jsonb->>'review_id'
))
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
    iss.on_behalf_of_user_id,
    COALESCE(creator.name, '')::text AS creation_agent_name,
    COALESCE(requester.name, '')::text AS creation_requester_name,
    (subscriber.subscribed_by_agent_id IS NOT NULL)::boolean AS subscribed_by_agent,
    (subscriber.user_id IS NOT NULL)::boolean AS subscribed,
    COALESCE(
        CASE i.actor_type
            WHEN 'member' THEN u.name
            WHEN 'agent' THEN a.name
            WHEN 'squad' THEN s.name
            ELSE 'System'
        END,
        ''
    )::text AS actor_name
FROM visible_inbox_items i
JOIN workspaces ws ON ws.id = i.workspace_id AND ws.deleted_at IS NULL
LEFT JOIN issues iss ON iss.workspace_id = i.workspace_id AND iss.id = i.issue_id
LEFT JOIN agents creator ON creator.workspace_id = iss.workspace_id AND creator.id = iss.creator_id
    AND iss.on_behalf_of_user_id IS NOT NULL AND agent_visible_to(creator.workspace_id, creator.id, creator.visibility, creator.created_by, i.user_id)
LEFT JOIN users requester ON requester.id = iss.on_behalf_of_user_id
LEFT JOIN issue_subscribers subscriber ON subscriber.workspace_id = i.workspace_id
    AND subscriber.issue_id = i.issue_id AND subscriber.user_id = i.user_id
LEFT JOIN users u ON i.actor_type = 'member' AND u.id = i.actor_id
LEFT JOIN agents a ON i.actor_type = 'agent' AND a.workspace_id = i.workspace_id AND a.id = i.actor_id
    AND agent_visible_to(a.workspace_id, a.id, a.visibility, a.created_by, i.user_id)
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
    iss.on_behalf_of_user_id,
    COALESCE(creator.name, '')::text AS creation_agent_name,
    COALESCE(requester.name, '')::text AS creation_requester_name,
    (subscriber.subscribed_by_agent_id IS NOT NULL)::boolean AS subscribed_by_agent,
    (subscriber.user_id IS NOT NULL)::boolean AS subscribed,
    COALESCE(
        CASE i.actor_type
            WHEN 'member' THEN u.name
            WHEN 'agent' THEN a.name
            WHEN 'squad' THEN s.name
            ELSE 'System'
        END,
        ''
    )::text AS actor_name
FROM visible_inbox_items i
JOIN workspaces ws ON ws.id = i.workspace_id AND ws.deleted_at IS NULL
LEFT JOIN issues iss ON iss.workspace_id = i.workspace_id AND iss.id = i.issue_id
LEFT JOIN agents creator ON creator.workspace_id = iss.workspace_id AND creator.id = iss.creator_id
    AND iss.on_behalf_of_user_id IS NOT NULL AND agent_visible_to(creator.workspace_id, creator.id, creator.visibility, creator.created_by, i.user_id)
LEFT JOIN users requester ON requester.id = iss.on_behalf_of_user_id
LEFT JOIN issue_subscribers subscriber ON subscriber.workspace_id = i.workspace_id
    AND subscriber.issue_id = i.issue_id AND subscriber.user_id = i.user_id
LEFT JOIN users u ON i.actor_type = 'member' AND u.id = i.actor_id
LEFT JOIN agents a ON i.actor_type = 'agent' AND a.workspace_id = i.workspace_id AND a.id = i.actor_id
    AND agent_visible_to(a.workspace_id, a.id, a.visibility, a.created_by, i.user_id)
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
    iss.on_behalf_of_user_id,
    COALESCE(creator.name, '')::text AS creation_agent_name,
    COALESCE(requester.name, '')::text AS creation_requester_name,
    (subscriber.subscribed_by_agent_id IS NOT NULL)::boolean AS subscribed_by_agent,
    (subscriber.user_id IS NOT NULL)::boolean AS subscribed,
    COALESCE(
        CASE i.actor_type
            WHEN 'member' THEN u.name
            WHEN 'agent' THEN a.name
            WHEN 'squad' THEN s.name
            ELSE 'System'
        END,
        ''
    )::text AS actor_name
FROM visible_inbox_items i
JOIN workspaces ws ON ws.id = i.workspace_id AND ws.deleted_at IS NULL
LEFT JOIN issues iss ON iss.workspace_id = i.workspace_id AND iss.id = i.issue_id
LEFT JOIN agents creator ON creator.workspace_id = iss.workspace_id AND creator.id = iss.creator_id
    AND iss.on_behalf_of_user_id IS NOT NULL AND agent_visible_to(creator.workspace_id, creator.id, creator.visibility, creator.created_by, i.user_id)
LEFT JOIN users requester ON requester.id = iss.on_behalf_of_user_id
LEFT JOIN issue_subscribers subscriber ON subscriber.workspace_id = i.workspace_id
    AND subscriber.issue_id = i.issue_id AND subscriber.user_id = i.user_id
LEFT JOIN users u ON i.actor_type = 'member' AND u.id = i.actor_id
LEFT JOIN agents a ON i.actor_type = 'agent' AND a.workspace_id = i.workspace_id AND a.id = i.actor_id
    AND agent_visible_to(a.workspace_id, a.id, a.visibility, a.created_by, i.user_id)
LEFT JOIN squads s ON i.actor_type = 'squad' AND s.workspace_id = i.workspace_id AND s.id = i.actor_id
WHERE (i.kind NOT IN ('doc_comment','doc_mentioned','doc_agent_wakeup') OR EXISTS (SELECT 1 FROM doc_readers dr
 WHERE dr.workspace_id=i.workspace_id AND dr.user_id=i.user_id AND dr.doc_id::text=i.details->>'doc_id'))
 AND i.workspace_id = @workspace_id
    AND i.user_id = @user_id
    AND i.archived_at IS NOT NULL
ORDER BY i.archived_at DESC, i.id DESC
LIMIT @page_size;

-- name: GetInboxCount :one
WITH visible AS (
    SELECT i.read_at, i.snoozed_until
    FROM visible_inbox_items i
    WHERE i.workspace_id = @workspace_id AND i.user_id = @user_id AND i.archived_at IS NULL
        AND (i.read_at IS NULL OR i.snoozed_until > @now)
        AND (i.kind NOT IN ('doc_comment','doc_mentioned','doc_agent_wakeup') OR EXISTS (
            SELECT 1 FROM doc_readers dr
            WHERE dr.workspace_id = i.workspace_id AND dr.user_id = i.user_id AND dr.doc_id::text = i.details->>'doc_id'
        ))
)
SELECT (SELECT count(*) FROM visible WHERE read_at IS NULL AND (snoozed_until IS NULL OR snoozed_until <= @now))::bigint AS unread_count,
    (SELECT snoozed_until FROM visible WHERE snoozed_until > @now ORDER BY snoozed_until LIMIT 1) AS next_snooze_wake_at;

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
    iss.on_behalf_of_user_id,
    COALESCE(creator.name, '')::text AS creation_agent_name,
    COALESCE(requester.name, '')::text AS creation_requester_name,
    (subscriber.subscribed_by_agent_id IS NOT NULL)::boolean AS subscribed_by_agent,
    (subscriber.user_id IS NOT NULL)::boolean AS subscribed,
    COALESCE(
        CASE i.actor_type
            WHEN 'member' THEN u.name
            WHEN 'agent' THEN a.name
            WHEN 'squad' THEN s.name
            ELSE 'System'
        END,
        ''
    )::text AS actor_name
FROM visible_inbox_items i
JOIN workspaces ws ON ws.id = i.workspace_id AND ws.deleted_at IS NULL
LEFT JOIN issues iss ON iss.workspace_id = i.workspace_id AND iss.id = i.issue_id
LEFT JOIN agents creator ON creator.workspace_id = iss.workspace_id AND creator.id = iss.creator_id
    AND iss.on_behalf_of_user_id IS NOT NULL AND agent_visible_to(creator.workspace_id, creator.id, creator.visibility, creator.created_by, i.user_id)
LEFT JOIN users requester ON requester.id = iss.on_behalf_of_user_id
LEFT JOIN issue_subscribers subscriber ON subscriber.workspace_id = i.workspace_id
    AND subscriber.issue_id = i.issue_id AND subscriber.user_id = i.user_id
LEFT JOIN users u ON i.actor_type = 'member' AND u.id = i.actor_id
LEFT JOIN agents a ON i.actor_type = 'agent' AND a.workspace_id = i.workspace_id AND a.id = i.actor_id
    AND agent_visible_to(a.workspace_id, a.id, a.visibility, a.created_by, i.user_id)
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
SET read_at = NULL,
    details = CASE WHEN kind = 'run_completed' OR details->>'passive' = 'true'
                   THEN details || '{"marked_unread": true}'::jsonb ELSE details END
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
WHERE id IN (
    SELECT v.id FROM visible_inbox_items v
    WHERE v.workspace_id = @workspace_id AND v.user_id = @user_id
      AND (v.kind NOT IN ('doc_comment','doc_mentioned','doc_agent_wakeup') OR EXISTS (
          SELECT 1 FROM doc_readers dr
          WHERE dr.workspace_id=v.workspace_id AND dr.user_id=v.user_id AND dr.doc_id::text=v.details->>'doc_id'
      ))
)
    AND workspace_id = @workspace_id
    AND user_id = @user_id
    AND read_at IS NULL
    AND archived_at IS NULL
    AND (snoozed_until IS NULL OR snoozed_until <= @now);

-- name: ArchiveInboxItems :execrows
WITH target AS (
    SELECT t.id FROM inbox_items t
    WHERE t.workspace_id = @workspace_id AND t.user_id = @user_id AND t.id = ANY(@ids::uuid[])
        AND t.archived_at IS NULL
        AND (CASE WHEN @snoozed::boolean THEN t.snoozed_until > @now
                  ELSE t.snoozed_until IS NULL OR t.snoozed_until <= @now END)
    ORDER BY t.id
    FOR UPDATE
)
UPDATE inbox_items i
SET archived_at = @now, read_at = COALESCE(i.read_at, @now)
FROM target
WHERE i.workspace_id = @workspace_id AND i.id = target.id;

-- name: ArchiveFinishedIssueInboxItems :many
-- The member who finished the issue has handled it; other members still learn of it from their inbox.
-- A failed run is settled for everyone. A review request leaves when the review is decided.
WITH target AS (
    SELECT t.id FROM inbox_items t
    WHERE t.workspace_id = @workspace_id AND t.issue_id = @issue_id AND t.archived_at IS NULL
        AND (t.kind = 'run_failed'
            OR (t.user_id = sqlc.narg(acting_user_id)::uuid AND t.kind <> 'review_requested'))
    ORDER BY t.id
    FOR UPDATE
)
UPDATE inbox_items i
SET archived_at = @now
FROM target
WHERE i.workspace_id = @workspace_id AND i.id = target.id
RETURNING i.user_id;

-- name: DeleteInboxItemsByIssue :exec
DELETE FROM inbox_items WHERE workspace_id = $1 AND issue_id = $2;

-- name: DeletePassiveDeliveryNotices :exec
DELETE FROM inbox_items i
WHERE i.workspace_id = @workspace_id AND i.user_id = @user_id AND i.issue_id = @issue_id
    AND i.read_at IS NULL AND i.archived_at IS NULL AND i.snoozed_until IS NULL AND i.returned_at IS NULL
    AND NOT (i.details ? 'marked_unread')
    AND ((i.kind = 'comment_mention' AND i.details->>'passive' = 'true'
          AND i.details->>'comment_id' = sqlc.narg(comment_id)::uuid::text)
         OR (i.kind = 'run_completed' AND i.details->>'run_id' = sqlc.narg(source_run_id)::uuid::text));

-- name: HasMatchingReviewRequest :one
SELECT EXISTS (
    SELECT 1 FROM inbox_items i JOIN issue_reviews r
        ON r.workspace_id = i.workspace_id AND r.issue_id = i.issue_id AND r.id::text = i.details->>'review_id'
    WHERE i.workspace_id = @workspace_id AND i.user_id = @user_id AND i.issue_id = @issue_id
        AND r.reviewer_id = i.user_id AND i.kind = 'review_requested'
        AND (r.source_comment_id = sqlc.narg(comment_id)::uuid OR r.source_run_id = sqlc.narg(source_run_id)::uuid)
);

-- name: GetSquadReportComment :one
SELECT c.id, c.body FROM comments c
WHERE c.workspace_id = @workspace_id AND c.issue_id = @issue_id AND c.source_run_id = sqlc.arg(run_id)::uuid
    AND c.author_type = 'agent' AND c.author_id = @agent_id AND c.deleted_at IS NULL AND c.is_note = false
ORDER BY c.created_at DESC, c.id DESC
LIMIT 1;

-- name: ListSquadReportRecipients :many
-- Subscribers the comment already reached as a mention or reply are left out.
SELECT s.user_id FROM issue_subscribers s
JOIN members m ON m.workspace_id = s.workspace_id AND m.user_id = s.user_id
WHERE s.workspace_id = @workspace_id AND s.issue_id = @issue_id
    AND NOT EXISTS (
        SELECT 1 FROM inbox_items i
        WHERE i.workspace_id = s.workspace_id AND i.user_id = s.user_id AND i.issue_id = s.issue_id
            AND i.details->>'comment_id' = sqlc.arg(comment_id)::uuid::text
    )
ORDER BY s.user_id;
