-- name: ConnectedIssueReaders :many
SELECT m.user_id FROM members m
JOIN issues i ON i.workspace_id = m.workspace_id AND i.id = @issue_id
LEFT JOIN projects p ON p.workspace_id = i.workspace_id AND p.id = i.project_id
WHERE m.workspace_id = @workspace_id AND m.user_id = ANY(@user_ids::uuid[])
  AND ((m.role <> 'guest' AND (i.project_id IS NULL OR m.role = 'owner' OR p.visibility = 'workspace'
      OR (p.creator_type = 'member' AND p.creator_id = m.user_id)
      OR (p.lead_type = 'member' AND p.lead_id = m.user_id)))
    OR (p.id IS NOT NULL AND EXISTS (SELECT 1 FROM project_members pm WHERE pm.workspace_id = i.workspace_id
        AND pm.project_id = i.project_id AND pm.user_id = m.user_id)));

-- name: NextIssueNumber :one
INSERT INTO workspace_issue_counters (workspace_id, issue_counter)
VALUES (@workspace_id, 1)
ON CONFLICT (workspace_id) DO UPDATE
SET issue_counter = workspace_issue_counters.issue_counter + 1
RETURNING issue_counter;

-- name: GetIssue :one
SELECT * FROM issues WHERE workspace_id = @workspace_id AND id = @id;

-- name: GetIssueByNumber :one
SELECT * FROM issues WHERE workspace_id = @workspace_id AND number = @number;

-- name: LockIssueForWrite :one
SELECT * FROM issues WHERE workspace_id = @workspace_id AND id = @id
FOR UPDATE;

-- name: LockIssueForShare :one
SELECT * FROM issues WHERE workspace_id = @workspace_id AND id = @id
FOR SHARE;

-- name: LockIssueAndChildren :many
SELECT id FROM issues WHERE workspace_id = @workspace_id AND (id = @id OR parent_id = @id OR duplicate_of_id = @id)
ORDER BY id FOR UPDATE;

-- name: LockProjectIssues :many
SELECT id FROM issues WHERE workspace_id = @workspace_id AND project_id = @project_id
ORDER BY id FOR UPDATE;

-- name: IssuePositionAtTop :one
SELECT COALESCE(min(position) - 1024, 0)::double precision AS position
FROM issues WHERE workspace_id = @workspace_id AND status_key = @status_key;

-- name: CreateIssue :one
INSERT INTO issues (
    workspace_id, number, title, description, status_key, priority, assignee_type, assignee_id,
    creator_type, creator_id, project_id, parent_id, start_date, due_date, position, created_at, updated_at, acceptance_criteria,
    issue_type_key, custom_fields, owner_id, on_behalf_of_user_id
)
VALUES (
    @workspace_id, @number, @title, @description, @status_key, @priority, @assignee_type, @assignee_id,
    @creator_type, @creator_id, @project_id, @parent_id, @start_date, @due_date, @position, @created_at, @created_at, @acceptance_criteria,
    COALESCE(NULLIF(@issue_type_key::text, ''), 'task'), COALESCE(sqlc.narg(custom_fields)::jsonb, '{}'::jsonb), @owner_id,
    sqlc.narg(on_behalf_of_user_id)
)
RETURNING *;

-- name: UpdateIssue :one
UPDATE issues
SET title = @title, description = @description, status_key = @status_key, priority = @priority,
    acceptance_criteria = @acceptance_criteria,
    issue_type_key = @issue_type_key, custom_fields = @custom_fields, owner_id = @owner_id,
    assignee_type = @assignee_type, assignee_id = @assignee_id, project_id = @project_id,
    parent_id = @parent_id, start_date = @start_date, due_date = @due_date, position = @position,
    self_completed = @self_completed,
    revision = revision + CASE WHEN title <> @title OR description <> @description OR @attachments_changed::boolean THEN 1 ELSE 0 END,
    title_revision = title_revision + CASE WHEN title <> @title THEN 1 ELSE 0 END,
    description_revision = description_revision + CASE WHEN description <> @description OR @attachments_changed::boolean THEN 1 ELSE 0 END,
    updated_at = @updated_at
WHERE workspace_id = @workspace_id AND id = @id
RETURNING *;

-- name: UpdateIssueAttachmentRevision :one
UPDATE issues SET revision = revision + 1, description_revision = description_revision + 1, updated_at = @updated_at
WHERE workspace_id = @workspace_id AND id = @id
RETURNING *;

-- name: ClearIssueParents :many
UPDATE issues SET parent_id = NULL, updated_at = @updated_at
WHERE workspace_id = @workspace_id AND parent_id = @parent_id
RETURNING id, status_key;

-- name: DetachProjectIssues :many
UPDATE issues SET project_id = NULL, updated_at = @updated_at
WHERE workspace_id = @workspace_id AND project_id = @project_id
RETURNING id;

-- name: DeleteIssue :exec
DELETE FROM issues WHERE workspace_id = @workspace_id AND id = @id;

-- name: CountIssueChildren :one
SELECT count(*) AS total, count(*) FILTER (WHERE s.category IN ('done', 'closed')) AS done
FROM issues i
LEFT JOIN issue_statuses s ON s.workspace_id = i.workspace_id AND s.key = i.status_key
WHERE i.workspace_id = @workspace_id AND i.parent_id = @parent_id;

-- name: CountIssuesUsingStatus :one
SELECT count(*) FROM issues WHERE workspace_id = @workspace_id AND status_key = @status_key;

-- name: CountIssuesOnWorkflowStep :one
SELECT count(*) FROM issues i
LEFT JOIN projects p ON p.workspace_id = i.workspace_id AND p.id = i.project_id
LEFT JOIN issue_types t ON t.workspace_id = i.workspace_id AND t.key = i.issue_type_key
LEFT JOIN workflows tw ON tw.workspace_id = t.workspace_id AND tw.id = t.workflow_id AND tw.deleted_at IS NULL
JOIN workflows w ON w.workspace_id = i.workspace_id AND w.id = @workflow_id AND w.deleted_at IS NULL
WHERE i.workspace_id = @workspace_id AND i.status_key = @status_key
    AND (COALESCE(tw.id, p.workflow_id) = w.id OR (tw.id IS NULL AND i.project_id IS NULL AND w.is_default));

-- name: CountProjectIssueProgress :many
SELECT i.project_id,
    count(*) FILTER (WHERE s.category = 'done') AS done,
    count(*) FILTER (WHERE s.category = 'closed') AS cancelled,
    count(*) FILTER (WHERE s.category IS DISTINCT FROM 'closed') AS total
FROM issues i
LEFT JOIN issue_statuses s ON s.workspace_id = i.workspace_id AND s.key = i.status_key
WHERE i.workspace_id = @workspace_id AND i.project_id = ANY(@project_ids::uuid[])
GROUP BY i.project_id;

