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

-- name: ListInboxRows :many
-- One row per issue and tab: the latest notification stands for the issue's notifications in the tab.
WITH candidate AS (
    SELECT c.id, COALESCE(c.issue_id, c.id) AS group_key, c.read_at, c.details, c.created_at,
        CASE @tab::text
            WHEN 'snoozed' THEN c.snoozed_until
            WHEN 'archived' THEN c.archived_at
            ELSE GREATEST(c.created_at, COALESCE(c.returned_at, c.created_at)) END AS row_at
    FROM visible_inbox_items c
    WHERE c.workspace_id = @workspace_id AND c.user_id = @user_id
        AND (c.kind NOT IN ('doc_comment','doc_mentioned','doc_agent_wakeup') OR EXISTS (SELECT 1 FROM doc_readers dr
            WHERE dr.workspace_id=c.workspace_id AND dr.user_id=c.user_id AND dr.doc_id::text=c.details->>'doc_id'))
        AND CASE @tab::text
            WHEN 'snoozed' THEN c.archived_at IS NULL AND c.snoozed_until > @now
            WHEN 'archived' THEN c.archived_at IS NOT NULL
            ELSE c.archived_at IS NULL AND (c.snoozed_until IS NULL OR c.snoozed_until <= @now) END
), grouped AS (
    SELECT group_key, count(*) AS items_count, bool_or(read_at IS NULL) AS unread,
        count(*) FILTER (WHERE details->>'snooze_arrival' = 'true') AS snooze_arrivals,
        CASE WHEN @tab::text = 'snoozed' THEN min(row_at) ELSE max(row_at) END AS row_at
    FROM candidate GROUP BY group_key
), latest AS (
    SELECT DISTINCT ON (group_key) group_key, id FROM candidate ORDER BY group_key, created_at DESC, id DESC
), page AS (
    SELECT l.id, g.items_count, g.unread, g.snooze_arrivals, g.row_at
    FROM latest l JOIN grouped g ON g.group_key = l.group_key
    ORDER BY CASE WHEN @tab::text = 'snoozed' THEN g.row_at END ASC,
        CASE WHEN @tab::text <> 'snoozed' THEN g.row_at END DESC, l.id DESC
    LIMIT @page_size
)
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
    )::text AS actor_name,
    p.items_count::bigint AS items_count,
    p.unread::boolean AS unread,
    p.snooze_arrivals::bigint AS snooze_arrivals,
    COALESCE(iss.status_key, '')::text AS issue_status_key,
    COALESCE(iss.assignee_type = 'member' AND iss.assignee_id = i.user_id, false)::boolean AS assigned_to_me
FROM page p
JOIN visible_inbox_items i ON i.workspace_id = @workspace_id AND i.id = p.id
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
ORDER BY CASE WHEN @tab::text = 'snoozed' THEN p.row_at END ASC,
    CASE WHEN @tab::text <> 'snoozed' THEN p.row_at END DESC, p.id DESC;

-- name: GetInboxCount :one
WITH visible AS (
    SELECT COALESCE(i.issue_id, i.id) AS group_key, i.read_at, i.snoozed_until
    FROM visible_inbox_items i
    WHERE i.workspace_id = @workspace_id AND i.user_id = @user_id AND i.archived_at IS NULL
        AND (i.read_at IS NULL OR i.snoozed_until > @now)
        AND (i.kind NOT IN ('doc_comment','doc_mentioned','doc_agent_wakeup') OR EXISTS (
            SELECT 1 FROM doc_readers dr
            WHERE dr.workspace_id = i.workspace_id AND dr.user_id = i.user_id AND dr.doc_id::text = i.details->>'doc_id'
        ))
)
SELECT (SELECT count(DISTINCT group_key) FROM visible WHERE read_at IS NULL AND (snoozed_until IS NULL OR snoozed_until <= @now))::bigint AS unread_count,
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

-- Each action covers the member's notifications on the same issue in the anchor's tab (inbox, snoozed or archived).
-- A notification without an issue stands alone.

