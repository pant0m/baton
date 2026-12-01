-- name: SearchWorkspaceIssues :many
SELECT id, number, title, description, status_key, project_id, updated_at
FROM issues
WHERE workspace_id = @workspace_id
    AND (
        (plainto_tsquery('simple', @q::text) <> ''::tsquery AND to_tsvector('simple', coalesce(title, '') || ' ' || coalesce(description, '')) @@ plainto_tsquery('simple', @q::text))
        OR title ILIKE '%' || @escaped_q::text || '%' ESCAPE '\'
        OR description ILIKE '%' || @escaped_q::text || '%' ESCAPE '\'
        OR (@issue_prefix::text || '-' || number::text) ILIKE '%' || @escaped_q::text || '%' ESCAPE '\'
    )
ORDER BY
    CASE WHEN lower(@issue_prefix::text || '-' || number::text) = lower(@q::text) THEN 0
         WHEN title ILIKE '%' || @escaped_q::text || '%' ESCAPE '\' THEN 1
         ELSE 2 END,
    updated_at DESC, id DESC
LIMIT @page_size;

-- name: SearchWorkspaceComments :many
SELECT c.id, c.issue_id, c.body, c.updated_at, i.number AS issue_number, i.title AS issue_title, i.project_id
FROM comments c
JOIN issues i ON i.workspace_id = c.workspace_id AND i.id = c.issue_id
WHERE c.workspace_id = @workspace_id
    AND c.deleted_at IS NULL
    AND (
        (plainto_tsquery('simple', @q::text) <> ''::tsquery AND to_tsvector('simple', coalesce(c.body, '')) @@ plainto_tsquery('simple', @q::text))
        OR c.body ILIKE '%' || @escaped_q::text || '%' ESCAPE '\'
    )
ORDER BY c.updated_at DESC, c.id DESC
LIMIT @page_size;

-- name: SearchWorkspaceDocs :many
SELECT id, title, content, project_id, updated_at
FROM docs
WHERE workspace_id = @workspace_id
    AND archived_at IS NULL
    AND (
        (plainto_tsquery('simple', @q::text) <> ''::tsquery AND to_tsvector('simple', coalesce(title, '') || ' ' || coalesce(content, '')) @@ plainto_tsquery('simple', @q::text))
        OR title ILIKE '%' || @escaped_q::text || '%' ESCAPE '\'
        OR content ILIKE '%' || @escaped_q::text || '%' ESCAPE '\'
    )
ORDER BY
    CASE WHEN title ILIKE '%' || @escaped_q::text || '%' ESCAPE '\' THEN 0 ELSE 1 END,
    updated_at DESC, id DESC
LIMIT @page_size;

-- name: SearchWorkspaceProjects :many
SELECT id, name, description, status, updated_at
FROM projects
WHERE workspace_id = @workspace_id
    AND (
        (plainto_tsquery('simple', @q::text) <> ''::tsquery AND to_tsvector('simple', coalesce(name, '') || ' ' || coalesce(description, '')) @@ plainto_tsquery('simple', @q::text))
        OR name ILIKE '%' || @escaped_q::text || '%' ESCAPE '\'
        OR description ILIKE '%' || @escaped_q::text || '%' ESCAPE '\'
    )
ORDER BY
    CASE WHEN name ILIKE '%' || @escaped_q::text || '%' ESCAPE '\' THEN 0 ELSE 1 END,
    updated_at DESC, id DESC
LIMIT @page_size;

-- name: SearchWorkspaceChatMessages :many
SELECT m.id AS message_id, c.id AS chat_id, c.title AS chat_title, c.visibility, m.body, m.updated_at
FROM chat_messages m
JOIN chats c ON c.workspace_id = m.workspace_id AND c.id = m.chat_id
WHERE m.workspace_id = @workspace_id
    AND c.archived_at IS NULL
    AND m.withdrawn_at IS NULL
    AND (c.visibility IN ('workspace', 'shared') OR c.owner_user_id = @viewer_user_id)
    AND (
        (plainto_tsquery('simple', @q::text) <> ''::tsquery AND to_tsvector('simple', coalesce(m.body, '')) @@ plainto_tsquery('simple', @q::text))
        OR m.body ILIKE '%' || @escaped_q::text || '%' ESCAPE '\'
    )
ORDER BY m.updated_at DESC, m.id DESC
LIMIT @page_size;

-- name: SearchWorkspaceChatsByTitle :many
SELECT c.id AS chat_id, c.title AS chat_title, c.visibility, c.updated_at
FROM chats c
WHERE c.workspace_id = @workspace_id
    AND c.archived_at IS NULL
    AND (c.visibility IN ('workspace', 'shared') OR c.owner_user_id = @viewer_user_id)
    AND (
        (plainto_tsquery('simple', @q::text) <> ''::tsquery AND to_tsvector('simple', coalesce(c.title, '')) @@ plainto_tsquery('simple', @q::text))
        OR c.title ILIKE '%' || @escaped_q::text || '%' ESCAPE '\'
    )
ORDER BY c.updated_at DESC, c.id DESC
LIMIT @page_size;
