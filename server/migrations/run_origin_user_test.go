package migrations_test

import (
	"io/fs"
	"strconv"
	"testing"

	"baton/server/internal/migrations"
	"baton/server/internal/testutil"
	schema "baton/server/migrations"
)

func TestRunOriginUserMigration(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	pool := testutil.NewEmptyDB(t)
	files, err := fs.Glob(schema.FS, "???_run_origin_user.up.sql")
	if err != nil || len(files) != 1 {
		t.Fatalf("locate run_origin_user migration: %v (%v)", files, err)
	}
	version, err := strconv.Atoi(files[0][:3])
	if err != nil {
		t.Fatal(err)
	}
	before := migrationsThrough(t, version-1)
	if _, err := migrations.Up(ctx, pool, before); err != nil {
		t.Fatalf("migrate before %d: %v", version, err)
	}

	var wsID, issueID, aliceID string
	if err := pool.QueryRow(ctx, `INSERT INTO workspaces (name, slug, issue_prefix) VALUES ('Acme', 'acme', 'ACM') RETURNING id`).Scan(&wsID); err != nil {
		t.Fatalf("insert workspace: %v", err)
	}
	if err := pool.QueryRow(ctx, `SELECT gen_random_uuid()::text`).Scan(&aliceID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO issues (workspace_id, number, title, status_key, priority, creator_type, creator_id, position, created_at, updated_at)
		VALUES ($1, 1, 'Task', 'in_progress', 'medium', 'member', $2, 0, now(), now()) RETURNING id`, wsID, aliceID).Scan(&issueID); err != nil {
		t.Fatalf("insert issue: %v", err)
	}

	var memberRun, hop1Parent, hop2Retry, hop3Failover, systemRun, orphanHead, orphanChild string
	if err := pool.QueryRow(ctx, `INSERT INTO runs (workspace_id, issue_id, agent_id, trigger_kind, triggered_by_type, triggered_by_id, status, created_at, updated_at)
		VALUES ($1, $2, gen_random_uuid(), 'assign', 'member', $3, 'completed', now(), now()) RETURNING id`, wsID, issueID, aliceID).Scan(&memberRun); err != nil {
		t.Fatalf("insert member run: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO runs (workspace_id, issue_id, agent_id, trigger_kind, triggered_by_type, triggered_by_id, parent_run_id, status, created_at, updated_at)
		VALUES ($1, $2, gen_random_uuid(), 'mention', 'agent', gen_random_uuid(), $3, 'completed', now(), now()) RETURNING id`, wsID, issueID, memberRun).Scan(&hop1Parent); err != nil {
		t.Fatalf("insert 1-hop run: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO runs (workspace_id, issue_id, agent_id, trigger_kind, triggered_by_type, triggered_by_id, retry_of_run_id, status, created_at, updated_at)
		VALUES ($1, $2, gen_random_uuid(), 'retry', 'agent', gen_random_uuid(), $3, 'failed', now(), now()) RETURNING id`, wsID, issueID, hop1Parent).Scan(&hop2Retry); err != nil {
		t.Fatalf("insert 2-hop retry run: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO runs (workspace_id, issue_id, agent_id, trigger_kind, triggered_by_type, triggered_by_id, routed_from_run_id, route_index, status, created_at, updated_at)
		VALUES ($1, $2, gen_random_uuid(), 'failover', 'agent', gen_random_uuid(), $3, 1, 'running', now(), now()) RETURNING id`, wsID, issueID, hop2Retry).Scan(&hop3Failover); err != nil {
		t.Fatalf("insert 3-hop failover run: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO runs (workspace_id, issue_id, agent_id, trigger_kind, triggered_by_type, triggered_by_id, status, created_at, updated_at)
		VALUES ($1, $2, gen_random_uuid(), 'assign', 'system', gen_random_uuid(), 'completed', now(), now()) RETURNING id`, wsID, issueID).Scan(&systemRun); err != nil {
		t.Fatalf("insert system run: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO runs (workspace_id, issue_id, agent_id, trigger_kind, triggered_by_type, triggered_by_id, status, created_at, updated_at)
		VALUES ($1, $2, gen_random_uuid(), 'workflow', 'agent', gen_random_uuid(), 'completed', now(), now()) RETURNING id`, wsID, issueID).Scan(&orphanHead); err != nil {
		t.Fatalf("insert orphan head run: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO runs (workspace_id, issue_id, agent_id, trigger_kind, triggered_by_type, triggered_by_id, parent_run_id, status, created_at, updated_at)
		VALUES ($1, $2, gen_random_uuid(), 'mention', 'agent', gen_random_uuid(), $3, 'running', now(), now()) RETURNING id`, wsID, issueID, orphanHead).Scan(&orphanChild); err != nil {
		t.Fatalf("insert orphan child run: %v", err)
	}

	through := migrationsThrough(t, version)
	if _, err := migrations.Up(ctx, pool, through); err != nil {
		t.Fatalf("apply run_origin_user migration: %v", err)
	}

	assertOrigin := func(label, runID string, want *string) {
		t.Helper()
		var got *string
		if err := pool.QueryRow(ctx, `SELECT origin_user_id::text FROM runs WHERE workspace_id = $1 AND id = $2`, wsID, runID).Scan(&got); err != nil {
			t.Fatalf("%s scan origin_user_id: %v", label, err)
		}
		switch {
		case want == nil && got != nil:
			t.Fatalf("%s origin_user_id = %q, want NULL", label, *got)
		case want != nil && (got == nil || *got != *want):
			t.Fatalf("%s origin_user_id = %v, want %q", label, got, *want)
		}
	}

	assertOrigin("member run", memberRun, &aliceID)
	assertOrigin("1-hop parent run", hop1Parent, &aliceID)
	assertOrigin("2-hop retry run", hop2Retry, &aliceID)
	assertOrigin("3-hop failover run", hop3Failover, &aliceID)
	assertOrigin("system run", systemRun, nil)
	assertOrigin("orphan head run", orphanHead, nil)
	assertOrigin("orphan child run", orphanChild, nil)

	if _, err := migrations.Down(ctx, pool, through, 1); err != nil {
		t.Fatalf("migrate down: %v", err)
	}
	if _, err := migrations.Up(ctx, pool, through); err != nil {
		t.Fatalf("re-apply migration: %v", err)
	}
	assertOrigin("3-hop failover run after re-apply", hop3Failover, &aliceID)
	assertOrigin("orphan child run after re-apply", orphanChild, nil)
}