-- name: MarkInboxGroupRead :execrows
WITH anchor AS (
    SELECT a.issue_id, CASE WHEN a.archived_at IS NOT NULL THEN 'archived'
        WHEN a.snoozed_until > @now THEN 'snoozed' ELSE 'inbox' END AS tab
    FROM inbox_items a
    WHERE a.workspace_id = @workspace_id AND a.user_id = @user_id AND a.id = @id
), target AS (
    SELECT t.id FROM inbox_items t, anchor
    WHERE t.workspace_id = @workspace_id AND t.user_id = @user_id
        AND (t.id = @id OR (anchor.issue_id IS NOT NULL AND t.issue_id = anchor.issue_id
            AND CASE WHEN t.archived_at IS NOT NULL THEN 'archived'
                WHEN t.snoozed_until > @now THEN 'snoozed' ELSE 'inbox' END = anchor.tab))
    ORDER BY t.id
    FOR UPDATE OF t
)
UPDATE inbox_items i
SET read_at = @now
FROM target
WHERE i.workspace_id = @workspace_id AND i.id = target.id AND i.read_at IS NULL;

-- name: MarkInboxGroupUnread :execrows
-- Only the latest notification turns unread; that is enough for the row to show as unread.
WITH anchor AS (
    SELECT a.issue_id, CASE WHEN a.archived_at IS NOT NULL THEN 'archived'
        WHEN a.snoozed_until > @now THEN 'snoozed' ELSE 'inbox' END AS tab
    FROM inbox_items a
    WHERE a.workspace_id = @workspace_id AND a.user_id = @user_id AND a.id = @id
), target AS (
    SELECT t.id FROM inbox_items t, anchor
    WHERE t.workspace_id = @workspace_id AND t.user_id = @user_id
        AND (t.id = @id OR (anchor.issue_id IS NOT NULL AND t.issue_id = anchor.issue_id
            AND CASE WHEN t.archived_at IS NOT NULL THEN 'archived'
                WHEN t.snoozed_until > @now THEN 'snoozed' ELSE 'inbox' END = anchor.tab))
    ORDER BY t.created_at DESC, t.id DESC
    LIMIT 1
    FOR UPDATE OF t
)
UPDATE inbox_items i
SET read_at = NULL,
    details = CASE WHEN i.kind = 'run_completed' OR i.details->>'passive' = 'true'
                   THEN i.details || '{"marked_unread": true}'::jsonb ELSE i.details END
FROM target
WHERE i.workspace_id = @workspace_id AND i.id = target.id;

-- name: ArchiveInboxGroup :execrows
WITH anchor AS (
    SELECT a.issue_id, CASE WHEN a.archived_at IS NOT NULL THEN 'archived'
        WHEN a.snoozed_until > @now THEN 'snoozed' ELSE 'inbox' END AS tab
    FROM inbox_items a
    WHERE a.workspace_id = @workspace_id AND a.user_id = @user_id AND a.id = @id
), target AS (
    SELECT t.id FROM inbox_items t, anchor
    WHERE t.workspace_id = @workspace_id AND t.user_id = @user_id
        AND (t.id = @id OR (anchor.issue_id IS NOT NULL AND t.issue_id = anchor.issue_id
            AND CASE WHEN t.archived_at IS NOT NULL THEN 'archived'
                WHEN t.snoozed_until > @now THEN 'snoozed' ELSE 'inbox' END = anchor.tab))
    ORDER BY t.id
    FOR UPDATE OF t
)
UPDATE inbox_items i
SET archived_at = @now, read_at = COALESCE(i.read_at, @now), details = i.details - 'snooze_arrival'
FROM target
WHERE i.workspace_id = @workspace_id AND i.id = target.id AND i.archived_at IS NULL;

