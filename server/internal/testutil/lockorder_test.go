package testutil

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestLockedTablesParsesLockingClauses(t *testing.T) {
	cases := []struct {
		name, sql string
		want      []string
	}{
		{"plain", "-- name: LockRun :one\nSELECT * FROM runs WHERE workspace_id = $1 AND id = $2 FOR UPDATE", []string{"runs"}},
		{"no lock", "SELECT * FROM runs WHERE id = $1", nil},
		{"share", "SELECT id FROM labels WHERE id = ANY($1) ORDER BY id FOR SHARE", []string{"labels"}},
		{"no key update", `SELECT key FROM issue_statuses WHERE workspace_id = $1 ORDER BY key COLLATE "C" FOR NO KEY UPDATE`, []string{"issue_statuses"}},
		{"key share skip locked", "SELECT * FROM runs WHERE id = $1 FOR KEY SHARE SKIP LOCKED", []string{"runs"}},
		{"of alias", "SELECT r.* FROM runs r JOIN chats c ON c.workspace_id = r.workspace_id AND c.id = r.chat_id WHERE r.id = $1 FOR UPDATE OF r", []string{"runs"}},
		{"join without of", "SELECT r.id FROM runs AS r JOIN chats c ON c.id = r.chat_id FOR SHARE", []string{"chats", "runs"}},
		{"cte", "WITH locked AS MATERIALIZED (\n SELECT i.id FROM run_inputs i JOIN runs r ON r.id = i.run_id\n ORDER BY i.id FOR UPDATE OF i\n) DELETE FROM run_inputs i WHERE i.id IN (SELECT id FROM locked)", []string{"run_inputs"}},
		{"exists subquery", "SELECT w.* FROM workflows w WHERE EXISTS (SELECT 1 FROM workflow_steps ws WHERE ws.workflow_id = w.id) ORDER BY w.id FOR UPDATE", []string{"workflows"}},
		{"string literal", "SELECT 'for update' FROM runs", nil},
		{"comment", "-- FOR UPDATE\nSELECT 1 FROM runs", nil},
		{"schema qualified", "SELECT id FROM public.workspaces WHERE id = $1 FOR UPDATE", []string{"workspaces"}},
	}
	for _, c := range cases {
		if got := LockedTables(c.sql); !slices.Equal(got, c.want) {
			t.Errorf("%s: LockedTables = %v, want %v", c.name, got, c.want)
		}
	}
}

// Every hand-written query with a locking clause must resolve to at least one
// table, or the tracer would silently skip it.
func TestLockedTablesCoversEveryLockingQuery(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("..", "..", "pkg", "db", "queries", "*.sql"))
	if err != nil || len(files) == 0 {
		t.Fatalf("glob queries = %v, %v", files, err)
	}
	locking := regexp.MustCompile(`(?i)\bfor\s+(no\s+key\s+update|update|key\s+share|share)\b`)
	split := regexp.MustCompile(`(?m)^-- name: `)
	checked := 0
	for _, file := range files {
		body, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, query := range split.Split(string(body), -1)[1:] {
			if !locking.MatchString(query) {
				continue
			}
			checked++
			if LockedTables("-- name: "+query) == nil {
				t.Errorf("%s: no locked table found in %q", filepath.Base(file), strings.Fields(query)[0])
			}
		}
	}
	if checked == 0 {
		t.Fatal("no locking queries found")
	}
}

func TestLockOrderTracerChecksEachTransactionSeparately(t *testing.T) {
	ctx := t.Context()
	cfg := NewDB(t).Config().Copy()
	tracer := newLockOrderTracer()
	cfg.ConnConfig.Tracer = tracer
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	query := func(t *testing.T, tx pgx.Tx, sql string) {
		t.Helper()
		rows, err := tx.Query(ctx, sql)
		if err != nil {
			t.Fatal(err)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	begin := func(t *testing.T) pgx.Tx {
		t.Helper()
		tx, err := pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = tx.Rollback(context.Background()) })
		return tx
	}
	commit := func(t *testing.T, tx pgx.Tx) {
		t.Helper()
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
	}
	runInTx := func(t *testing.T, statements ...string) {
		t.Helper()
		tx := begin(t)
		for _, sql := range statements {
			query(t, tx, sql)
		}
		commit(t, tx)
	}
	const (
		workspaces = "SELECT id FROM workspaces FOR UPDATE"
		issues     = "SELECT id FROM issues FOR UPDATE"
		runs       = "SELECT id FROM runs FOR UPDATE"
		members    = "SELECT user_id FROM members FOR UPDATE"
	)

	runInTx(t, workspaces, issues, issues, runs)
	// Re-locking a table the transaction already holds is not a new lock.
	runInTx(t, workspaces, runs, "SELECT id FROM run_inputs FOR UPDATE", runs, workspaces)
	runInTx(t, members, workspaces, runs)
	// A new transaction on a reused connection starts from no locks.
	runInTx(t, runs)
	runInTx(t, workspaces)
	if got := tracer.takeViolations(); len(got) != 0 {
		t.Fatalf("ordered transactions reported %v", got)
	}

	runInTx(t, runs, issues)
	runInTx(t, workspaces, members)
	got := tracer.takeViolations()
	want := []LockOrderViolation{
		{Held: "runs", HeldQuery: runs, Locked: "issues", LockedQuery: issues},
		{Held: "workspaces", HeldQuery: workspaces, Locked: "members", LockedQuery: members},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("violations = %v, want %v", got, want)
	}

	// Transactions open at the same time on different connections of one
	// pool never see each other's locks.
	high, low := begin(t), begin(t)
	query(t, high, runs)
	query(t, low, workspaces)
	query(t, high, runs)
	query(t, low, issues)
	commit(t, high)
	commit(t, low)
	// Statements outside a transaction each start from no locks.
	for _, sql := range []string{runs, workspaces, issues} {
		rows, err := pool.Query(ctx, sql)
		if err != nil {
			t.Fatal(err)
		}
		rows.Close()
	}
	if got := tracer.takeViolations(); len(got) != 0 {
		t.Fatalf("interleaved ordered transactions reported %v", got)
	}
}
