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
		{"update", "-- name: TouchIssue :exec\nUPDATE issues SET updated_at = $2 WHERE id = $1", []string{"issues"}},
		{"update only qualified", "UPDATE ONLY public.runs SET status = 'queued'", []string{"runs"}},
		{"delete", "DELETE FROM labels WHERE workspace_id = $1 AND id = $2", []string{"labels"}},
		{"update in cte", "WITH moved AS (UPDATE issues SET position = 1 WHERE id = $1 RETURNING id) SELECT id FROM moved", []string{"issues"}},
		{"delete and lock", "WITH gone AS (DELETE FROM run_inputs WHERE run_id = $1 RETURNING id) SELECT id FROM runs WHERE id = $1 FOR UPDATE", []string{"run_inputs", "runs"}},
		{"upsert", "INSERT INTO runtimes (id) VALUES ($1) ON CONFLICT (id) DO UPDATE SET updated_at = now()", nil},
		{"insert", "INSERT INTO issues (id) VALUES ($1)", nil},
		{"update column name", "SELECT updated_at, update_count FROM runs", nil},
		{"update in literal", "SELECT 'update issues set x = 1' FROM runs", nil},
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
	pool, tracer := tracedPool(t)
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

func TestParseStatementLocksSeparatesInserts(t *testing.T) {
	got := parseStatementLocks("WITH n AS (INSERT INTO issues (id) VALUES ($1) RETURNING id) UPDATE issues SET title = 'x' WHERE id IN (SELECT id FROM n)")
	if !slices.Equal(got.inserted, []string{"issues"}) || !slices.Equal(got.written, []string{"issues"}) || got.explicit != nil {
		t.Fatalf("parseStatementLocks = %+v", got)
	}
}

func TestLockOrderViolationNamesMutualExclusion(t *testing.T) {
	v := LockOrderViolation{Held: "issues", HeldQuery: "a", Locked: "chats", LockedQuery: "b"}
	if got := v.String(); !strings.Contains(got, "mutually exclusive") {
		t.Errorf("same-rank violation = %q", got)
	}
	v = LockOrderViolation{Held: "runs", HeldQuery: "a", Locked: "issues", LockedQuery: "b"}
	if got := v.String(); got != "locked issues (b) after runs (a)" {
		t.Errorf("rank violation = %q", got)
	}
}

// tracedPool returns a pool on a migrated database whose statements go
// through a fresh tracer the test inspects.
func tracedPool(t *testing.T) (*pgxpool.Pool, *lockOrderTracer) {
	t.Helper()
	cfg := NewDB(t).Config().Copy()
	tracer := newLockOrderTracer()
	cfg.ConnConfig.Tracer = tracer
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool, tracer
}

