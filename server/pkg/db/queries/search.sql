-- name: SearchWorkspaceIssues :many
SELECT i.id, i.number, i.title, i.description, i.status_key, i.project_id, i.updated_at
FROM issues i
WHERE i.workspace_id = @workspace_id
    AND (
        NOT @filter_viewer::boolean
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
        (plainto_tsquery('simple', @q::text) <> ''::tsquery AND to_tsvector('simple', coalesce(i.title, '') || ' ' || coalesce(i.description, '')) @@ plainto_tsquery('simple', @q::text))
        OR i.title ILIKE @pattern::text
        OR i.description ILIKE @pattern::text
    )
ORDER BY
    CASE WHEN i.title ILIKE @pattern::text THEN 1 ELSE 2 END,
    i.updated_at DESC, i.id DESC
LIMIT @page_size;

-- name: GetSearchIssueByNumber :one
SELECT i.id, i.number, i.title, i.description, i.status_key, i.project_id, i.updated_at
FROM issues i
WHERE i.workspace_id = @workspace_id
    AND i.number = @number::int
    AND (
        NOT @filter_viewer::boolean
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
    );

-- name: ListRecentSearchIssues :many
SELECT i.id, i.number, i.title, i.description, i.status_key, i.project_id, i.updated_at
FROM issues i
WHERE i.workspace_id = @workspace_id
    AND (
        NOT @filter_viewer::boolean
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
ORDER BY i.updated_at DESC, i.id DESC
LIMIT @page_size;

-- name: SearchWorkspaceComments :many
SELECT c.id, c.issue_id, c.body, c.updated_at, i.number AS issue_number, i.title AS issue_title, i.project_id
FROM comments c
JOIN issues i ON i.workspace_id = c.workspace_id AND i.id = c.issue_id
WHERE c.workspace_id = @workspace_id
    AND c.deleted_at IS NULL
    AND (
        NOT @filter_viewer::boolean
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
        (plainto_tsquery('simple', @q::text) <> ''::tsquery AND to_tsvector('simple', coalesce(c.body, '')) @@ plainto_tsquery('simple', @q::text))
        OR c.body ILIKE @pattern::text
    )
ORDER BY c.updated_at DESC, c.id DESC
LIMIT @page_size;

-- name: SearchWorkspaceDocs :many
SELECT d.id, d.title, d.content, d.project_id, d.visibility, d.updated_at
FROM docs d
WHERE d.workspace_id = @workspace_id
    AND d.purge_pending_at IS NULL
    AND d.archived_at IS NULL
    AND (
        (d.visibility = 'private'
            AND @allow_private::boolean
            AND NOT @viewer_is_guest::boolean
            AND @viewer_user_id::uuid <> '00000000-0000-0000-0000-000000000000'::uuid
            AND d.created_by_type = 'member'
            AND d.created_by_id = @viewer_user_id::uuid)
        OR (d.visibility = 'workspace' AND (
            NOT @filter_viewer::boolean
            OR (d.project_id IS NULL AND NOT @viewer_is_guest::boolean)
            OR EXISTS (
                SELECT 1 FROM projects p
                WHERE p.workspace_id = d.workspace_id AND p.id = d.project_id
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
        ))
    )
    AND (
        (plainto_tsquery('simple', @q::text) <> ''::tsquery AND to_tsvector('simple', coalesce(d.title, '') || ' ' || coalesce(d.content, '')) @@ plainto_tsquery('simple', @q::text))
        OR d.title ILIKE @pattern::text
        OR d.content ILIKE @pattern::text
    )
ORDER BY
    CASE WHEN d.title ILIKE @pattern::text THEN 0 ELSE 1 END,
    d.updated_at DESC, d.id DESC
LIMIT @page_size;

-- name: SearchWorkspaceProjects :many
SELECT p.id, p.name, p.description, p.status, p.updated_at
FROM projects p
WHERE p.workspace_id = @workspace_id
    AND (
        NOT @filter_viewer::boolean
        OR (NOT @viewer_is_guest::boolean AND (p.visibility = 'workspace'
        OR (p.creator_type = 'member' AND p.creator_id = @viewer_user_id::uuid)
        OR COALESCE(p.lead_type = 'member' AND p.lead_id = @viewer_user_id::uuid, FALSE)))
        OR EXISTS (
            SELECT 1 FROM project_members pm
            WHERE pm.workspace_id = p.workspace_id AND pm.project_id = p.id AND pm.user_id = @viewer_user_id::uuid
        )
    )
    AND (
        (plainto_tsquery('simple', @q::text) <> ''::tsquery AND to_tsvector('simple', coalesce(p.name, '') || ' ' || coalesce(p.description, '')) @@ plainto_tsquery('simple', @q::text))
        OR p.name ILIKE @pattern::text
        OR p.description ILIKE @pattern::text
    )
ORDER BY
    CASE WHEN p.name ILIKE @pattern::text THEN 0 ELSE 1 END,
    p.updated_at DESC, p.id DESC
LIMIT @page_size;

-- name: SearchWorkspaceChatMessages :many
SELECT m.id AS message_id, c.id AS chat_id, c.title AS chat_title, c.visibility, m.body, m.updated_at
FROM chat_messages m
JOIN chats c ON c.workspace_id = m.workspace_id AND c.id = m.chat_id
WHERE m.workspace_id = @workspace_id
    AND c.archived_at IS NULL
    AND m.withdrawn_at IS NULL
    AND c.doc_id IS NULL AND (c.visibility IN ('workspace', 'shared') OR c.owner_user_id = @viewer_user_id)
    AND (
        (plainto_tsquery('simple', @q::text) <> ''::tsquery AND to_tsvector('simple', coalesce(m.body, '')) @@ plainto_tsquery('simple', @q::text))
        OR m.body ILIKE @pattern::text
    )
ORDER BY m.updated_at DESC, m.id DESC
LIMIT @page_size;

-- name: SearchWorkspaceChatsByTitle :many
SELECT c.id AS chat_id, c.title AS chat_title, c.visibility, c.updated_at
FROM chats c
WHERE c.workspace_id = @workspace_id
    AND c.archived_at IS NULL
    AND c.doc_id IS NULL AND (c.visibility IN ('workspace', 'shared') OR c.owner_user_id = @viewer_user_id)
    AND (
        (plainto_tsquery('simple', @q::text) <> ''::tsquery AND to_tsvector('simple', coalesce(c.title, '')) @@ plainto_tsquery('simple', @q::text))
        OR c.title ILIKE @pattern::text
    )
ORDER BY c.updated_at DESC, c.id DESC
LIMIT @page_size;