-- name: UnarchiveInboxGroup :execrows
WITH anchor AS (
    SELECT a.issue_id, CASE WHEN a.archived_at IS NOT NULL THEN 'archived'
        WHEN a.snoozed_until > @now THEN 'snoozed' ELSE 'inbox' END AS tab
    FROM inbox_items a
    WHERE a.workspace_id = @workspace_id AND a.user_id = @user_id AND a.id = @id
), target AS (
    SELECT t.id FROM inbox_items t, anchor
    WHERE t.workspace_id = @workspace_id AND t.user_id = @user_id
        AND (t.id = @id OR (anchor.issue_id IS NOT NULL AND t.issue_id = anchor.issue_id
            AND CASE WHEN t.archived_at IS NOT NULL THEN 'archived'
                WHEN t.snoozed_until > @now THEN 'snoozed' ELSE 'inbox' END = anchor.tab))
    ORDER BY t.id
    FOR UPDATE OF t
)
UPDATE inbox_items i
SET archived_at = NULL
FROM target
WHERE i.workspace_id = @workspace_id AND i.id = target.id AND i.archived_at IS NOT NULL;

-- name: SnoozeInboxGroup :execrows
WITH anchor AS (
    SELECT a.issue_id, CASE WHEN a.archived_at IS NOT NULL THEN 'archived'
        WHEN a.snoozed_until > @now THEN 'snoozed' ELSE 'inbox' END AS tab
    FROM inbox_items a
    WHERE a.workspace_id = @workspace_id AND a.user_id = @user_id AND a.id = @id
), target AS (
    SELECT t.id FROM inbox_items t, anchor
    WHERE t.workspace_id = @workspace_id AND t.user_id = @user_id
        AND (t.id = @id OR (anchor.issue_id IS NOT NULL AND t.issue_id = anchor.issue_id
            AND CASE WHEN t.archived_at IS NOT NULL THEN 'archived'
                WHEN t.snoozed_until > @now THEN 'snoozed' ELSE 'inbox' END = anchor.tab))
    ORDER BY t.id
    FOR UPDATE OF t
)
UPDATE inbox_items i
SET snoozed_until = @until, returned_at = @until, archived_at = NULL, read_at = NULL, details = i.details - 'snooze_arrival'
FROM target
WHERE i.workspace_id = @workspace_id AND i.id = target.id;

-- name: UnsnoozeInboxGroup :execrows
WITH anchor AS (
    SELECT a.issue_id, CASE WHEN a.archived_at IS NOT NULL THEN 'archived'
        WHEN a.snoozed_until > @now THEN 'snoozed' ELSE 'inbox' END AS tab
    FROM inbox_items a
    WHERE a.workspace_id = @workspace_id AND a.user_id = @user_id AND a.id = @id
), target AS (
    SELECT t.id FROM inbox_items t, anchor
    WHERE t.workspace_id = @workspace_id AND t.user_id = @user_id
        AND (t.id = @id OR (anchor.issue_id IS NOT NULL AND t.issue_id = anchor.issue_id
            AND CASE WHEN t.archived_at IS NOT NULL THEN 'archived'
                WHEN t.snoozed_until > @now THEN 'snoozed' ELSE 'inbox' END = anchor.tab))
    ORDER BY t.id
    FOR UPDATE OF t
)
UPDATE inbox_items i
SET snoozed_until = NULL, returned_at = @now
FROM target
WHERE i.workspace_id = @workspace_id AND i.id = target.id AND i.snoozed_until > @now;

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

-- name: ArchiveInboxRows :one
-- Archives the listed rows with every notification of their issue in the same tab and returns the number of rows.
WITH listed AS (
    SELECT l.id, l.issue_id FROM inbox_items l
    WHERE l.workspace_id = @workspace_id AND l.user_id = @user_id AND l.id = ANY(@ids::uuid[])
), target AS (
    SELECT t.id FROM inbox_items t
    WHERE t.workspace_id = @workspace_id AND t.user_id = @user_id
        AND (t.id IN (SELECT listed.id FROM listed)
            OR t.issue_id IN (SELECT listed.issue_id FROM listed WHERE listed.issue_id IS NOT NULL))
        AND t.archived_at IS NULL
        AND (CASE WHEN @snoozed::boolean THEN t.snoozed_until > @now
                  ELSE t.snoozed_until IS NULL OR t.snoozed_until <= @now END)
    ORDER BY t.id
    FOR UPDATE
), archived AS (
    UPDATE inbox_items i
    SET archived_at = @now, read_at = COALESCE(i.read_at, @now), details = i.details - 'snooze_arrival'
    FROM target
    WHERE i.workspace_id = @workspace_id AND i.id = target.id
    RETURNING COALESCE(i.issue_id, i.id) AS group_key
)
SELECT count(DISTINCT group_key)::bigint FROM archived;