-- name: ListIssues :many
WITH entries AS (
    SELECT i.id, i.workspace_id,
        (CASE @sort_key::text
            WHEN 'position' THEN i.position
            WHEN 'priority' THEN (CASE i.priority WHEN 'urgent' THEN 1 WHEN 'high' THEN 2
                WHEN 'medium' THEN 3 WHEN 'low' THEN 4 ELSE 5 END) * @direction::int
            ELSE 0
        END)::double precision AS sort_primary,
        (CASE @sort_key::text
            WHEN 'position' THEN -extract(epoch FROM i.created_at) * 1000000
            WHEN 'priority' THEN 0
            WHEN 'updated' THEN extract(epoch FROM i.updated_at) * 1000000 * @direction::int
            WHEN 'created' THEN extract(epoch FROM i.created_at) * 1000000 * @direction::int
            WHEN 'number' THEN i.number::bigint * @direction::int
        END)::bigint AS sort_value,
        (CASE WHEN @sort_key::text = 'priority' THEN i.position ELSE 0 END)::double precision AS sort_position
    FROM issues i
    WHERE i.workspace_id = @workspace_id
        AND (
            NOT @filter_viewer::boolean
            OR i.id = sqlc.narg(always_visible_issue_id)::uuid
            OR (@always_visible_children::boolean AND i.parent_id = sqlc.narg(always_visible_issue_id)::uuid)
            OR (i.project_id IS NULL AND NOT @viewer_is_guest::boolean)
            OR EXISTS (
                SELECT 1 FROM projects p
                WHERE p.workspace_id = i.workspace_id AND p.id = i.project_id
                    AND (
                        (NOT @viewer_is_guest::boolean AND (p.visibility = 'workspace'
                        OR (p.creator_type = 'member' AND p.creator_id = @viewer_user_id::uuid)
                        OR COALESCE(p.lead_type = 'member' AND p.lead_id = @viewer_user_id::uuid, FALSE)))
                        OR EXISTS (
                            SELECT 1 FROM project_members pm
                            WHERE pm.workspace_id = p.workspace_id AND pm.project_id = p.id AND pm.user_id = @viewer_user_id::uuid
                        )
                    )
            )
        )
        AND (
            (COALESCE(cardinality(@project_ids::uuid[]), 0) = 0 AND NOT @without_project::boolean)
            OR (COALESCE(cardinality(@project_ids::uuid[]), 0) > 0 AND i.project_id = ANY(@project_ids::uuid[]))
            OR (@without_project::boolean AND i.project_id IS NULL)
        )
        AND (@property_values::jsonb = '{}'::jsonb OR i.property_values @> @property_values::jsonb)
        AND (COALESCE(cardinality(@status_keys::text[]), 0) = 0 OR i.status_key = ANY(@status_keys::text[]))
        AND (
            (COALESCE(cardinality(@assignee_refs::text[]), 0) = 0 AND NOT @without_assignee::boolean)
            OR (COALESCE(cardinality(@assignee_refs::text[]), 0) > 0 AND i.assignee_type IS NOT NULL AND i.assignee_id IS NOT NULL
                AND (i.assignee_type || ':' || i.assignee_id::text) = ANY(@assignee_refs::text[]))
            OR (@without_assignee::boolean AND i.assignee_type IS NULL AND i.assignee_id IS NULL)
        )
        AND (
            @assignee_type_filter::text = ''
            OR (@assignee_type_filter::text = 'unassigned' AND i.assignee_type IS NULL AND i.assignee_id IS NULL)
            OR (@assignee_type_filter::text <> 'unassigned' AND i.assignee_type = @assignee_type_filter::text)
        )
        AND (COALESCE(cardinality(@priorities::text[]), 0) = 0 OR i.priority = ANY(@priorities::text[]))
        AND (@type_key::text = '' OR i.issue_type_key = @type_key::text)
        AND (sqlc.narg(parent_id)::uuid IS NULL OR i.parent_id = sqlc.narg(parent_id))
        AND (NOT @exclude_subtasks::boolean OR i.parent_id IS NULL)
        AND (CASE WHEN @exact_number::int > 0 THEN i.number = @exact_number
                  ELSE @pattern::text = '' OR i.title ILIKE @pattern::text END)
        AND (COALESCE(cardinality(@creator_refs::text[]), 0) = 0 OR (i.creator_type || ':' || i.creator_id::text) = ANY(@creator_refs::text[]))
        AND (COALESCE(cardinality(@label_ids::uuid[]), 0) = 0 OR EXISTS (
            SELECT 1 FROM issue_labels il
            WHERE il.workspace_id = i.workspace_id AND il.issue_id = i.id AND il.label_id = ANY(@label_ids::uuid[])
        ))
        AND (sqlc.narg(created_after)::timestamptz IS NULL OR i.created_at >= sqlc.narg(created_after)::timestamptz)
        AND (sqlc.narg(updated_after)::timestamptz IS NULL OR i.updated_at >= sqlc.narg(updated_after)::timestamptz)
        AND (
            @agent_status::text = ''
            OR (@agent_status::text = 'running' AND EXISTS (
                SELECT 1 FROM runs r WHERE r.workspace_id = i.workspace_id AND r.issue_id = i.id AND r.status IN ('queued', 'claimed', 'running')
            ))
            OR (@agent_status::text = 'waiting' AND (
                EXISTS (SELECT 1 FROM wakeups w WHERE w.workspace_id = i.workspace_id AND w.issue_id = i.id AND w.status = 'pending')
                OR EXISTS (
                    SELECT 1 FROM issue_dependencies d
                    JOIN issues b ON b.workspace_id = d.workspace_id AND b.id = d.blocker_id
                    JOIN issue_statuses bs ON bs.workspace_id = b.workspace_id AND bs.key = b.status_key
                    WHERE d.workspace_id = i.workspace_id AND d.issue_id = i.id AND bs.category <> 'done'
                )
                OR i.dependency_start_held
            ))
            OR (@agent_status::text = 'failed' AND COALESCE((
                SELECT r.status FROM runs r WHERE r.workspace_id = i.workspace_id AND r.issue_id = i.id ORDER BY r.created_at DESC, r.id DESC LIMIT 1
            ), '') = 'failed')
            OR (@agent_status::text = 'idle'
                AND NOT EXISTS (SELECT 1 FROM runs r WHERE r.workspace_id = i.workspace_id AND r.issue_id = i.id AND r.status IN ('queued', 'claimed', 'running'))
                AND COALESCE((SELECT r.status FROM runs r WHERE r.workspace_id = i.workspace_id AND r.issue_id = i.id ORDER BY r.created_at DESC, r.id DESC LIMIT 1), '') <> 'failed'
                AND NOT EXISTS (SELECT 1 FROM wakeups w WHERE w.workspace_id = i.workspace_id AND w.issue_id = i.id AND w.status = 'pending')
                AND NOT EXISTS (
                    SELECT 1 FROM issue_dependencies d
                    JOIN issues b ON b.workspace_id = d.workspace_id AND b.id = d.blocker_id
                    JOIN issue_statuses bs ON bs.workspace_id = b.workspace_id AND bs.key = b.status_key
                    WHERE d.workspace_id = i.workspace_id AND d.issue_id = i.id AND bs.category <> 'done'
                )
                AND NOT i.dependency_start_held
            )
        )
        AND (
            @read_state::text = ''
            OR (@read_state::text = 'unread' AND sqlc.narg(current_user_id)::uuid IS NOT NULL
                AND NOT (i.creator_type = 'member' AND i.creator_id = sqlc.narg(current_user_id)::uuid AND i.updated_at = i.created_at)
                AND NOT EXISTS (
                    SELECT 1 FROM issue_reads ir
                    WHERE ir.workspace_id = i.workspace_id AND ir.issue_id = i.id AND ir.user_id = sqlc.narg(current_user_id)::uuid
                        AND ir.last_read_at >= i.updated_at
                ))
            OR (@read_state::text = 'read' AND sqlc.narg(current_user_id)::uuid IS NOT NULL
                AND ((i.creator_type = 'member' AND i.creator_id = sqlc.narg(current_user_id)::uuid AND i.updated_at = i.created_at)
                    OR EXISTS (
                        SELECT 1 FROM issue_reads ir
                        WHERE ir.workspace_id = i.workspace_id AND ir.issue_id = i.id AND ir.user_id = sqlc.narg(current_user_id)::uuid
                            AND ir.last_read_at >= i.updated_at
                    )))
        )
        AND (
            @subscribed_filter::text = ''
            OR (@subscribed_filter::text = 'true' AND sqlc.narg(current_user_id)::uuid IS NOT NULL AND EXISTS (
                SELECT 1 FROM issue_subscribers isub
                WHERE isub.workspace_id = i.workspace_id AND isub.issue_id = i.id AND isub.user_id = sqlc.narg(current_user_id)::uuid
            ))
            OR (@subscribed_filter::text = 'false' AND sqlc.narg(current_user_id)::uuid IS NOT NULL AND NOT EXISTS (
                SELECT 1 FROM issue_subscribers isub
                WHERE isub.workspace_id = i.workspace_id AND isub.issue_id = i.id AND isub.user_id = sqlc.narg(current_user_id)::uuid
            ))
        )
        AND (@self_completed_filter::text = '' OR i.self_completed = (@self_completed_filter::text = 'true'))
        AND (
            @relation::text = ''
            OR (@relation::text = 'blocking' AND EXISTS (
                SELECT 1 FROM issue_dependencies d WHERE d.workspace_id = i.workspace_id AND d.blocker_id = i.id
            ))
            OR (@relation::text = 'blocked' AND EXISTS (
                SELECT 1 FROM issue_dependencies d
                JOIN issues b ON b.workspace_id = d.workspace_id AND b.id = d.blocker_id
                JOIN issue_statuses bs ON bs.workspace_id = b.workspace_id AND bs.key = b.status_key
                WHERE d.workspace_id = i.workspace_id AND d.issue_id = i.id AND bs.category <> 'done'
            ))
            OR (@relation::text = 'has_subtasks' AND EXISTS (
                SELECT 1 FROM issues c WHERE c.workspace_id = i.workspace_id AND c.parent_id = i.id
            ))
            OR (@relation::text = 'duplicate' AND i.duplicate_of_id IS NOT NULL)
        )
        AND (COALESCE(cardinality(@project_statuses::text[]), 0) = 0 OR EXISTS (
            SELECT 1 FROM projects ps
            WHERE ps.workspace_id = i.workspace_id AND ps.id = i.project_id AND ps.status = ANY(@project_statuses::text[])
        ))
        AND (
            @due_filter::text = ''
            OR (@due_filter::text = 'overdue' AND i.due_date IS NOT NULL AND i.due_date < @today_date::date)
            OR (@due_filter::text = 'today' AND i.due_date = @today_date::date)
            OR (@due_filter::text = 'week' AND i.due_date IS NOT NULL AND i.due_date >= @today_date::date AND i.due_date <= @week_end_date::date)
            OR (@due_filter::text = 'none' AND i.due_date IS NULL)
        )
        AND (
            @filter_rules_op::text = ''
            OR COALESCE((
                SELECT CASE WHEN @filter_rules_op::text = 'or' THEN bool_or(res) ELSE bool_and(res) END
                FROM (
                    SELECT ((cond->>'op' = 'is_not') <> COALESCE(
                        CASE cond->>'field'
                            WHEN 'status_key' THEN i.status_key = (cond->>'value')
                            WHEN 'priority' THEN i.priority = (cond->>'value')
                            WHEN 'type_key' THEN i.issue_type_key = (cond->>'value')
                            WHEN 'project_id' THEN CASE WHEN (cond->>'value') = 'none' THEN i.project_id IS NULL ELSE i.project_id::text = (cond->>'value') END
                            WHEN 'project_status' THEN EXISTS (
                                SELECT 1 FROM projects ps WHERE ps.workspace_id = i.workspace_id AND ps.id = i.project_id AND ps.status = (cond->>'value')
                            )
                            WHEN 'assignee' THEN CASE WHEN (cond->>'value') = 'none' THEN (i.assignee_type IS NULL AND i.assignee_id IS NULL)
                                ELSE (i.assignee_type IS NOT NULL AND i.assignee_id IS NOT NULL AND (i.assignee_type || ':' || i.assignee_id::text) = (cond->>'value')) END
                            WHEN 'assignee_type' THEN CASE WHEN (cond->>'value') = 'unassigned' THEN (i.assignee_type IS NULL AND i.assignee_id IS NULL)
                                ELSE i.assignee_type = (cond->>'value') END
                            WHEN 'creator' THEN (i.creator_type || ':' || i.creator_id::text) = (cond->>'value')
                            WHEN 'label_id' THEN EXISTS (
                                SELECT 1 FROM issue_labels il WHERE il.workspace_id = i.workspace_id AND il.issue_id = i.id AND il.label_id::text = (cond->>'value')
                            )
                            WHEN 'agent_status' THEN CASE (cond->>'value')
                                WHEN 'running' THEN EXISTS (SELECT 1 FROM runs r WHERE r.workspace_id = i.workspace_id AND r.issue_id = i.id AND r.status IN ('queued', 'claimed', 'running'))
                                WHEN 'waiting' THEN (
                                    EXISTS (SELECT 1 FROM wakeups w WHERE w.workspace_id = i.workspace_id AND w.issue_id = i.id AND w.status = 'pending')
                                    OR EXISTS (SELECT 1 FROM issue_dependencies d JOIN issues b ON b.workspace_id = d.workspace_id AND b.id = d.blocker_id JOIN issue_statuses bs ON bs.workspace_id = b.workspace_id AND bs.key = b.status_key WHERE d.workspace_id = i.workspace_id AND d.issue_id = i.id AND bs.category <> 'done')
                                    OR i.dependency_start_held
                                )
                                WHEN 'failed' THEN COALESCE((SELECT r.status FROM runs r WHERE r.workspace_id = i.workspace_id AND r.issue_id = i.id ORDER BY r.created_at DESC, r.id DESC LIMIT 1), '') = 'failed'
                                WHEN 'idle' THEN (
                                    NOT EXISTS (SELECT 1 FROM runs r WHERE r.workspace_id = i.workspace_id AND r.issue_id = i.id AND r.status IN ('queued', 'claimed', 'running'))
                                    AND COALESCE((SELECT r.status FROM runs r WHERE r.workspace_id = i.workspace_id AND r.issue_id = i.id ORDER BY r.created_at DESC, r.id DESC LIMIT 1), '') <> 'failed'
                                    AND NOT EXISTS (SELECT 1 FROM wakeups w WHERE w.workspace_id = i.workspace_id AND w.issue_id = i.id AND w.status = 'pending')
                                    AND NOT EXISTS (SELECT 1 FROM issue_dependencies d JOIN issues b ON b.workspace_id = d.workspace_id AND b.id = d.blocker_id JOIN issue_statuses bs ON bs.workspace_id = b.workspace_id AND bs.key = b.status_key WHERE d.workspace_id = i.workspace_id AND d.issue_id = i.id AND bs.category <> 'done')
                                    AND NOT i.dependency_start_held
                                )
                                ELSE FALSE
                            END
                            WHEN 'read_state' THEN CASE (cond->>'value')
                                WHEN 'unread' THEN sqlc.narg(current_user_id)::uuid IS NOT NULL
                                    AND NOT (i.creator_type = 'member' AND i.creator_id = sqlc.narg(current_user_id)::uuid AND i.updated_at = i.created_at)
                                    AND NOT EXISTS (SELECT 1 FROM issue_reads ir WHERE ir.workspace_id = i.workspace_id AND ir.issue_id = i.id AND ir.user_id = sqlc.narg(current_user_id)::uuid AND ir.last_read_at >= i.updated_at)
                                WHEN 'read' THEN sqlc.narg(current_user_id)::uuid IS NOT NULL
                                    AND ((i.creator_type = 'member' AND i.creator_id = sqlc.narg(current_user_id)::uuid AND i.updated_at = i.created_at)
                                        OR EXISTS (SELECT 1 FROM issue_reads ir WHERE ir.workspace_id = i.workspace_id AND ir.issue_id = i.id AND ir.user_id = sqlc.narg(current_user_id)::uuid AND ir.last_read_at >= i.updated_at))
                                ELSE FALSE
                            END
                            WHEN 'subscribed' THEN sqlc.narg(current_user_id)::uuid IS NOT NULL
                                AND ((cond->>'value') = 'true') = EXISTS (SELECT 1 FROM issue_subscribers isub WHERE isub.workspace_id = i.workspace_id AND isub.issue_id = i.id AND isub.user_id = sqlc.narg(current_user_id)::uuid)
                            WHEN 'self_completed' THEN i.self_completed = ((cond->>'value') = 'true')
                            WHEN 'relation' THEN CASE (cond->>'value')
                                WHEN 'blocking' THEN EXISTS (SELECT 1 FROM issue_dependencies d WHERE d.workspace_id = i.workspace_id AND d.blocker_id = i.id)
                                WHEN 'blocked' THEN EXISTS (SELECT 1 FROM issue_dependencies d JOIN issues b ON b.workspace_id = d.workspace_id AND b.id = d.blocker_id JOIN issue_statuses bs ON bs.workspace_id = b.workspace_id AND bs.key = b.status_key WHERE d.workspace_id = i.workspace_id AND d.issue_id = i.id AND bs.category <> 'done')
                                WHEN 'has_subtasks' THEN EXISTS (SELECT 1 FROM issues c WHERE c.workspace_id = i.workspace_id AND c.parent_id = i.id)
                                WHEN 'duplicate' THEN i.duplicate_of_id IS NOT NULL
                                ELSE FALSE
                            END
                            WHEN 'due' THEN CASE (cond->>'value')
                                WHEN 'overdue' THEN i.due_date IS NOT NULL AND i.due_date < @today_date::date
                                WHEN 'today' THEN i.due_date = @today_date::date
                                WHEN 'week' THEN i.due_date IS NOT NULL AND i.due_date >= @today_date::date AND i.due_date <= @week_end_date::date
                                WHEN 'none' THEN i.due_date IS NULL
                                ELSE FALSE
                            END
                            WHEN 'q' THEN i.title ILIKE ('%' || replace(replace(replace((cond->>'value'), '\', '\\'), '%', '\%'), '_', '\_') || '%')
                            ELSE FALSE
                        END, FALSE)) AS res
                    FROM jsonb_array_elements(@filter_rules::jsonb) AS cond
                ) evaluated
            ), TRUE)
        )
), page AS (
    SELECT * FROM entries
    WHERE NOT @has_cursor::boolean
        OR (sort_primary, sort_value, sort_position, id) > (@after_primary::double precision, @after_value::bigint, @after_position::double precision, @after_id::uuid)
    ORDER BY sort_primary, sort_value, sort_position, id
    LIMIT @page_size
)
SELECT sqlc.embed(i), page.sort_primary, page.sort_value, page.sort_position,
    (SELECT count(*) FROM issues c WHERE c.workspace_id = i.workspace_id AND c.parent_id = i.id) AS sub_issue_count,
    (SELECT count(*) FROM issues c JOIN issue_statuses s ON s.workspace_id = c.workspace_id AND s.key = c.status_key
        WHERE c.workspace_id = i.workspace_id AND c.parent_id = i.id AND s.category IN ('done', 'closed')) AS sub_issue_done_count
FROM page JOIN issues i ON i.workspace_id = page.workspace_id AND i.id = page.id
ORDER BY page.sort_primary, page.sort_value, page.sort_position, page.id;

-- name: ListIssuesByStatusPosition :many
SELECT sqlc.embed(i),
    i.position::double precision AS sort_primary,
    (-extract(epoch FROM i.created_at) * 1000000)::bigint AS sort_value,
    0::double precision AS sort_position,
    (SELECT count(*) FROM issues c WHERE c.workspace_id = i.workspace_id AND c.parent_id = i.id) AS sub_issue_count,
    (SELECT count(*) FROM issues c JOIN issue_statuses s ON s.workspace_id = c.workspace_id AND s.key = c.status_key
        WHERE c.workspace_id = i.workspace_id AND c.parent_id = i.id AND s.category IN ('done', 'closed')) AS sub_issue_done_count
FROM issues i
WHERE i.workspace_id = @workspace_id
    AND i.status_key = @status_key::text
    AND (
        NOT @filter_viewer::boolean
        OR i.id = sqlc.narg(always_visible_issue_id)::uuid
        OR (@always_visible_children::boolean AND i.parent_id = sqlc.narg(always_visible_issue_id)::uuid)
        OR (i.project_id IS NULL AND NOT @viewer_is_guest::boolean)
        OR EXISTS (
            SELECT 1 FROM projects p
            WHERE p.workspace_id = i.workspace_id AND p.id = i.project_id
                AND (
                    (NOT @viewer_is_guest::boolean AND (p.visibility = 'workspace'
                    OR (p.creator_type = 'member' AND p.creator_id = @viewer_user_id::uuid)
                    OR COALESCE(p.lead_type = 'member' AND p.lead_id = @viewer_user_id::uuid, FALSE)))
                    OR EXISTS (
                        SELECT 1 FROM project_members pm
                        WHERE pm.workspace_id = p.workspace_id AND pm.project_id = p.id AND pm.user_id = @viewer_user_id::uuid
                    )
                )
        )
    )
    AND (
        (COALESCE(cardinality(@project_ids::uuid[]), 0) = 0 AND NOT @without_project::boolean)
        OR (COALESCE(cardinality(@project_ids::uuid[]), 0) > 0 AND i.project_id = ANY(@project_ids::uuid[]))
        OR (@without_project::boolean AND i.project_id IS NULL)
    )
    AND (@property_values::jsonb = '{}'::jsonb OR i.property_values @> @property_values::jsonb)
    AND (
        (COALESCE(cardinality(@assignee_refs::text[]), 0) = 0 AND NOT @without_assignee::boolean)
        OR (COALESCE(cardinality(@assignee_refs::text[]), 0) > 0 AND i.assignee_type IS NOT NULL AND i.assignee_id IS NOT NULL
            AND (i.assignee_type || ':' || i.assignee_id::text) = ANY(@assignee_refs::text[]))
        OR (@without_assignee::boolean AND i.assignee_type IS NULL AND i.assignee_id IS NULL)
    )
    AND (
        @assignee_type_filter::text = ''
        OR (@assignee_type_filter::text = 'unassigned' AND i.assignee_type IS NULL AND i.assignee_id IS NULL)
        OR (@assignee_type_filter::text <> 'unassigned' AND i.assignee_type = @assignee_type_filter::text)
    )
    AND (COALESCE(cardinality(@priorities::text[]), 0) = 0 OR i.priority = ANY(@priorities::text[]))
    AND (@type_key::text = '' OR i.issue_type_key = @type_key::text)
    AND (sqlc.narg(parent_id)::uuid IS NULL OR i.parent_id = sqlc.narg(parent_id))
    AND (NOT @exclude_subtasks::boolean OR i.parent_id IS NULL)
    AND (
        NOT @has_cursor::boolean
        OR (
            i.position >= @after_primary::double precision
            AND (
                i.position > @after_primary::double precision
                OR i.created_at < @after_time::timestamptz
                OR (i.created_at = @after_time::timestamptz AND i.id > @after_id::uuid)
            )
        )
    )
ORDER BY i.position ASC, i.created_at DESC, i.id ASC
LIMIT @page_size;

-- name: ListIssuesByUpdatedDesc :many
SELECT sqlc.embed(i),
    0::double precision AS sort_primary,
    (-extract(epoch FROM i.updated_at) * 1000000)::bigint AS sort_value,
    0::double precision AS sort_position,
    (SELECT count(*) FROM issues c WHERE c.workspace_id = i.workspace_id AND c.parent_id = i.id) AS sub_issue_count,
    (SELECT count(*) FROM issues c JOIN issue_statuses s ON s.workspace_id = c.workspace_id AND s.key = c.status_key
        WHERE c.workspace_id = i.workspace_id AND c.parent_id = i.id AND s.category IN ('done', 'closed')) AS sub_issue_done_count
FROM issues i
WHERE i.workspace_id = @workspace_id
    AND (
        NOT @filter_viewer::boolean
        OR i.id = sqlc.narg(always_visible_issue_id)::uuid
        OR (@always_visible_children::boolean AND i.parent_id = sqlc.narg(always_visible_issue_id)::uuid)
        OR (i.project_id IS NULL AND NOT @viewer_is_guest::boolean)
        OR EXISTS (
            SELECT 1 FROM projects p
            WHERE p.workspace_id = i.workspace_id AND p.id = i.project_id
                AND (
                    (NOT @viewer_is_guest::boolean AND (p.visibility = 'workspace'
                    OR (p.creator_type = 'member' AND p.creator_id = @viewer_user_id::uuid)
                    OR COALESCE(p.lead_type = 'member' AND p.lead_id = @viewer_user_id::uuid, FALSE)))
                    OR EXISTS (
                        SELECT 1 FROM project_members pm
                        WHERE pm.workspace_id = p.workspace_id AND pm.project_id = p.id AND pm.user_id = @viewer_user_id::uuid
                    )
                )
        )
    )
    AND (
        (COALESCE(cardinality(@project_ids::uuid[]), 0) = 0 AND NOT @without_project::boolean)
        OR (COALESCE(cardinality(@project_ids::uuid[]), 0) > 0 AND i.project_id = ANY(@project_ids::uuid[]))
        OR (@without_project::boolean AND i.project_id IS NULL)
    )
    AND (@property_values::jsonb = '{}'::jsonb OR i.property_values @> @property_values::jsonb)
    AND (COALESCE(cardinality(@status_keys::text[]), 0) = 0 OR i.status_key = ANY(@status_keys::text[]))
    AND (
        (COALESCE(cardinality(@assignee_refs::text[]), 0) = 0 AND NOT @without_assignee::boolean)
        OR (COALESCE(cardinality(@assignee_refs::text[]), 0) > 0 AND i.assignee_type IS NOT NULL AND i.assignee_id IS NOT NULL
            AND (i.assignee_type || ':' || i.assignee_id::text) = ANY(@assignee_refs::text[]))
        OR (@without_assignee::boolean AND i.assignee_type IS NULL AND i.assignee_id IS NULL)
    )
    AND (
        @assignee_type_filter::text = ''
        OR (@assignee_type_filter::text = 'unassigned' AND i.assignee_type IS NULL AND i.assignee_id IS NULL)
        OR (@assignee_type_filter::text <> 'unassigned' AND i.assignee_type = @assignee_type_filter::text)
    )
    AND (COALESCE(cardinality(@priorities::text[]), 0) = 0 OR i.priority = ANY(@priorities::text[]))
    AND (@type_key::text = '' OR i.issue_type_key = @type_key::text)
    AND (sqlc.narg(parent_id)::uuid IS NULL OR i.parent_id = sqlc.narg(parent_id))
    AND (NOT @exclude_subtasks::boolean OR i.parent_id IS NULL)
    AND (
        NOT @has_cursor::boolean
        OR (
            i.updated_at <= @after_time::timestamptz
            AND (i.updated_at < @after_time::timestamptz OR i.id > @after_id::uuid)
        )
    )
ORDER BY i.updated_at DESC, i.id ASC
LIMIT @page_size;

-- name: ListIssuesByCreatedDesc :many
SELECT sqlc.embed(i),
    0::double precision AS sort_primary,
    (-extract(epoch FROM i.created_at) * 1000000)::bigint AS sort_value,
    0::double precision AS sort_position,
    (SELECT count(*) FROM issues c WHERE c.workspace_id = i.workspace_id AND c.parent_id = i.id) AS sub_issue_count,
    (SELECT count(*) FROM issues c JOIN issue_statuses s ON s.workspace_id = c.workspace_id AND s.key = c.status_key
        WHERE c.workspace_id = i.workspace_id AND c.parent_id = i.id AND s.category IN ('done', 'closed')) AS sub_issue_done_count
FROM issues i
WHERE i.workspace_id = @workspace_id
    AND (
        NOT @filter_viewer::boolean
        OR i.id = sqlc.narg(always_visible_issue_id)::uuid
        OR (@always_visible_children::boolean AND i.parent_id = sqlc.narg(always_visible_issue_id)::uuid)
        OR (i.project_id IS NULL AND NOT @viewer_is_guest::boolean)
        OR EXISTS (
            SELECT 1 FROM projects p
            WHERE p.workspace_id = i.workspace_id AND p.id = i.project_id
                AND (
                    (NOT @viewer_is_guest::boolean AND (p.visibility = 'workspace'
                    OR (p.creator_type = 'member' AND p.creator_id = @viewer_user_id::uuid)
                    OR COALESCE(p.lead_type = 'member' AND p.lead_id = @viewer_user_id::uuid, FALSE)))
                    OR EXISTS (
                        SELECT 1 FROM project_members pm
                        WHERE pm.workspace_id = p.workspace_id AND pm.project_id = p.id AND pm.user_id = @viewer_user_id::uuid
                    )
                )
        )
    )
    AND (
        (COALESCE(cardinality(@project_ids::uuid[]), 0) = 0 AND NOT @without_project::boolean)
        OR (COALESCE(cardinality(@project_ids::uuid[]), 0) > 0 AND i.project_id = ANY(@project_ids::uuid[]))
        OR (@without_project::boolean AND i.project_id IS NULL)
    )
    AND (@property_values::jsonb = '{}'::jsonb OR i.property_values @> @property_values::jsonb)
    AND (COALESCE(cardinality(@status_keys::text[]), 0) = 0 OR i.status_key = ANY(@status_keys::text[]))
    AND (
        (COALESCE(cardinality(@assignee_refs::text[]), 0) = 0 AND NOT @without_assignee::boolean)
        OR (COALESCE(cardinality(@assignee_refs::text[]), 0) > 0 AND i.assignee_type IS NOT NULL AND i.assignee_id IS NOT NULL
            AND (i.assignee_type || ':' || i.assignee_id::text) = ANY(@assignee_refs::text[]))
        OR (@without_assignee::boolean AND i.assignee_type IS NULL AND i.assignee_id IS NULL)
    )
    AND (
        @assignee_type_filter::text = ''
        OR (@assignee_type_filter::text = 'unassigned' AND i.assignee_type IS NULL AND i.assignee_id IS NULL)
        OR (@assignee_type_filter::text <> 'unassigned' AND i.assignee_type = @assignee_type_filter::text)
    )
    AND (COALESCE(cardinality(@priorities::text[]), 0) = 0 OR i.priority = ANY(@priorities::text[]))
    AND (@type_key::text = '' OR i.issue_type_key = @type_key::text)
    AND (sqlc.narg(parent_id)::uuid IS NULL OR i.parent_id = sqlc.narg(parent_id))
    AND (NOT @exclude_subtasks::boolean OR i.parent_id IS NULL)
    AND (
        NOT @has_cursor::boolean
        OR (
            i.created_at <= @after_time::timestamptz
            AND (i.created_at < @after_time::timestamptz OR i.id > @after_id::uuid)
        )
    )
ORDER BY i.created_at DESC, i.id ASC
LIMIT @page_size;

-- name: AggregateIssues :many
WITH matched AS MATERIALIZED (
SELECT i.id, i.workspace_id, i.status_key, i.issue_type_key, i.assignee_type, i.assignee_id, i.property_values FROM issues i
WHERE i.workspace_id = @workspace_id
    AND (
        NOT @filter_viewer::boolean
        OR i.id = sqlc.narg(always_visible_issue_id)::uuid
        OR (@always_visible_children::boolean AND i.parent_id = sqlc.narg(always_visible_issue_id)::uuid)
        OR (i.project_id IS NULL AND NOT @viewer_is_guest::boolean)
        OR EXISTS (
            SELECT 1 FROM projects p
            WHERE p.workspace_id = i.workspace_id AND p.id = i.project_id
                AND (
                    (NOT @viewer_is_guest::boolean AND (p.visibility = 'workspace'
                    OR (p.creator_type = 'member' AND p.creator_id = @viewer_user_id::uuid)
                    OR COALESCE(p.lead_type = 'member' AND p.lead_id = @viewer_user_id::uuid, FALSE)))
                    OR EXISTS (
                        SELECT 1 FROM project_members pm
                        WHERE pm.workspace_id = p.workspace_id AND pm.project_id = p.id AND pm.user_id = @viewer_user_id::uuid
                    )
                )
        )
    )
    AND (
        (COALESCE(cardinality(@project_ids::uuid[]), 0) = 0 AND NOT @without_project::boolean)
        OR (COALESCE(cardinality(@project_ids::uuid[]), 0) > 0 AND i.project_id = ANY(@project_ids::uuid[]))
        OR (@without_project::boolean AND i.project_id IS NULL)
    )
    AND (@property_values::jsonb = '{}'::jsonb OR i.property_values @> @property_values::jsonb)
    AND (COALESCE(cardinality(@status_keys::text[]), 0) = 0 OR i.status_key = ANY(@status_keys::text[]))
    AND (
        (COALESCE(cardinality(@assignee_refs::text[]), 0) = 0 AND NOT @without_assignee::boolean)
        OR (COALESCE(cardinality(@assignee_refs::text[]), 0) > 0 AND i.assignee_type IS NOT NULL AND i.assignee_id IS NOT NULL
            AND (i.assignee_type || ':' || i.assignee_id::text) = ANY(@assignee_refs::text[]))
        OR (@without_assignee::boolean AND i.assignee_type IS NULL AND i.assignee_id IS NULL)
    )
    AND (
        @assignee_type_filter::text = ''
        OR (@assignee_type_filter::text = 'unassigned' AND i.assignee_type IS NULL AND i.assignee_id IS NULL)
        OR (@assignee_type_filter::text <> 'unassigned' AND i.assignee_type = @assignee_type_filter::text)
    )
    AND (COALESCE(cardinality(@priorities::text[]), 0) = 0 OR i.priority = ANY(@priorities::text[]))
    AND (@type_key::text = '' OR i.issue_type_key = @type_key::text)
    AND (sqlc.narg(parent_id)::uuid IS NULL OR i.parent_id = sqlc.narg(parent_id))
    AND (NOT @exclude_subtasks::boolean OR i.parent_id IS NULL)
    AND (CASE WHEN @exact_number::int > 0 THEN i.number = @exact_number
              ELSE @pattern::text = '' OR i.title ILIKE @pattern::text END)
    AND (COALESCE(cardinality(@creator_refs::text[]), 0) = 0 OR (i.creator_type || ':' || i.creator_id::text) = ANY(@creator_refs::text[]))
    AND (COALESCE(cardinality(@label_ids::uuid[]), 0) = 0 OR EXISTS (
        SELECT 1 FROM issue_labels il
        WHERE il.workspace_id = i.workspace_id AND il.issue_id = i.id AND il.label_id = ANY(@label_ids::uuid[])
    ))
    AND (sqlc.narg(created_after)::timestamptz IS NULL OR i.created_at >= sqlc.narg(created_after)::timestamptz)
    AND (sqlc.narg(updated_after)::timestamptz IS NULL OR i.updated_at >= sqlc.narg(updated_after)::timestamptz)
    AND (
        @agent_status::text = ''
        OR (@agent_status::text = 'running' AND EXISTS (
            SELECT 1 FROM runs r WHERE r.workspace_id = i.workspace_id AND r.issue_id = i.id AND r.status IN ('queued', 'claimed', 'running')
        ))
        OR (@agent_status::text = 'waiting' AND (
            EXISTS (SELECT 1 FROM wakeups w WHERE w.workspace_id = i.workspace_id AND w.issue_id = i.id AND w.status = 'pending')
            OR EXISTS (
                SELECT 1 FROM issue_dependencies d
                JOIN issues b ON b.workspace_id = d.workspace_id AND b.id = d.blocker_id
                JOIN issue_statuses bs ON bs.workspace_id = b.workspace_id AND bs.key = b.status_key
                WHERE d.workspace_id = i.workspace_id AND d.issue_id = i.id AND bs.category <> 'done'
            )
            OR i.dependency_start_held
        ))
        OR (@agent_status::text = 'failed' AND COALESCE((
            SELECT r.status FROM runs r WHERE r.workspace_id = i.workspace_id AND r.issue_id = i.id ORDER BY r.created_at DESC, r.id DESC LIMIT 1
        ), '') = 'failed')
        OR (@agent_status::text = 'idle'
            AND NOT EXISTS (SELECT 1 FROM runs r WHERE r.workspace_id = i.workspace_id AND r.issue_id = i.id AND r.status IN ('queued', 'claimed', 'running'))
            AND COALESCE((SELECT r.status FROM runs r WHERE r.workspace_id = i.workspace_id AND r.issue_id = i.id ORDER BY r.created_at DESC, r.id DESC LIMIT 1), '') <> 'failed'
            AND NOT EXISTS (SELECT 1 FROM wakeups w WHERE w.workspace_id = i.workspace_id AND w.issue_id = i.id AND w.status = 'pending')
            AND NOT EXISTS (
                SELECT 1 FROM issue_dependencies d
                JOIN issues b ON b.workspace_id = d.workspace_id AND b.id = d.blocker_id
                JOIN issue_statuses bs ON bs.workspace_id = b.workspace_id AND bs.key = b.status_key
                WHERE d.workspace_id = i.workspace_id AND d.issue_id = i.id AND bs.category <> 'done'
            )
            AND NOT i.dependency_start_held
        )
    )
    AND (
        @read_state::text = ''
        OR (@read_state::text = 'unread' AND sqlc.narg(current_user_id)::uuid IS NOT NULL
            AND NOT (i.creator_type = 'member' AND i.creator_id = sqlc.narg(current_user_id)::uuid AND i.updated_at = i.created_at)
            AND NOT EXISTS (
                SELECT 1 FROM issue_reads ir
                WHERE ir.workspace_id = i.workspace_id AND ir.issue_id = i.id AND ir.user_id = sqlc.narg(current_user_id)::uuid
                    AND ir.last_read_at >= i.updated_at
            ))
        OR (@read_state::text = 'read' AND sqlc.narg(current_user_id)::uuid IS NOT NULL
            AND ((i.creator_type = 'member' AND i.creator_id = sqlc.narg(current_user_id)::uuid AND i.updated_at = i.created_at)
                OR EXISTS (
                    SELECT 1 FROM issue_reads ir
                    WHERE ir.workspace_id = i.workspace_id AND ir.issue_id = i.id AND ir.user_id = sqlc.narg(current_user_id)::uuid
                        AND ir.last_read_at >= i.updated_at
                )))
    )
    AND (
        @subscribed_filter::text = ''
        OR (@subscribed_filter::text = 'true' AND sqlc.narg(current_user_id)::uuid IS NOT NULL AND EXISTS (
            SELECT 1 FROM issue_subscribers isub
            WHERE isub.workspace_id = i.workspace_id AND isub.issue_id = i.id AND isub.user_id = sqlc.narg(current_user_id)::uuid
        ))
        OR (@subscribed_filter::text = 'false' AND sqlc.narg(current_user_id)::uuid IS NOT NULL AND NOT EXISTS (
            SELECT 1 FROM issue_subscribers isub
            WHERE isub.workspace_id = i.workspace_id AND isub.issue_id = i.id AND isub.user_id = sqlc.narg(current_user_id)::uuid
        ))
    )
    AND (@self_completed_filter::text = '' OR i.self_completed = (@self_completed_filter::text = 'true'))
    AND (
        @relation::text = ''
        OR (@relation::text = 'blocking' AND EXISTS (
            SELECT 1 FROM issue_dependencies d WHERE d.workspace_id = i.workspace_id AND d.blocker_id = i.id
        ))
        OR (@relation::text = 'blocked' AND EXISTS (
            SELECT 1 FROM issue_dependencies d
            JOIN issues b ON b.workspace_id = d.workspace_id AND b.id = d.blocker_id
            JOIN issue_statuses bs ON bs.workspace_id = b.workspace_id AND bs.key = b.status_key
            WHERE d.workspace_id = i.workspace_id AND d.issue_id = i.id AND bs.category <> 'done'
        ))
        OR (@relation::text = 'has_subtasks' AND EXISTS (
            SELECT 1 FROM issues c WHERE c.workspace_id = i.workspace_id AND c.parent_id = i.id
        ))
        OR (@relation::text = 'duplicate' AND i.duplicate_of_id IS NOT NULL)
    )
    AND (COALESCE(cardinality(@project_statuses::text[]), 0) = 0 OR EXISTS (
        SELECT 1 FROM projects ps
        WHERE ps.workspace_id = i.workspace_id AND ps.id = i.project_id AND ps.status = ANY(@project_statuses::text[])
    ))
    AND (
        @due_filter::text = ''
        OR (@due_filter::text = 'overdue' AND i.due_date IS NOT NULL AND i.due_date < @today_date::date)
        OR (@due_filter::text = 'today' AND i.due_date = @today_date::date)
        OR (@due_filter::text = 'week' AND i.due_date IS NOT NULL AND i.due_date >= @today_date::date AND i.due_date <= @week_end_date::date)
        OR (@due_filter::text = 'none' AND i.due_date IS NULL)
    )
    AND (
        @filter_rules_op::text = ''
        OR COALESCE((
            SELECT CASE WHEN @filter_rules_op::text = 'or' THEN bool_or(res) ELSE bool_and(res) END
            FROM (
                SELECT ((cond->>'op' = 'is_not') <> COALESCE(
                    CASE cond->>'field'
                        WHEN 'status_key' THEN i.status_key = (cond->>'value')
                        WHEN 'priority' THEN i.priority = (cond->>'value')
                        WHEN 'type_key' THEN i.issue_type_key = (cond->>'value')
                        WHEN 'project_id' THEN CASE WHEN (cond->>'value') = 'none' THEN i.project_id IS NULL ELSE i.project_id::text = (cond->>'value') END
                        WHEN 'project_status' THEN EXISTS (
                            SELECT 1 FROM projects ps WHERE ps.workspace_id = i.workspace_id AND ps.id = i.project_id AND ps.status = (cond->>'value')
                        )
                        WHEN 'assignee' THEN CASE WHEN (cond->>'value') = 'none' THEN (i.assignee_type IS NULL AND i.assignee_id IS NULL)
                            ELSE (i.assignee_type IS NOT NULL AND i.assignee_id IS NOT NULL AND (i.assignee_type || ':' || i.assignee_id::text) = (cond->>'value')) END
                        WHEN 'assignee_type' THEN CASE WHEN (cond->>'value') = 'unassigned' THEN (i.assignee_type IS NULL AND i.assignee_id IS NULL)
                            ELSE i.assignee_type = (cond->>'value') END
                        WHEN 'creator' THEN (i.creator_type || ':' || i.creator_id::text) = (cond->>'value')
                        WHEN 'label_id' THEN EXISTS (
                            SELECT 1 FROM issue_labels il WHERE il.workspace_id = i.workspace_id AND il.issue_id = i.id AND il.label_id::text = (cond->>'value')
                        )
                        WHEN 'agent_status' THEN CASE (cond->>'value')
                            WHEN 'running' THEN EXISTS (SELECT 1 FROM runs r WHERE r.workspace_id = i.workspace_id AND r.issue_id = i.id AND r.status IN ('queued', 'claimed', 'running'))
                            WHEN 'waiting' THEN (
                                EXISTS (SELECT 1 FROM wakeups w WHERE w.workspace_id = i.workspace_id AND w.issue_id = i.id AND w.status = 'pending')
                                OR EXISTS (SELECT 1 FROM issue_dependencies d JOIN issues b ON b.workspace_id = d.workspace_id AND b.id = d.blocker_id JOIN issue_statuses bs ON bs.workspace_id = b.workspace_id AND bs.key = b.status_key WHERE d.workspace_id = i.workspace_id AND d.issue_id = i.id AND bs.category <> 'done')
                                OR i.dependency_start_held
                            )
                            WHEN 'failed' THEN COALESCE((SELECT r.status FROM runs r WHERE r.workspace_id = i.workspace_id AND r.issue_id = i.id ORDER BY r.created_at DESC, r.id DESC LIMIT 1), '') = 'failed'
                            WHEN 'idle' THEN (
                                NOT EXISTS (SELECT 1 FROM runs r WHERE r.workspace_id = i.workspace_id AND r.issue_id = i.id AND r.status IN ('queued', 'claimed', 'running'))
                                AND COALESCE((SELECT r.status FROM runs r WHERE r.workspace_id = i.workspace_id AND r.issue_id = i.id ORDER BY r.created_at DESC, r.id DESC LIMIT 1), '') <> 'failed'
                                AND NOT EXISTS (SELECT 1 FROM wakeups w WHERE w.workspace_id = i.workspace_id AND w.issue_id = i.id AND w.status = 'pending')
                                AND NOT EXISTS (SELECT 1 FROM issue_dependencies d JOIN issues b ON b.workspace_id = d.workspace_id AND b.id = d.blocker_id JOIN issue_statuses bs ON bs.workspace_id = b.workspace_id AND bs.key = b.status_key WHERE d.workspace_id = i.workspace_id AND d.issue_id = i.id AND bs.category <> 'done')
                                AND NOT i.dependency_start_held
                            )
                            ELSE FALSE
                        END
                        WHEN 'read_state' THEN CASE (cond->>'value')
                            WHEN 'unread' THEN sqlc.narg(current_user_id)::uuid IS NOT NULL
                                AND NOT (i.creator_type = 'member' AND i.creator_id = sqlc.narg(current_user_id)::uuid AND i.updated_at = i.created_at)
                                AND NOT EXISTS (SELECT 1 FROM issue_reads ir WHERE ir.workspace_id = i.workspace_id AND ir.issue_id = i.id AND ir.user_id = sqlc.narg(current_user_id)::uuid AND ir.last_read_at >= i.updated_at)
                            WHEN 'read' THEN sqlc.narg(current_user_id)::uuid IS NOT NULL
                                AND ((i.creator_type = 'member' AND i.creator_id = sqlc.narg(current_user_id)::uuid AND i.updated_at = i.created_at)
                                    OR EXISTS (SELECT 1 FROM issue_reads ir WHERE ir.workspace_id = i.workspace_id AND ir.issue_id = i.id AND ir.user_id = sqlc.narg(current_user_id)::uuid AND ir.last_read_at >= i.updated_at))
                            ELSE FALSE
                        END
                        WHEN 'subscribed' THEN sqlc.narg(current_user_id)::uuid IS NOT NULL
                            AND ((cond->>'value') = 'true') = EXISTS (SELECT 1 FROM issue_subscribers isub WHERE isub.workspace_id = i.workspace_id AND isub.issue_id = i.id AND isub.user_id = sqlc.narg(current_user_id)::uuid)
                        WHEN 'self_completed' THEN i.self_completed = ((cond->>'value') = 'true')
                        WHEN 'relation' THEN CASE (cond->>'value')
                            WHEN 'blocking' THEN EXISTS (SELECT 1 FROM issue_dependencies d WHERE d.workspace_id = i.workspace_id AND d.blocker_id = i.id)
                            WHEN 'blocked' THEN EXISTS (SELECT 1 FROM issue_dependencies d JOIN issues b ON b.workspace_id = d.workspace_id AND b.id = d.blocker_id JOIN issue_statuses bs ON bs.workspace_id = b.workspace_id AND bs.key = b.status_key WHERE d.workspace_id = i.workspace_id AND d.issue_id = i.id AND bs.category <> 'done')
                            WHEN 'has_subtasks' THEN EXISTS (SELECT 1 FROM issues c WHERE c.workspace_id = i.workspace_id AND c.parent_id = i.id)
                            WHEN 'duplicate' THEN i.duplicate_of_id IS NOT NULL
                            ELSE FALSE
                        END
                        WHEN 'due' THEN CASE (cond->>'value')
                            WHEN 'overdue' THEN i.due_date IS NOT NULL AND i.due_date < @today_date::date
                            WHEN 'today' THEN i.due_date = @today_date::date
                            WHEN 'week' THEN i.due_date IS NOT NULL AND i.due_date >= @today_date::date AND i.due_date <= @week_end_date::date
                            WHEN 'none' THEN i.due_date IS NULL
                            ELSE FALSE
                        END
                        WHEN 'q' THEN i.title ILIKE ('%' || replace(replace(replace((cond->>'value'), '\', '\\'), '%', '\%'), '_', '\_') || '%')
                        ELSE FALSE
                    END, FALSE)) AS res
                FROM jsonb_array_elements(@filter_rules::jsonb) AS cond
            ) evaluated
        ), TRUE)
    )
), buckets AS (
    SELECT CASE @group_by::text
        WHEN 'status' THEN m.status_key
        WHEN 'type' THEN m.issue_type_key
        WHEN 'assignee' THEN m.assignee_type || ':' || m.assignee_id::text
        WHEN 'label' THEN il.label_id::text
        WHEN 'property' THEN CASE WHEN jsonb_typeof(item.value) = 'object'
            THEN (item.value->>'type') || ':' || (item.value->>'id')
            ELSE item.value #>> '{}' END
    END AS bucket_key
    FROM matched m
    LEFT JOIN issue_labels il ON @group_by::text = 'label' AND il.workspace_id = m.workspace_id AND il.issue_id = m.id
    LEFT JOIN LATERAL jsonb_array_elements(CASE
        WHEN @group_by::text <> 'property' THEN '[]'::jsonb
        WHEN jsonb_typeof(m.property_values -> @property_id::text) = 'array' THEN m.property_values -> @property_id::text
        ELSE jsonb_build_array(m.property_values -> @property_id::text) END) AS item(value) ON TRUE
    WHERE @group_by::text <> ''
)
SELECT TRUE AS is_total, ''::text AS key, count(*)::bigint AS count FROM matched
UNION ALL
SELECT FALSE AS is_total, COALESCE(bucket_key, '')::text AS key, count(*)::bigint AS count
FROM buckets GROUP BY bucket_key
ORDER BY is_total DESC, count DESC, key;

-- name: IssueColumnPositions :many
SELECT id, position FROM issues
WHERE workspace_id = @workspace_id AND status_key = @status_key
ORDER BY position, created_at DESC, id;

-- name: LockIssueSet :many
SELECT id FROM issues
WHERE workspace_id = @workspace_id AND id = ANY(@ids::uuid[])
ORDER BY id FOR UPDATE;

-- name: RebalanceIssueColumn :exec
UPDATE issues i SET position = (slot.number - 1) * 1024
FROM unnest(@ordered_ids::uuid[]) WITH ORDINALITY AS slot(id, number)
WHERE i.workspace_id = @workspace_id AND i.status_key = @status_key
    AND i.id = slot.id AND i.id IS DISTINCT FROM sqlc.narg(moved_id)::uuid;

-- name: MoveIssue :one
UPDATE issues
SET status_key = @status_key, position = @position, assignee_type = @assignee_type,
    assignee_id = @assignee_id, self_completed = @self_completed, updated_at = @updated_at
WHERE workspace_id = @workspace_id AND id = @id
RETURNING *;

-- name: WouldCreateIssueParentCycle :one
WITH RECURSIVE ancestors AS (
    SELECT p.id, p.parent_id FROM issues p WHERE p.workspace_id = @workspace_id AND p.id = @parent_id::uuid
    UNION
    SELECT i.id, i.parent_id FROM issues i JOIN ancestors a ON i.id = a.parent_id
    WHERE i.workspace_id = @workspace_id
)
SELECT EXISTS (SELECT 1 FROM ancestors WHERE id = @issue_id::uuid);

-- name: ListIssueChildren :many
SELECT sqlc.embed(i),
    (SELECT count(*) FROM issues c WHERE c.workspace_id = i.workspace_id AND c.parent_id = i.id) AS sub_issue_count,
    (SELECT count(*) FROM issues c JOIN issue_statuses s ON s.workspace_id = c.workspace_id AND s.key = c.status_key
        WHERE c.workspace_id = i.workspace_id AND c.parent_id = i.id AND s.category IN ('done', 'closed')) AS sub_issue_done_count
FROM issues i
WHERE i.workspace_id = @workspace_id AND i.parent_id = @parent_id
ORDER BY i.number
LIMIT @page_size;

-- name: ProjectWorkflowMissingStatuses :many
SELECT i.status_key, count(*) AS issue_count
FROM issues i
LEFT JOIN issue_types t ON t.workspace_id = i.workspace_id AND t.key = i.issue_type_key
WHERE i.workspace_id = @workspace_id AND i.project_id = @project_id AND t.workflow_id IS NULL
  AND NOT EXISTS (
    SELECT 1 FROM workflow_steps s
    WHERE s.workspace_id = i.workspace_id AND s.workflow_id = @workflow_id
      AND s.status_key = i.status_key
  )
GROUP BY i.status_key;

-- name: ListIssuesForWorkflowRemap :many
SELECT i.id, i.parent_id, i.status_key FROM issues i
LEFT JOIN issue_types t ON t.workspace_id = i.workspace_id AND t.key = i.issue_type_key
LEFT JOIN workflows tw ON tw.workspace_id = t.workspace_id AND tw.id = t.workflow_id AND tw.deleted_at IS NULL
LEFT JOIN projects p ON p.workspace_id = i.workspace_id AND p.id = i.project_id
LEFT JOIN workflows w ON w.workspace_id = i.workspace_id AND w.id = sqlc.narg(governing_workflow_id)::uuid
WHERE i.workspace_id = @workspace_id
    AND (i.id = ANY(@issue_ids::uuid[])
        OR (t.workflow_id IS NULL AND i.project_id = ANY(@project_ids::uuid[]))
        OR COALESCE(tw.id, p.workflow_id) = w.id
        OR (tw.id IS NULL AND i.project_id IS NULL AND w.is_default))
    AND i.status_key = ANY(@status_keys::text[])
ORDER BY i.position, i.created_at DESC, i.id;

-- name: SetWorkflowRemapIssuePositions :exec
UPDATE issues i
SET status_key = @status_key,
    position = (@positions::double precision[])[moved.slot],
    self_completed = i.self_completed AND EXISTS (
        SELECT 1 FROM issue_statuses s WHERE s.workspace_id = i.workspace_id AND s.key = @status_key AND s.category = 'done'
    ),
    updated_at = @updated_at
FROM unnest(@issue_ids::uuid[]) WITH ORDINALITY AS moved(id, slot)
WHERE i.workspace_id = @workspace_id AND i.id = moved.id;

-- name: ListIssueEventRows :many
SELECT sqlc.embed(i), counts.total, counts.done
FROM issues i
CROSS JOIN LATERAL (
    SELECT count(*) AS total,
        count(*) FILTER (WHERE s.category IN ('done', 'closed')) AS done
    FROM issues c
    LEFT JOIN issue_statuses s ON s.workspace_id = c.workspace_id AND s.key = c.status_key
    WHERE c.workspace_id = i.workspace_id AND c.parent_id = i.id
) counts
WHERE i.workspace_id = @workspace_id AND i.id = ANY(@ids::uuid[])
ORDER BY i.id;

-- name: ListIssuesAssignedToSquad :many
SELECT * FROM issues WHERE workspace_id = @workspace_id AND assignee_type = 'squad' AND assignee_id = @squad_id
ORDER BY id FOR UPDATE;

-- name: TransferIssueSquadToAgent :one
UPDATE issues SET assignee_type = 'agent', assignee_id = @agent_id, updated_at = @updated_at, revision = revision + 1
WHERE workspace_id = @workspace_id AND id = @id AND assignee_type = 'squad' AND assignee_id = @squad_id
RETURNING *;

-- name: ClearIssueSquadAssignee :one
UPDATE issues SET assignee_type = NULL, assignee_id = NULL, updated_at = @updated_at, revision = revision + 1
WHERE workspace_id = @workspace_id AND id = @id AND assignee_type = 'squad' AND assignee_id = @squad_id
RETURNING *;

-- name: ListActiveSquadParentIssues :many
SELECT i.* FROM issues i
WHERE i.workspace_id = @workspace_id
  AND i.status_key = ANY(@status_keys::text[])
  AND i.assignee_type = 'squad'
  AND i.assignee_id = @squad_id
  AND EXISTS (
      SELECT 1 FROM issues c
      WHERE c.workspace_id = i.workspace_id AND c.parent_id = i.id
  )
  AND (
      NOT @filter_viewer::boolean
      OR i.id = sqlc.narg(always_visible_issue_id)::uuid
      OR (i.project_id IS NULL AND NOT EXISTS (SELECT 1 FROM members gm WHERE gm.workspace_id = @workspace_id AND gm.user_id = @viewer_user_id::uuid AND gm.role = 'guest'))
      OR EXISTS (
          SELECT 1 FROM projects p
          WHERE p.workspace_id = i.workspace_id AND p.id = i.project_id
              AND (
                  (NOT EXISTS (SELECT 1 FROM members gm WHERE gm.workspace_id = @workspace_id AND gm.user_id = @viewer_user_id::uuid AND gm.role = 'guest') AND (p.visibility = 'workspace'
                  OR (p.creator_type = 'member' AND p.creator_id = @viewer_user_id::uuid)
                  OR COALESCE(p.lead_type = 'member' AND p.lead_id = @viewer_user_id::uuid, FALSE)))
                  OR EXISTS (
                      SELECT 1 FROM project_members pm
                      WHERE pm.workspace_id = p.workspace_id AND pm.project_id = p.id AND pm.user_id = @viewer_user_id::uuid
                  )
              )
      )
  )
ORDER BY i.updated_at DESC, i.id DESC
LIMIT @page_size;
-- name: ListFinishedChildIssues :many
SELECT i.id, i.number FROM issues i
JOIN issue_statuses s ON s.workspace_id = i.workspace_id AND s.key = i.status_key
WHERE i.workspace_id = @workspace_id AND i.parent_id = @parent_id AND s.category = 'done'
ORDER BY i.number;

-- name: ListOpenChildAgentAssignees :many
SELECT DISTINCT c.assignee_id::uuid AS agent_id
FROM issues c
JOIN issue_statuses s ON s.workspace_id = c.workspace_id AND s.key = c.status_key
WHERE c.workspace_id = @workspace_id
  AND c.parent_id = @parent_id
  AND c.assignee_type = 'agent'
  AND c.assignee_id IS NOT NULL
  AND s.category NOT IN ('done', 'closed');

-- name: FilterViewerVisibleIssueIDs :many
-- An ID with no issue behind it (a deleted issue) stays visible to members, as in ListRuns.
SELECT ids.id::uuid AS id FROM unnest(@issue_ids::uuid[]) AS ids(id)
LEFT JOIN issues i ON i.workspace_id = @workspace_id AND i.id = ids.id
WHERE (i.id IS NULL AND NOT EXISTS (SELECT 1 FROM members gm WHERE gm.workspace_id = @workspace_id AND gm.user_id = @viewer_user_id::uuid AND gm.role = 'guest'))
    OR (
        i.id = sqlc.narg(always_visible_issue_id)::uuid
        OR (@always_visible_children::boolean AND i.parent_id = sqlc.narg(always_visible_issue_id)::uuid)
        OR (i.project_id IS NULL AND NOT EXISTS (SELECT 1 FROM members gm WHERE gm.workspace_id = @workspace_id AND gm.user_id = @viewer_user_id::uuid AND gm.role = 'guest'))
        OR EXISTS (
            SELECT 1 FROM projects p
            WHERE p.workspace_id = i.workspace_id AND p.id = i.project_id
                AND (
                    (NOT EXISTS (SELECT 1 FROM members gm WHERE gm.workspace_id = @workspace_id AND gm.user_id = @viewer_user_id::uuid AND gm.role = 'guest') AND (p.visibility = 'workspace'
                    OR (p.creator_type = 'member' AND p.creator_id = @viewer_user_id::uuid)
                    OR COALESCE(p.lead_type = 'member' AND p.lead_id = @viewer_user_id::uuid, FALSE)))
                    OR EXISTS (
                        SELECT 1 FROM project_members pm
                        WHERE pm.workspace_id = p.workspace_id AND pm.project_id = p.id AND pm.user_id = @viewer_user_id::uuid
                    )
                )
        )
    );

-- name: SetIssueDoneChecks :one
UPDATE issues SET done_checks = sqlc.narg(done_checks)::jsonb, updated_at = @updated_at
WHERE workspace_id = @workspace_id AND id = @id
RETURNING *;
