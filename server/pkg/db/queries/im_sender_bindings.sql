-- name: GetIMSenderBinding :one
SELECT user_id FROM im_sender_bindings
WHERE workspace_id = @workspace_id AND channel_id = @channel_id AND sender_id = @sender_id;

-- name: ListIMSenderBindings :many
SELECT b.id, b.sender_id, c.provider, c.agent_id, a.name AS agent_name, b.created_at,
    (a.archived_at IS NULL AND m.role <> 'guest'
        AND agent_visible_to(a.workspace_id, a.id, a.visibility, a.created_by, b.user_id))::boolean AS agent_available
FROM im_sender_bindings b
JOIN members m ON m.workspace_id = b.workspace_id AND m.user_id = b.user_id
JOIN agent_messaging_channels c ON c.workspace_id = b.workspace_id AND c.id = b.channel_id
JOIN agents a ON a.workspace_id = c.workspace_id AND a.id = c.agent_id
WHERE b.workspace_id = @workspace_id AND b.user_id = @user_id
ORDER BY c.provider, a.name, b.id;

-- name: PutIMBindingCode :exec
INSERT INTO im_binding_codes (workspace_id, channel_id, sender_id, token_hash, expires_at)
VALUES (@workspace_id, @channel_id, @sender_id, @token_hash, @expires_at)
ON CONFLICT (workspace_id, channel_id, sender_id) DO UPDATE
SET token_hash = EXCLUDED.token_hash, expires_at = EXCLUDED.expires_at, used_at = NULL;

-- name: ConsumeIMBindingCode :one
UPDATE im_binding_codes SET used_at = @used_at
WHERE workspace_id = @workspace_id AND token_hash = @token_hash AND expires_at > @used_at AND used_at IS NULL
RETURNING channel_id, sender_id;

-- Used codes stay until they expire so their link can report the binding.
-- name: GetIMBindingCode :one
SELECT channel_id, sender_id, used_at FROM im_binding_codes
WHERE workspace_id = @workspace_id AND token_hash = @token_hash AND expires_at > @now;

-- name: ClearExpiredIMBindingCodes :exec
DELETE FROM im_binding_codes WHERE im_binding_codes.workspace_id = @workspace_id AND ctid IN (
    SELECT c.ctid FROM im_binding_codes c WHERE c.workspace_id = @workspace_id AND c.expires_at <= @used_at
    ORDER BY c.channel_id, c.sender_id FOR UPDATE
);

-- name: CreateIMSenderBinding :execrows
INSERT INTO im_sender_bindings (workspace_id, channel_id, sender_id, user_id, created_at)
VALUES (@workspace_id, @channel_id, @sender_id, @user_id, @created_at)
ON CONFLICT (workspace_id, channel_id, sender_id) DO NOTHING;

-- name: DeleteOwnIMSenderBinding :execrows
DELETE FROM im_sender_bindings WHERE workspace_id = @workspace_id AND user_id = @user_id AND id = @id;

-- name: DeleteMemberIMBindings :exec
DELETE FROM im_sender_bindings WHERE im_sender_bindings.workspace_id = ANY(@workspace_ids::uuid[]) AND id IN (
    SELECT b.id FROM im_sender_bindings b WHERE b.workspace_id = ANY(@workspace_ids::uuid[]) AND b.user_id = @user_id
    ORDER BY b.id FOR UPDATE
);

-- name: DeleteChannelIMBindings :exec
DELETE FROM im_sender_bindings WHERE im_sender_bindings.workspace_id = @workspace_id AND id IN (
    SELECT b.id FROM im_sender_bindings b WHERE b.workspace_id = @workspace_id AND b.channel_id = @channel_id
    ORDER BY b.id FOR UPDATE
);

-- name: DeleteChannelIMBindingCodes :exec
DELETE FROM im_binding_codes WHERE im_binding_codes.workspace_id = @workspace_id AND ctid IN (
    SELECT c.ctid FROM im_binding_codes c WHERE c.workspace_id = @workspace_id AND c.channel_id = @channel_id
    ORDER BY c.sender_id FOR UPDATE
);

-- name: SeenIMInboundEvent :one
SELECT EXISTS(SELECT 1 FROM im_inbound_dedup
    WHERE workspace_id = @workspace_id AND channel_id = @channel_id AND event_key = @event_key);
