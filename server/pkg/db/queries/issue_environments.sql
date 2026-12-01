-- name: ListIssueEnvironments :many
SELECT * FROM issue_environments
WHERE workspace_id = $1 AND issue_id = $2
ORDER BY updated_at DESC, id DESC;

-- name: GetIssueEnvironment :one
SELECT * FROM issue_environments
WHERE workspace_id = $1 AND issue_id = $2 AND id = $3;

-- name: GetIssueEnvironmentByLocalKey :one
SELECT * FROM issue_environments
WHERE workspace_id = $1 AND issue_id = $2 AND local_key = $3;

-- name: UpsertIssueEnvironment :one
INSERT INTO issue_environments (
    workspace_id, issue_id, run_id, runtime_id, local_key, name, label, kind,
    url, port, state, detail, log_excerpt, controllable, started_at, ended_at,
    created_at, updated_at
) VALUES (
    @workspace_id, @issue_id, @run_id, @runtime_id, @local_key, @name, @label, @kind,
    @url, @port, @state, @detail, @log_excerpt, @controllable, @started_at, @ended_at,
    @created_at, @updated_at
)
ON CONFLICT (workspace_id, issue_id, local_key) DO UPDATE SET
    run_id = COALESCE(EXCLUDED.run_id, issue_environments.run_id),
    runtime_id = COALESCE(EXCLUDED.runtime_id, issue_environments.runtime_id),
    name = EXCLUDED.name,
    label = CASE WHEN EXCLUDED.label <> '' THEN EXCLUDED.label ELSE issue_environments.label END,
    kind = CASE WHEN EXCLUDED.kind <> '' THEN EXCLUDED.kind ELSE issue_environments.kind END,
    url = CASE WHEN EXCLUDED.url <> '' OR EXCLUDED.state IN ('starting', 'running') THEN EXCLUDED.url ELSE issue_environments.url END,
    port = CASE WHEN EXCLUDED.port > 0 OR EXCLUDED.state IN ('starting', 'running') THEN EXCLUDED.port ELSE issue_environments.port END,
    state = EXCLUDED.state,
    detail = EXCLUDED.detail,
    log_excerpt = CASE WHEN EXCLUDED.log_excerpt <> '' OR EXCLUDED.state = 'starting' THEN EXCLUDED.log_excerpt ELSE issue_environments.log_excerpt END,
    controllable = EXCLUDED.controllable,
    started_at = COALESCE(EXCLUDED.started_at, issue_environments.started_at),
    ended_at = CASE WHEN EXCLUDED.state IN ('starting', 'running') THEN NULL ELSE COALESCE(EXCLUDED.ended_at, issue_environments.ended_at) END,
    updated_at = EXCLUDED.updated_at
RETURNING *;

-- name: DeleteIssueEnvironmentsByIssue :exec
DELETE FROM issue_environments
WHERE workspace_id = $1 AND issue_id = $2;

-- name: ClearIssueEnvironmentsRuntime :exec
UPDATE issue_environments
SET runtime_id = NULL, updated_at = @updated_at
WHERE workspace_id = @workspace_id AND runtime_id = @runtime_id;
