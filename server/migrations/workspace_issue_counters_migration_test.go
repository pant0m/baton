package migrations_test

import (
	"slices"
	"testing"

	"github.com/google/uuid"

	"baton/server/internal/migrations"
	"baton/server/internal/testutil"
)

func TestWorkspaceIssueCountersMigration114RoundTripsAndBackfills(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	pool := testutil.NewEmptyDB(t)

	if _, err := migrations.Up(ctx, pool, migrationsThrough(t, 113)); err != nil {
		t.Fatalf("migrate up through 113: %v", err)
	}

	wsID := uuid.New()
	if _, err := pool.Exec(ctx,
		`INSERT INTO workspaces (id, name, slug, issue_prefix, issue_counter) VALUES ($1, 'Acme', 'acme-m114', 'ACM', 42)`,
		wsID,
	); err != nil {
		t.Fatalf("seed workspace: %v", err)
	}

	through114 := migrationsThrough(t, 114)
	if applied, err := migrations.Up(ctx, pool, through114); err != nil || !slices.Equal(applied, []string{"114_workspace_issue_counters"}) {
		t.Fatalf("Up(114) = %v, %v", applied, err)
	}

	var counter int32
	if err := pool.QueryRow(ctx, `SELECT issue_counter FROM workspace_issue_counters WHERE workspace_id = $1`, wsID).Scan(&counter); err != nil {
		t.Fatalf("read backfilled counter: %v", err)
	}
	if counter != 42 {
		t.Fatalf("backfilled issue_counter = %d, want 42", counter)
	}

	// Simulate an increment through the new counter table and ensure down syncs back.
	if _, err := pool.Exec(ctx, `UPDATE workspace_issue_counters SET issue_counter = 57 WHERE workspace_id = $1`, wsID); err != nil {
		t.Fatalf("increment counter: %v", err)
	}

	if reverted, err := migrations.Down(ctx, pool, through114, 1); err != nil || !slices.Equal(reverted, []string{"114_workspace_issue_counters"}) {
		t.Fatalf("Down(114) = %v, %v", reverted, err)
	}

	var restored int32
	if err := pool.QueryRow(ctx, `SELECT issue_counter FROM workspaces WHERE id = $1`, wsID).Scan(&restored); err != nil {
		t.Fatalf("read restored workspace counter: %v", err)
	}
	if restored != 57 {
		t.Fatalf("restored workspaces.issue_counter = %d, want 57", restored)
	}

	if applied, err := migrations.Up(ctx, pool, through114); err != nil || !slices.Equal(applied, []string{"114_workspace_issue_counters"}) {
		t.Fatalf("re-apply Up(114) = %v, %v", applied, err)
	}
	if err := pool.QueryRow(ctx, `SELECT issue_counter FROM workspace_issue_counters WHERE workspace_id = $1`, wsID).Scan(&counter); err != nil {
		t.Fatalf("read re-applied counter: %v", err)
	}
	if counter != 57 {
		t.Fatalf("re-applied issue_counter = %d, want 57", counter)
	}
}
