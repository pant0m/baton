SET LOCAL lock_timeout = '10s';
DROP INDEX IF EXISTS inbox_app_team_reconnect_idx;
DELETE FROM inbox_items WHERE kind='app_connection_required' AND details ? 'episode';
