-- name: ListWorkspaceWebhooks :many
SELECT * FROM workspace_webhooks
WHERE workspace_id = @workspace_id
ORDER BY created_at DESC, id DESC;

-- name: ListEnabledWorkspaceWebhooks :many
SELECT * FROM workspace_webhooks
WHERE workspace_id = @workspace_id
  AND enabled = true AND EXISTS (SELECT 1 FROM workspaces WHERE workspaces.id = workspace_webhooks.workspace_id AND deleted_at IS NULL)
ORDER BY created_at ASC, id ASC;

-- name: GetWorkspaceWebhook :one
SELECT * FROM workspace_webhooks
WHERE workspace_id = @workspace_id
  AND id = @id;

-- name: GetEnabledWebhookByInboundHash :one
SELECT * FROM workspace_webhooks
WHERE inbound_token_hash = @inbound_token_hash AND EXISTS (SELECT 1 FROM workspaces WHERE workspaces.id = workspace_webhooks.workspace_id AND deleted_at IS NULL)
  AND enabled = true;

-- name: CreateWorkspaceWebhook :one
INSERT INTO workspace_webhooks (
    workspace_id, name, kind, target_url, secret, events, enabled,
    inbound_token_hash, inbound_token_prefix, created_by, created_at, updated_at
) VALUES (
    @workspace_id, @name, @kind, @target_url, @secret, @events, @enabled,
    @inbound_token_hash, @inbound_token_prefix, @created_by, @created_at, @updated_at
)
RETURNING *;

-- name: UpdateWorkspaceWebhook :one
UPDATE workspace_webhooks
SET name = @name,
    target_url = @target_url,
    events = @events,
    enabled = @enabled,
    updated_at = @updated_at
WHERE workspace_id = @workspace_id
  AND id = @id
RETURNING *;

-- name: DeleteWorkspaceWebhook :execrows
DELETE FROM workspace_webhooks
WHERE workspace_id = @workspace_id
  AND id = @id;

-- name: RecordWebhookDelivery :one
UPDATE workspace_webhooks
SET last_delivery_status = @last_delivery_status,
    last_delivery_error = @last_delivery_error,
    last_triggered_at = @last_triggered_at,
    updated_at = @updated_at
WHERE workspace_id = @workspace_id
  AND id = @id
RETURNING *;

-- name: TouchWebhookTriggered :exec
UPDATE workspace_webhooks
SET last_triggered_at = @last_triggered_at
WHERE id = @id;