func TestLockOrderTracerChecksWritesAndMutualExclusion(t *testing.T) {
	ctx := t.Context()
	pool, tracer := tracedPool(t)
	runInTx := func(t *testing.T, statements ...string) {
		t.Helper()
		err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
			for _, sql := range statements {
				if _, err := tx.Exec(ctx, sql); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	const (
		workspaces   = "SELECT id FROM workspaces FOR UPDATE"
		issues       = "SELECT id FROM issues FOR UPDATE"
		chats        = "SELECT id FROM chats FOR UPDATE"
		skills       = "SELECT id FROM skills FOR UPDATE"
		mcpServers   = "SELECT id FROM mcp_servers FOR UPDATE"
		agents       = "SELECT id FROM agents FOR UPDATE"
		runs         = "SELECT id FROM runs FOR UPDATE"
		updateIssues = "UPDATE issues SET title = title WHERE false"
		deleteLabels = "DELETE FROM labels WHERE false"
		insertIssues = "INSERT INTO issues SELECT * FROM issues WHERE false"
	)

	runInTx(t, workspaces, updateIssues, deleteLabels, runs)
	runInTx(t, issues, agents, issues)
	runInTx(t, chats, chats, agents)
	// Creating a row and then updating it after later locks touches only rows
	// no other transaction can see.
	runInTx(t, workspaces, insertIssues, agents, updateIssues)
	if got := tracer.takeViolations(); len(got) != 0 {
		t.Fatalf("ordered transactions reported %v", got)
	}

	runInTx(t, runs, updateIssues)
	runInTx(t, agents, deleteLabels)
	runInTx(t, issues, chats)
	runInTx(t, chats, updateIssues)
	runInTx(t, skills, mcpServers)
	got := tracer.takeViolations()
	want := []LockOrderViolation{
		{Held: "runs", HeldQuery: runs, Locked: "issues", LockedQuery: updateIssues},
		{Held: "agents", HeldQuery: agents, Locked: "labels", LockedQuery: deleteLabels},
		{Held: "issues", HeldQuery: issues, Locked: "chats", LockedQuery: chats},
		{Held: "chats", HeldQuery: chats, Locked: "issues", LockedQuery: updateIssues},
		{Held: "skills", HeldQuery: skills, Locked: "mcp_servers", LockedQuery: mcpServers},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("violations = %v, want %v", got, want)
	}
}

func TestLockOrderTracerChecksBatches(t *testing.T) {
	ctx := t.Context()
	pool, tracer := tracedPool(t)
	send := func(t *testing.T, q interface {
		SendBatch(context.Context, *pgx.Batch) pgx.BatchResults
	}, statements ...string) {
		t.Helper()
		batch := &pgx.Batch{}
		for _, sql := range statements {
			batch.Queue(sql)
		}
		if err := q.SendBatch(ctx, batch).Close(); err != nil {
			t.Fatal(err)
		}
	}
	const (
		workspaces = "SELECT id FROM workspaces FOR UPDATE"
		runs       = "SELECT id FROM runs FOR UPDATE"
		issues     = "UPDATE issues SET title = title WHERE false"
	)

	// Outside a transaction a batch is one implicit transaction.
	send(t, pool, workspaces, runs)
	send(t, pool, runs, issues)
	// Inside a transaction a batch continues the transaction's locks.
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, runs); err != nil {
			return err
		}
		send(t, tx, workspaces)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	got := tracer.takeViolations()
	want := []LockOrderViolation{
		{Held: "runs", HeldQuery: runs, Locked: "issues", LockedQuery: issues},
		{Held: "runs", HeldQuery: runs, Locked: "workspaces", LockedQuery: workspaces},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("violations = %v, want %v", got, want)
	}
	// A new batch on the reused connection starts from no locks.
	send(t, pool, runs)
	send(t, pool, workspaces)
	if got := tracer.takeViolations(); len(got) != 0 {
		t.Fatalf("separate batches reported %v", got)
	}
}

// unrankedExplicitLockTables lists tables that appear in explicit FOR UPDATE /
// FOR SHARE clauses outside workspace_purge.sql and are intentionally excluded
// from lockRanks because they are either account-global (locked before members)
// or leaf/auxiliary tables documented in docs/architecture/lock-order.md.
// Adding a new explicitly locked table requires either ranking it in lockRanks
// (and updating docs/architecture/lock-order.md) or justifying its exclusion here.
var unrankedExplicitLockTables = map[string]string{
	"users":                 "account-global root locked before members (account deletion, departure)",
	"user_sessions":         "leaf session revocation table",
	"verification_codes":    "standalone auth code table",
	"workspace_invites":     "invite response after members -> workspaces",
	"inbox_items":           "leaf notification table updated after entity locks",
	"issue_types":           "leaf default-assignee table",
	"issue_views":           "leaf saved view table",
	"data_encryption_keys":  "workspace DEK rotation under workspaces lock",
	"agent_secrets":         "workspace DEK rotation under workspaces -> agents lock",
	"mcp_oauth_states":      "OAuth state leaf after mcp_servers",
	"issue_pull_requests":   "PR upsert leaf under workspaces (FOR SHARE)",
	"workflow_steps":        "child table locked exclusively under workflows lock",
	"issue_reviews":         "child table locked exclusively under issues lock",
	"squad_members":         "child table locked exclusively under squads lock",
}

// TestExplicitlyLockedTablesAreRanked prevents newly added FOR UPDATE / FOR SHARE
// queries from silently bypassing lockOrderTracer because their table is missing
// from lockRanks.
func TestExplicitlyLockedTablesAreRanked(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("..", "..", "pkg", "db", "queries", "*.sql"))
	if err != nil || len(files) == 0 {
		t.Fatalf("glob queries = %v, %v", files, err)
	}
	locking := regexp.MustCompile(`(?i)\bfor\s+(no\s+key\s+update|update|key\s+share|share)\b`)
	split := regexp.MustCompile(`(?m)^-- name: `)
	for _, file := range files {
		if filepath.Base(file) == "workspace_purge.sql" {
			continue
		}
		body, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, query := range split.Split(string(body), -1)[1:] {
			if !locking.MatchString(query) {
				continue
			}
			qName := strings.Fields(query)[0]
			for _, table := range LockedTables("-- name: " + query) {
				if table == membersTable {
					continue
				}
				if _, ok := lockRanks[table]; ok {
					continue
				}
				if _, ok := unrankedExplicitLockTables[table]; ok {
					continue
				}
				t.Errorf("%s (%s): explicitly locked table %q is not in lockRanks or unrankedExplicitLockTables", filepath.Base(file), qName, table)
			}
		}
	}
}
