package migrations_test

import (
	"io/fs"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"

	"baton/server/internal/migrations"
	"baton/server/internal/testutil"
	schema "baton/server/migrations"
)

func TestWakeupRulesMigrationRoundTrip(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	pool := testutil.NewEmptyDB(t)
	files, err := fs.Glob(schema.FS, "???_wakeup_rules.up.sql")
	if err != nil || len(files) != 1 {
		t.Fatalf("locate wakeup rules migration: %v (%v)", files, err)
	}
	version, err := strconv.Atoi(files[0][:3])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := migrations.Up(ctx, pool, migrationsThrough(t, version-1)); err != nil {
		t.Fatal(err)
	}
	ws, issue, agent, actor := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	var wakeup, run uuid.UUID
	err = pool.QueryRow(ctx, `INSERT INTO runs (workspace_id, issue_id, agent_id, trigger_kind, triggered_by_type, triggered_by_id, status, created_at, updated_at)
		VALUES ($1,$2,$3,'wakeup','member',$4,'queued',now(),now()) RETURNING id`, ws, issue, agent, actor).Scan(&run)
	if err != nil {
		t.Fatal(err)
	}
	err = pool.QueryRow(ctx, `INSERT INTO wakeups (workspace_id, issue_id, agent_id, created_by_type, created_by_id, prompt, fire_at, status, fired_run_id, created_at, updated_at)
		VALUES ($1,$2,$3,'member',$4,'Existing instruction',now(),'fired',$5,now(),now()) RETURNING id`, ws, issue, agent, actor, run).Scan(&wakeup)
	if err != nil {
		t.Fatal(err)
	}
	through := migrationsThrough(t, version)
	for range 2 {
		if _, err := migrations.Up(ctx, pool, through); err != nil {
			t.Fatal(err)
		}
		var mode, deadline string
		var cap, count int
		var origin uuid.UUID
		err := pool.QueryRow(ctx, `SELECT w.mode, w.deadline_action, w.max_fires, w.fire_count, r.wakeup_id
			FROM wakeups w JOIN runs r ON r.workspace_id=w.workspace_id AND r.id=w.fired_run_id
			WHERE w.workspace_id=$1 AND w.id=$2`, ws, wakeup).Scan(&mode, &deadline, &cap, &count, &origin)
		if err != nil || mode != "once" || deadline != "wake" || cap != 1 || count != 1 || origin != wakeup {
			t.Fatalf("legacy rule mode=%s deadline=%s cap=%d count=%d origin=%s err=%v", mode, deadline, cap, count, origin, err)
		}
		if _, err := migrations.Down(ctx, pool, through, 1); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := migrations.Up(ctx, pool, through); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "UPDATE wakeups SET mode='repeat', max_fires=20 WHERE workspace_id=$1 AND id=$2", ws, wakeup); err != nil {
		t.Fatal(err)
	}
	if reverted, err := migrations.Down(ctx, pool, through, 1); len(reverted) != 0 || err == nil || !strings.Contains(err.Error(), "while new rule data exists") {
		t.Fatalf("downgrade with incompatible data = %v, %v", reverted, err)
	}
}
