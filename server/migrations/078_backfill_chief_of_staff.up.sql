-- Keep concurrent agent creates and renames from taking the selected name.
LOCK TABLE agents IN SHARE ROW EXCLUSIVE MODE;

WITH RECURSIVE candidates (workspace_id, created_by, suffix, name) AS (
    SELECT w.id, creator.user_id, 0, '接力官'::text
    FROM workspaces w
    CROSS JOIN LATERAL (
        SELECT m.user_id FROM members m WHERE m.workspace_id = w.id
        ORDER BY (m.role = 'owner') DESC, m.created_at, m.id
        LIMIT 1
    ) creator
    WHERE NOT EXISTS (
        SELECT 1 FROM agents a WHERE a.workspace_id = w.id AND a.is_chief_of_staff
    )
    UNION ALL
    SELECT c.workspace_id, c.created_by, c.suffix + 1,
           CASE WHEN c.suffix = 0 THEN '接力官（默认）'
                ELSE format('接力官（默认%s）', c.suffix + 1) END
    FROM candidates c
    JOIN agents a ON a.workspace_id = c.workspace_id
                 AND a.archived_at IS NULL AND lower(a.name) = c.name
)
INSERT INTO agents (workspace_id, created_by, name, description, is_chief_of_staff,
                    visibility, runtime_id, created_at, updated_at)
SELECT DISTINCT ON (c.workspace_id) c.workspace_id, c.created_by, c.name,
       '工作区总控：负责理解目标、导入项目、组建多角色智能体团队与协作小队，并协调任务派发与验收。',
       true, 'workspace',
       (SELECT r.id FROM runtimes r WHERE r.workspace_id = c.workspace_id ORDER BY r.created_at, r.id LIMIT 1),
       now(), now()
FROM candidates c
ORDER BY c.workspace_id, c.suffix DESC
ON CONFLICT DO NOTHING;
