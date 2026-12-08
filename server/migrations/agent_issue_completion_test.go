package migrations_test

import (
	"io/fs"
	"strconv"
	"testing"

	"baton/server/internal/migrations"
	"baton/server/internal/testutil"
	schema "baton/server/migrations"
)

func TestAgentIssueCompletionMigration(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	pool := testutil.NewEmptyDB(t)
	files, err := fs.Glob(schema.FS, "???_agent_issue_completion.up.sql")
	if err != nil || len(files) != 1 {
		t.Fatalf("locate agent_issue_completion migration: %v (%v)", files, err)
	}
	version, err := strconv.Atoi(files[0][:3])
	if err != nil {
		t.Fatal(err)
	}
	through := migrationsThrough(t, version)
	if _, err := migrations.Up(ctx, pool, through); err != nil {
		t.Fatal(err)
	}

	var wsID, defaultLevel string
	if err := pool.QueryRow(ctx, `INSERT INTO workspaces (name, slug, issue_prefix) VALUES ('Acme', 'acme', 'ACM') RETURNING id, agent_issue_completion`).Scan(&wsID, &defaultLevel); err != nil {
		t.Fatalf("insert workspace: %v", err)
	}
	if defaultLevel != "allowed" {
		t.Fatalf("default agent_issue_completion = %q, want allowed", defaultLevel)
	}
	for _, level := range []string{"checked", "reviewed", "allowed"} {
		if _, err := pool.Exec(ctx, `UPDATE workspaces SET agent_issue_completion = $1 WHERE id = $2`, level, wsID); err != nil {
			t.Fatalf("set agent_issue_completion=%q: %v", level, err)
		}
	}
	if _, err := pool.Exec(ctx, `UPDATE workspaces SET agent_issue_completion = 'strict' WHERE id = $1`, wsID); err == nil {
		t.Fatal("workspaces accepted an unknown agent_issue_completion level")
	}

	var issueID string
	var selfCompleted bool
	if err := pool.QueryRow(ctx, `INSERT INTO issues (workspace_id, number, title, status_key, priority, creator_type, creator_id, position, created_at, updated_at)
		VALUES ($1, 1, 'Task', 'todo', 'medium', 'member', gen_random_uuid(), 0, now(), now()) RETURNING id, self_completed`, wsID).Scan(&issueID, &selfCompleted); err != nil {
		t.Fatalf("insert issue: %v", err)
	}
	if selfCompleted {
		t.Fatal("default self_completed = true, want false")
	}
	if _, err := pool.Exec(ctx, `UPDATE issues SET self_completed = true WHERE id = $1`, issueID); err != nil {
		t.Fatalf("set self_completed=true: %v", err)
	}

	var parentRunID string
	if err := pool.QueryRow(ctx, `SELECT gen_random_uuid()`).Scan(&parentRunID); err != nil {
		t.Fatal(err)
	}
	var gotParent string
	if err := pool.QueryRow(ctx, `INSERT INTO runs (workspace_id, issue_id, agent_id, trigger_kind, triggered_by_type, triggered_by_id, status, parent_run_id, created_at, updated_at)
		VALUES ($1, $2, gen_random_uuid(), 'assign', 'agent', gen_random_uuid(), 'queued', $3, now(), now()) RETURNING parent_run_id`, wsID, issueID, parentRunID).Scan(&gotParent); err != nil {
		t.Fatalf("insert run with parent_run_id: %v", err)
	}
	if gotParent != parentRunID {
		t.Fatalf("parent_run_id = %q, want %q", gotParent, parentRunID)
	}

	if _, err := migrations.Down(ctx, pool, through, 1); err != nil {
		t.Fatalf("migrate down: %v", err)
	}
	if _, err := migrations.Up(ctx, pool, through); err != nil {
		t.Fatalf("re-apply migration: %v", err)
	}
}
