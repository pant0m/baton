package migrations_test

import (
	"slices"
	"testing"

	"github.com/google/uuid"

	"baton/server/internal/migrations"
	"baton/server/internal/testutil"
)

func TestMigration038RoundTrips(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	pool := testutil.NewEmptyDB(t)
	through038 := migrationsThrough(t, 38)
	if _, err := migrations.Up(ctx, pool, through038); err != nil {
		t.Fatalf("migrate to 038: %v", err)
	}
	if got := foreignKeys(t, pool); len(got) != 0 {
		t.Fatalf("foreign keys at 038 = %v, want none", got)
	}

	wsID := uuid.New()
	userID := uuid.New()
	agentID := uuid.New()
	peerID := uuid.New()
	squadID := uuid.New()
	issueID := uuid.New()
	runID := uuid.New()

	// Negative or zero budgets must be rejected by CHECK constraints.
	if _, err := pool.Exec(ctx, `
		INSERT INTO agents (id, workspace_id, name, max_run_tokens, created_by, created_at, updated_at)
		VALUES ($1, $2, 'BadTokens', 0, $3, now(), now())`, uuid.New(), wsID, userID); err == nil {
		t.Fatal("expected agents_max_run_tokens_check to reject 0")
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO agents (id, workspace_id, name, max_run_cost_usd, created_by, created_at, updated_at)
		VALUES ($1, $2, 'BadCost', -0.5, $3, now(), now())`, uuid.New(), wsID, userID); err == nil {
		t.Fatal("expected agents_max_run_cost_usd_check to reject negative cost")
	}

	if _, err := pool.Exec(ctx, `
		INSERT INTO agents (id, workspace_id, name, max_run_tokens, max_run_cost_usd, doom_loop_protection, created_by, created_at, updated_at)
		VALUES ($1, $2, 'Guarded', 50000, 2.5, false, $3, now(), now())`, agentID, wsID, userID); err != nil {
		t.Fatalf("insert guarded agent: %v", err)
	}

	for _, mode := range []string{"parallel_review", "maker_checker"} {
		if _, err := pool.Exec(ctx, `
			INSERT INTO squads (id, workspace_id, name, mode, leader_agent_id, created_by, created_at, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6, now(), now())`, uuid.New(), wsID, "Squad-"+mode, mode, agentID, userID); err != nil {
			t.Fatalf("insert squad mode %s: %v", mode, err)
		}
	}

	for _, triggerKind := range []string{"squad_parallel", "squad_synthesis", "squad_review", "ci_fix"} {
		if _, err := pool.Exec(ctx, `
			INSERT INTO runs (id, workspace_id, issue_id, agent_id, trigger_kind, triggered_by_type, triggered_by_id, status, pr_url, created_at, updated_at)
			VALUES ($1, $2, $3, $4, $5, 'member', $6, 'completed', 'https://github.com/acme/repo/pull/1', now(), now())`,
			uuid.New(), wsID, issueID, agentID, triggerKind, userID); err != nil {
			t.Fatalf("insert run trigger_kind %s: %v", triggerKind, err)
		}
	}

	for _, outcome := range []string{"parallel_fanout", "parallel_synthesis", "maker_checker_review", "maker_checker_return", "maker_checker_pass"} {
		if _, err := pool.Exec(ctx, `
			INSERT INTO squad_handoffs (workspace_id, issue_id, squad_id, from_agent_id, to_type, to_id, run_id, outcome, created_at)
			VALUES ($1, $2, $3, $4, 'agent', $5, $6, $7, now())`,
			wsID, issueID, squadID, agentID, peerID, runID, outcome); err != nil {
			t.Fatalf("insert squad_handoffs outcome %s: %v", outcome, err)
		}
	}

	reverted, err := migrations.Down(ctx, pool, through038, 1)
	if err != nil || !slices.Equal(reverted, []string{"038_p1_guardrails_ship_squads"}) {
		t.Fatalf("Down(1) = %v, %v", reverted, err)
	}
	if got := foreignKeys(t, pool); len(got) != 0 {
		t.Fatalf("foreign keys after reverting 038 = %v, want none", got)
	}

	applied, err := migrations.Up(ctx, pool, through038)
	if err != nil || !slices.Equal(applied, []string{"038_p1_guardrails_ship_squads"}) {
		t.Fatalf("re-apply 038 = %v, %v", applied, err)
	}
	if got := foreignKeys(t, pool); len(got) != 0 {
		t.Fatalf("foreign keys after re-applying 038 = %v, want none", got)
	}
}
