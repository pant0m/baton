package migrations_test

import (
	"io/fs"
	"strconv"
	"testing"

	"baton/server/internal/migrations"
	"baton/server/internal/testutil"
	schema "baton/server/migrations"
)

func TestPendingIssueCompletionMigration(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	pool := testutil.NewEmptyDB(t)
	files, err := fs.Glob(schema.FS, "???_pending_issue_completion.up.sql")
	if err != nil || len(files) != 1 {
		t.Fatalf("locate pending_issue_completion migration: %v (%v)", files, err)
	}
	version, err := strconv.Atoi(files[0][:3])
	if err != nil {
		t.Fatal(err)
	}
	through := migrationsThrough(t, version)
	if _, err := migrations.Up(ctx, pool, through); err != nil {
		t.Fatal(err)
	}

	var wsID, issueID string
	if err := pool.QueryRow(ctx, `INSERT INTO workspaces (name, slug, issue_prefix) VALUES ('Acme', 'acme', 'ACM') RETURNING id`).Scan(&wsID); err != nil {
		t.Fatalf("insert workspace: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO issues (workspace_id, number, title, status_key, priority, creator_type, creator_id, position, created_at, updated_at)
		VALUES ($1, 1, 'Task', 'in_progress', 'medium', 'agent', gen_random_uuid(), 0, now(), now()) RETURNING id`, wsID).Scan(&issueID); err != nil {
		t.Fatalf("insert issue: %v", err)
	}

	var runID, pendingKey string
	if err := pool.QueryRow(ctx, `INSERT INTO runs (workspace_id, issue_id, agent_id, trigger_kind, triggered_by_type, triggered_by_id, status, created_at, updated_at)
		VALUES ($1, $2, gen_random_uuid(), 'assign', 'member', gen_random_uuid(), 'running', now(), now())
		RETURNING id, pending_completion_status_key`, wsID, issueID).Scan(&runID, &pendingKey); err != nil {
		t.Fatalf("insert run: %v", err)
	}
	if pendingKey != "" {
		t.Fatalf("default pending_completion_status_key = %q, want empty", pendingKey)
	}

	if _, err := pool.Exec(ctx, `UPDATE runs SET pending_completion_status_key = 'done', status = 'completed' WHERE workspace_id = $1 AND id = $2`, wsID, runID); err != nil {
		t.Fatalf("update pending_completion_status_key: %v", err)
	}
	var matchedID string
	if err := pool.QueryRow(ctx, `SELECT id FROM runs WHERE workspace_id = $1 AND status = 'completed' AND pending_completion_status_key <> ''`, wsID).Scan(&matchedID); err != nil || matchedID != runID {
		t.Fatalf("select pending completion run = %q (%v), want %q", matchedID, err, runID)
	}

	if _, err := migrations.Down(ctx, pool, through, 1); err != nil {
		t.Fatalf("migrate down: %v", err)
	}
	if _, err := migrations.Up(ctx, pool, through); err != nil {
		t.Fatalf("re-apply migration: %v", err)
	}
}
