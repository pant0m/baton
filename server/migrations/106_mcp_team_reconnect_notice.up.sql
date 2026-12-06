SET LOCAL lock_timeout = '10s';
-- Workspace admins get one reconnect notice per failed team authorization, not one per run.
CREATE UNIQUE INDEX inbox_app_team_reconnect_idx ON inbox_items (workspace_id,user_id,(details->>'app_id'),(details->>'episode'))
WHERE kind='app_connection_required' AND details ? 'episode';