-- name: ArchiveHandledIssueInboxItems :many
-- Archives the notifications the acting member has about an issue they just handled, and everyone's failed-run
-- notices once the issue moved on. A review request leaves when the review is decided.
WITH target AS (
    SELECT t.id FROM inbox_items t
    WHERE t.workspace_id = @workspace_id AND t.issue_id = @issue_id AND t.archived_at IS NULL
        AND ((@failed_runs::boolean AND t.kind = 'run_failed')
            OR (t.user_id = sqlc.narg(acting_user_id)::uuid AND t.kind <> 'review_requested'))
    ORDER BY t.id
    FOR UPDATE
)
UPDATE inbox_items i
SET archived_at = @now
FROM target
WHERE i.workspace_id = @workspace_id AND i.id = target.id
RETURNING i.user_id;

-- name: FollowInboxIssueSnooze :one
-- A new notification about an issue the member snoozed waits with it.
UPDATE inbox_items i
SET snoozed_until = s.until, returned_at = s.until, details = i.details || '{"snooze_arrival": true}'::jsonb
FROM (
    SELECT max(t.snoozed_until) AS until FROM inbox_items t
    WHERE t.workspace_id = @workspace_id AND t.user_id = @user_id AND t.issue_id = @issue_id
        AND t.id <> @id AND t.archived_at IS NULL AND t.snoozed_until > @now
) s
WHERE i.workspace_id = @workspace_id AND i.id = @id AND s.until IS NOT NULL
RETURNING i.snoozed_until;

-- name: WakeInboxIssue :execrows
-- Ends the member's snooze on an issue early. The notification that woke it (@id) arrived during the snooze,
-- so it is marked as returned and counted with the others.
WITH target AS (
    SELECT t.id FROM inbox_items t
    WHERE t.workspace_id = @workspace_id AND t.user_id = @user_id AND t.issue_id = @issue_id
        AND t.id <> @id AND t.archived_at IS NULL AND t.snoozed_until > @now
    ORDER BY t.id
    FOR UPDATE
), woken AS (
    UPDATE inbox_items i
    SET snoozed_until = NULL, returned_at = @now
    FROM target
    WHERE i.workspace_id = @workspace_id AND i.id = target.id
    RETURNING i.id
)
UPDATE inbox_items n
SET returned_at = @now, details = n.details || '{"snooze_arrival": true}'::jsonb
WHERE n.workspace_id = @workspace_id AND n.id = @id AND EXISTS (SELECT 1 FROM woken);

-- name: WakeInboxIssuesWithBlockersDone :many
-- Snoozed issues come back once every blocker is done.
WITH target AS (
    SELECT t.id FROM inbox_items t
    WHERE t.workspace_id = @workspace_id AND t.issue_id = ANY(@issue_ids::uuid[])
        AND t.archived_at IS NULL AND t.snoozed_until > @now
        AND EXISTS (SELECT 1 FROM issue_dependencies d WHERE d.workspace_id = t.workspace_id AND d.issue_id = t.issue_id)
        AND NOT EXISTS (
            SELECT 1 FROM issue_dependencies d
            JOIN issues b ON b.workspace_id = d.workspace_id AND b.id = d.blocker_id
            JOIN issue_statuses bs ON bs.workspace_id = b.workspace_id AND bs.key = b.status_key
            WHERE d.workspace_id = t.workspace_id AND d.issue_id = t.issue_id AND bs.category <> 'done'
        )
    ORDER BY t.id
    FOR UPDATE
)
UPDATE inbox_items i
SET snoozed_until = NULL, returned_at = @now
FROM target
WHERE i.workspace_id = @workspace_id AND i.id = target.id
RETURNING i.user_id;

-- name: DeleteInboxItemsByIssue :exec
DELETE FROM inbox_items WHERE workspace_id = $1 AND issue_id = $2;

