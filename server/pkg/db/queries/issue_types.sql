-- name: SeedIssueTypes :exec
INSERT INTO issue_types (workspace_id, key, name, color, icon, acceptance_template, fields, is_builtin, position, created_at, updated_at)
VALUES
    (@workspace_id, 'task', '通用任务', '#64748b', 'task', '', '[]'::jsonb, true, 0, @now, @now),
    (@workspace_id, 'bug', '缺陷', '#dc2626', 'bug', E'- 根因定位清晰\n- 附带回归测试用例验证修复',
     '[{"key":"repro_env","name":"复现环境","kind":"text","required":false,"placeholder":"如 macOS / Chrome / 生产环境","options":[]},{"key":"repro_steps","name":"复现步骤","kind":"textarea","required":false,"placeholder":"1. 打开页面...\n2. 执行操作...","options":[]}]'::jsonb, true, 1, @now, @now),
    (@workspace_id, 'research', '调研', '#8b5cf6', 'search', E'- 核心问题均有实证结论\n- 给出明确的产品或技术取舍建议',
     '[{"key":"research_questions","name":"待回答问题","kind":"textarea","required":false,"placeholder":"本次调研需要回答的核心问题","options":[]},{"key":"target_scope","name":"调研对象与范围","kind":"text","required":false,"placeholder":"如竞品版本、代码仓库或业务模块","options":[]}]'::jsonb, true, 2, @now, @now)
ON CONFLICT (workspace_id, key) DO NOTHING;

-- name: ListIssueTypes :many
SELECT * FROM issue_types WHERE workspace_id = @workspace_id
ORDER BY position, created_at, id;

-- name: GetIssueTypeByKey :one
SELECT * FROM issue_types WHERE workspace_id = @workspace_id AND key = @key;

-- name: GetIssueType :one
SELECT * FROM issue_types WHERE workspace_id = @workspace_id AND id = @id;

-- name: CreateIssueType :one
INSERT INTO issue_types (workspace_id, key, name, color, icon, description, default_assignee_type,
    default_assignee_id, workflow_id, acceptance_template, fields, position, created_at, updated_at)
VALUES (@workspace_id, @key, @name, @color, @icon, @description, @default_assignee_type,
    @default_assignee_id, @workflow_id, @acceptance_template, @fields, @position, @created_at, @created_at)
RETURNING *;

-- name: UpdateIssueType :one
UPDATE issue_types SET key = @key, name = @name, color = @color, icon = @icon, description = @description,
    default_assignee_type = CASE WHEN @set_default_assignee::boolean THEN sqlc.narg(default_assignee_type)::text ELSE default_assignee_type END,
    default_assignee_id = CASE WHEN @set_default_assignee::boolean THEN sqlc.narg(default_assignee_id)::uuid ELSE default_assignee_id END,
    workflow_id = @workflow_id, acceptance_template = @acceptance_template, fields = @fields,
    position = @position, updated_at = @updated_at
WHERE workspace_id = @workspace_id AND id = @id
RETURNING *;

-- name: DeleteIssueType :exec
DELETE FROM issue_types WHERE workspace_id = @workspace_id AND id = @id;

-- name: ListIssueTypePlacements :many
SELECT i.id, i.status_key, p.workflow_id AS project_workflow_id
FROM issues i
LEFT JOIN projects p ON p.workspace_id = i.workspace_id AND p.id = i.project_id
WHERE i.workspace_id = @workspace_id AND i.issue_type_key = @key
ORDER BY i.id;

-- name: UpdateIssuesForTypeChange :many
UPDATE issues SET issue_type_key = @new_key, custom_fields = custom_fields - @removed_keys::text[], updated_at = @updated_at
WHERE workspace_id = @workspace_id AND issue_type_key = @old_key
    AND (issue_type_key <> @new_key OR custom_fields ?| @removed_keys::text[])
RETURNING id;

-- name: ClearIssueTypeAssignee :many
WITH locked AS MATERIALIZED (
    SELECT t.id FROM issue_types t
    WHERE t.workspace_id = @workspace_id AND (
        (t.default_assignee_type = @actor_type AND t.default_assignee_id = @actor_id)
        OR (@actor_type = 'agent' AND t.default_assignee_type = 'squad' AND EXISTS (
            SELECT 1 FROM squads s
            WHERE s.workspace_id = t.workspace_id AND s.id = t.default_assignee_id AND s.leader_agent_id = @actor_id
        ))
    )
    ORDER BY t.id FOR UPDATE
)
UPDATE issue_types t SET default_assignee_type = NULL, default_assignee_id = NULL, updated_at = @updated_at
WHERE t.workspace_id = @workspace_id AND t.id IN (SELECT locked.id FROM locked)
RETURNING t.id;

-- name: ChangeIssueViewTypeKey :exec
UPDATE issue_views SET filters = CASE WHEN @new_key::text = '' THEN filters - 'type_key'
    ELSE jsonb_set(filters, '{type_key}', to_jsonb(@new_key::text)) END
WHERE workspace_id = @workspace_id AND filters->>'type_key' = @old_key::text;

-- name: GetIssueTypeWorkflow :one
SELECT w.id FROM issue_types t
JOIN workflows w ON w.workspace_id = t.workspace_id AND w.id = t.workflow_id AND w.deleted_at IS NULL
WHERE t.workspace_id = @workspace_id AND t.key = @key;

-- name: LockIssueViewType :one
SELECT id FROM issue_types WHERE workspace_id = @workspace_id AND key = @key
FOR SHARE;
