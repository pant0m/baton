package migrations_test

import (
	"slices"
	"testing"

	"github.com/google/uuid"

	"baton/server/internal/migrations"
	"baton/server/internal/testutil"
)

func TestV100Phase3Migration051RoundTrips(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	pool := testutil.NewEmptyDB(t)
	if _, err := migrations.Up(ctx, pool, migrationsThrough(t, 50)); err != nil {
		t.Fatalf("migrate to 050: %v", err)
	}

	wsID := uuid.New()
	userID := uuid.New()
	var issueID, viewID uuid.UUID
	if err := pool.QueryRow(ctx, `
		INSERT INTO issues (workspace_id, number, title, status_key, priority, creator_type, creator_id, position, created_at, updated_at)
		VALUES ($1, 1, 'Phase 3 issue', 'todo', 'none', 'member', $2, 0, now(), now())
		RETURNING id`, wsID, userID).Scan(&issueID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO issue_views (workspace_id, owner_id, name, layout, filters, created_at, updated_at)
		VALUES ($1, $2, 'Timeline', 'board', '{}'::jsonb, now(), now())
		RETURNING id`, wsID, userID).Scan(&viewID); err != nil {
		t.Fatal(err)
	}

	schema := migrationsThrough(t, 51)
	want := []string{"051_v100_phase3_triage_gantt_wakeups"}

	applied, err := migrations.Up(ctx, pool, schema)
	if err != nil || !slices.Equal(applied, want) {
		t.Fatalf("up 051 = %v, %v", applied, err)
	}
	if got := foreignKeys(t, pool); len(got) != 0 {
		t.Fatalf("foreign keys at 051 = %v, want none", got)
	}

	// Verify gantt layout and date check constraint.
	if _, err := pool.Exec(ctx, `UPDATE issue_views SET layout = 'gantt' WHERE id = $1`, viewID); err != nil {
		t.Fatalf("set layout = gantt: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE issues SET start_date = '2026-12-10', due_date = '2026-12-05' WHERE id = $1`, issueID); err == nil {
		t.Fatal("expected issues_dates_order_check to reject due_date < start_date")
	}

	// Revert 051 and verify gantt layout downgraded cleanly to board.
	reverted, err := migrations.Down(ctx, pool, schema, 1)
	if err != nil || !slices.Equal(reverted, want) {
		t.Fatalf("down 051 = %v, %v", reverted, err)
	}
	var layout string
	var tablesGone bool
	if err := pool.QueryRow(ctx, `
		SELECT layout,
		       to_regclass('comment_reactions') IS NULL
		       AND to_regclass('issue_subscribers') IS NULL
		       AND to_regclass('issue_reads') IS NULL
		       AND to_regclass('wakeups') IS NULL
		FROM issue_views WHERE id = $1`, viewID).Scan(&layout, &tablesGone); err != nil {
		t.Fatal(err)
	}
	if layout != "board" || !tablesGone {
		t.Fatalf("after down 051: layout = %q (want board), tablesGone = %t", layout, tablesGone)
	}

	// Re-apply 051 cleanly.
	reapplied, err := migrations.Up(ctx, pool, schema)
	if err != nil || !slices.Equal(reapplied, want) {
		t.Fatalf("re-apply 051 = %v, %v", reapplied, err)
	}
}
