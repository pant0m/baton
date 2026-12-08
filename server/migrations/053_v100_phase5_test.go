package migrations_test

import (
	"slices"
	"testing"

	"github.com/google/uuid"

	"baton/server/internal/migrations"
	"baton/server/internal/testutil"
)

func TestV100Phase5Migration053RoundTrips(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	pool := testutil.NewEmptyDB(t)
	if _, err := migrations.Up(ctx, pool, migrationsThrough(t, 52)); err != nil {
		t.Fatalf("migrate to 052: %v", err)
	}

	wsID := uuid.New()
	userID := uuid.New()
	agentID := uuid.New()
	runtimeID := uuid.New()
	projectID := uuid.New()
	inviteID := uuid.New()

	// Seed pre-053 project and single-use workspace invite to verify backfill and round-trip.
	if _, err := pool.Exec(ctx, `
		INSERT INTO projects (id, workspace_id, name, creator_type, creator_id, created_at, updated_at)
		VALUES ($1, $2, 'Legacy Project', 'member', $3, now(), now())`,
		projectID, wsID, userID); err != nil {
		t.Fatalf("insert pre-053 project: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO workspace_invites (id, workspace_id, email, role, token_hash, token_prefix, invited_by, expires_at, created_at)
		VALUES ($1, $2, 'legacy@example.com', 'member', 'hash_legacy_053', 'bati_legacy0', $3, now() + interval '7 days', now())`,
		inviteID, wsID, userID); err != nil {
		t.Fatalf("insert pre-053 invite: %v", err)
	}

	schema := migrationsThrough(t, 53)
	want := []string{"053_v100_phase5_dashboard_security_isolation"}

	applied, err := migrations.Up(ctx, pool, schema)
	if err != nil || !slices.Equal(applied, want) {
		t.Fatalf("up 053 = %v, %v", applied, err)
	}
	if got := foreignKeys(t, pool); len(got) != 0 {
		t.Fatalf("foreign keys at 053 = %v, want none", got)
	}

	var projVisibility string
	var inviteMaxUses *int32
	var inviteUseCount int32
	if err := pool.QueryRow(ctx, `SELECT visibility FROM projects WHERE id = $1`, projectID).Scan(&projVisibility); err != nil {
		t.Fatalf("read project visibility: %v", err)
	}
	if projVisibility != "workspace" {
		t.Fatalf("project visibility = %q, want workspace", projVisibility)
	}
	if err := pool.QueryRow(ctx, `SELECT max_uses, use_count FROM workspace_invites WHERE id = $1`, inviteID).Scan(&inviteMaxUses, &inviteUseCount); err != nil {
		t.Fatalf("read backfilled invite: %v", err)
	}
	if inviteMaxUses == nil || *inviteMaxUses != 1 || inviteUseCount != 0 {
		t.Fatalf("backfilled invite max_uses=%v use_count=%d, want 1 and 0", inviteMaxUses, inviteUseCount)
	}

	// Insert rows into every new Phase 5 table.
	if _, err := pool.Exec(ctx, `
		INSERT INTO runtime_model_pricing (workspace_id, provider, model, input_per_1m, output_per_1m, cache_read_per_1m, cache_write_per_1m, updated_by)
		VALUES ($1, 'vendor-alpha', 'llm-sonnet-pro', 3.0, 15.0, 0.3, 3.75, $2)`, wsID, userID); err != nil {
		t.Fatalf("insert runtime_model_pricing: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO runtime_rate_limits (workspace_id, runtime_id, window_kind, utilization_pct, detail)
		VALUES ($1, $2, '5h', 82.5, 'active quota window')`, wsID, runtimeID); err != nil {
		t.Fatalf("insert runtime_rate_limits: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO data_encryption_keys (workspace_id, key_version, wrapped_dek, status)
		VALUES ($1, 1, 'd3JhcHBlZF9kZWs=', 'active')`, wsID); err != nil {
		t.Fatalf("insert data_encryption_keys: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO agent_secrets (workspace_id, agent_id, env_key, key_version, ciphertext, nonce)
		VALUES ($1, $2, 'CUSTOM_SECRET', 1, 'Y2lwaGVydGV4dA==', 'bm9uY2U=')`, wsID, agentID); err != nil {
		t.Fatalf("insert agent_secrets: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		UPDATE projects SET visibility = 'private' WHERE id = $1`, projectID); err != nil {
		t.Fatalf("set project private: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO project_members (workspace_id, project_id, user_id, role, added_by)
		VALUES ($1, $2, $3, 'lead', $3)`, wsID, projectID, userID); err != nil {
		t.Fatalf("insert project_members: %v", err)
	}

	// Revert 053 and verify dropped tables and columns.
	reverted, err := migrations.Down(ctx, pool, schema, 1)
	if err != nil || !slices.Equal(reverted, want) {
		t.Fatalf("down 053 = %v, %v", reverted, err)
	}

	var tablesGone bool
	if err := pool.QueryRow(ctx, `
		SELECT to_regclass('runtime_model_pricing') IS NULL
		   AND to_regclass('runtime_rate_limits') IS NULL
		   AND to_regclass('data_encryption_keys') IS NULL
		   AND to_regclass('agent_secrets') IS NULL
		   AND to_regclass('project_members') IS NULL`).Scan(&tablesGone); err != nil {
		t.Fatal(err)
	}
	if !tablesGone {
		t.Fatal("expected Phase 5 tables to be dropped after down 053")
	}

	// Re-apply 053 cleanly.
	reapplied, err := migrations.Up(ctx, pool, schema)
	if err != nil || !slices.Equal(reapplied, want) {
		t.Fatalf("re-apply 053 = %v, %v", reapplied, err)
	}
}
