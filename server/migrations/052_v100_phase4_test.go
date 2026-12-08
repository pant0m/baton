package migrations_test

import (
	"slices"
	"testing"

	"github.com/google/uuid"

	"baton/server/internal/migrations"
	"baton/server/internal/testutil"
)

func TestV100Phase4Migration052RoundTrips(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	pool := testutil.NewEmptyDB(t)
	if _, err := migrations.Up(ctx, pool, migrationsThrough(t, 51)); err != nil {
		t.Fatalf("migrate to 051: %v", err)
	}

	wsID := uuid.New()
	userID := uuid.New()
	agentID := uuid.New()

	schema := migrationsThrough(t, 52)
	want := []string{"052_v100_phase4_search_im_oauth_mcp"}

	applied, err := migrations.Up(ctx, pool, schema)
	if err != nil || !slices.Equal(applied, want) {
		t.Fatalf("up 052 = %v, %v", applied, err)
	}
	if got := foreignKeys(t, pool); len(got) != 0 {
		t.Fatalf("foreign keys at 052 = %v, want none", got)
	}

	// Insert widened IM providers, multi autopilot, status_change run, and OAuth MCP server.
	var chFeishuID, apID uuid.UUID
	if err := pool.QueryRow(ctx, `
		INSERT INTO agent_messaging_channels (workspace_id, agent_id, owner_user_id, provider, app_id, webhook_token, created_at, updated_at)
		VALUES ($1, $2, $3, 'feishu', 'cli_test', 'bat_im_test123', now(), now())
		RETURNING id`, wsID, agentID, userID).Scan(&chFeishuID); err != nil {
		t.Fatalf("insert feishu channel: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO agent_messaging_channels (workspace_id, agent_id, owner_user_id, provider, app_id, webhook_token, created_at, updated_at)
		VALUES ($1, $2, $3, 'slack', 'A123', 'bat_im_test456', now(), now())`, wsID, agentID, userID); err != nil {
		t.Fatalf("insert slack channel: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO autopilots (workspace_id, name, trigger_kind, conditions, created_by, created_at, updated_at)
		VALUES ($1, 'Multi Trigger', 'multi', '{"enable_schedule":true}'::jsonb, $2, now(), now())
		RETURNING id`, wsID, userID).Scan(&apID); err != nil {
		t.Fatalf("insert multi autopilot: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO autopilot_runs (workspace_id, autopilot_id, source, trigger_source, status, created_at)
		VALUES ($1, $2, 'status_change', 'status_change', 'completed', now())`, wsID, apID); err != nil {
		t.Fatalf("insert status_change autopilot run: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO mcp_servers (workspace_id, name, normalized_name, transport, url, oauth_enabled, oauth_status, created_by, created_at, updated_at)
		VALUES ($1, 'remote-mcp', 'remote_mcp', 'http', 'https://mcp.example.com', true, 'connected', $2, now(), now())`, wsID, userID); err != nil {
		t.Fatalf("insert oauth mcp server: %v", err)
	}

	// Revert 052 and verify narrowed constraints and dropped tables cleanly succeed.
	reverted, err := migrations.Down(ctx, pool, schema, 1)
	if err != nil || !slices.Equal(reverted, want) {
		t.Fatalf("down 052 = %v, %v", reverted, err)
	}

	var apTrigger string
	var tablesGone bool
	if err := pool.QueryRow(ctx, `
		SELECT trigger_kind,
		       to_regclass('im_thread_sessions') IS NULL
		       AND to_regclass('im_inbound_dedup') IS NULL
		       AND to_regclass('mcp_oauth_states') IS NULL
		FROM autopilots WHERE id = $1`, apID).Scan(&apTrigger, &tablesGone); err != nil {
		t.Fatal(err)
	}
	if apTrigger != "schedule" || !tablesGone {
		t.Fatalf("after down 052: trigger_kind = %q (want schedule), tablesGone = %t", apTrigger, tablesGone)
	}

	// Re-apply 052 cleanly.
	reapplied, err := migrations.Up(ctx, pool, schema)
	if err != nil || !slices.Equal(reapplied, want) {
		t.Fatalf("re-apply 052 = %v, %v", reapplied, err)
	}
	_ = chFeishuID
}