-- name: DeletePassiveDeliveryNotices :exec
DELETE FROM inbox_items i
WHERE i.workspace_id = @workspace_id AND i.user_id = @user_id AND i.issue_id = @issue_id
    AND i.read_at IS NULL AND i.archived_at IS NULL
    -- A notice that only waited with its snoozed issue was never seen.
    AND ((i.snoozed_until IS NULL AND i.returned_at IS NULL) OR i.details->>'snooze_arrival' = 'true')
    AND NOT (i.details ? 'marked_unread')
    AND ((i.kind = 'comment_mention' AND i.details->>'passive' = 'true'
          AND i.details->>'comment_id' = sqlc.narg(comment_id)::uuid::text)
         OR (i.kind = 'run_completed' AND i.details->>'run_id' = sqlc.narg(source_run_id)::uuid::text));

-- name: ArchiveDecidedReviewRequests :many
-- A decided review no longer asks its reviewer to act.
WITH target AS (
    SELECT t.id FROM inbox_items t
    WHERE t.workspace_id = @workspace_id AND t.issue_id = @issue_id AND t.kind = 'review_requested'
        AND t.details->>'review_id' = sqlc.arg(review_id)::uuid::text AND t.archived_at IS NULL
    ORDER BY t.id
    FOR UPDATE
)
UPDATE inbox_items i
SET archived_at = @now
FROM target
WHERE i.workspace_id = @workspace_id AND i.id = target.id
RETURNING i.user_id;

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

-- name: SnoozeIssueInboxItems :execrows
WITH target AS (
    SELECT t.id
    FROM inbox_items t
    WHERE t.workspace_id = @workspace_id
      AND t.user_id = @user_id
      AND t.issue_id = @issue_id
      AND t.archived_at IS NULL
      AND EXISTS (
          SELECT 1 FROM visible_inbox_items v
          WHERE v.workspace_id = t.workspace_id
            AND v.user_id = t.user_id
            AND v.id = t.id
      )
    ORDER BY t.id
    FOR UPDATE OF t
)
UPDATE inbox_items i
SET snoozed_until = @until,
    returned_at = @until,
    archived_at = NULL,
    read_at = NULL,
    details = i.details - 'snooze_arrival'
FROM target
WHERE i.workspace_id = @workspace_id
  AND i.id = target.id;

-- name: ReuseArchivedIssueReminder :execrows
WITH target AS (
    SELECT t.id
    FROM inbox_items t
    WHERE t.workspace_id = @workspace_id
      AND t.user_id = @user_id
      AND t.issue_id = @issue_id
      AND t.kind = 'issue_reminder'
      AND t.archived_at IS NOT NULL
    ORDER BY t.archived_at DESC, t.id DESC
    LIMIT 1
    FOR UPDATE OF t
)
UPDATE inbox_items i
SET title = @title,
    snoozed_until = @until,
    returned_at = @until,
    archived_at = NULL,
    read_at = NULL,
    details = '{}'::jsonb
FROM target
WHERE i.workspace_id = @workspace_id
  AND i.id = target.id;

-- name: CreateSnoozedIssueReminder :one
INSERT INTO inbox_items (
    workspace_id, user_id, issue_id, kind, title, body, actor_type, actor_id, details,
    read_at, snoozed_until, returned_at, created_at
) VALUES (
    @workspace_id, @user_id, @issue_id, 'issue_reminder', @title, '', 'member', @user_id, '{}'::jsonb,
    NULL, @until, @until, @now
)
RETURNING *;

-- name: UnsnoozeIssueInboxItems :execrows
WITH target AS (
    SELECT t.id
    FROM inbox_items t
    WHERE t.workspace_id = @workspace_id
      AND t.user_id = @user_id
      AND t.issue_id = @issue_id
      AND t.archived_at IS NULL
      AND t.snoozed_until > @now
      AND EXISTS (
          SELECT 1 FROM visible_inbox_items v
          WHERE v.workspace_id = t.workspace_id
            AND v.user_id = t.user_id
            AND v.id = t.id
      )
    ORDER BY t.id
    FOR UPDATE OF t
)
UPDATE inbox_items i
SET snoozed_until = NULL,
    returned_at = @now
FROM target
WHERE i.workspace_id = @workspace_id
  AND i.id = target.id;
