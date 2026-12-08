package migrations_test

import (
	"io/fs"
	"strconv"
	"testing"

	"github.com/google/uuid"

	"baton/server/internal/migrations"
	"baton/server/internal/testutil"
	schema "baton/server/migrations"
)

func TestChatFollowupWakeupsMigrationKeepsNewestCondition(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	pool := testutil.NewEmptyDB(t)
	files, err := fs.Glob(schema.FS, "???_chat_followup_wakeups.up.sql")
	if err != nil || len(files) != 1 {
		t.Fatalf("locate chat follow-up wakeups migration: %v (%v)", files, err)
	}
	version, err := strconv.Atoi(files[0][:3])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := migrations.Up(ctx, pool, migrationsThrough(t, version-1)); err != nil {
		t.Fatal(err)
	}
	ws, chat, issue, agent, creator := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	insert := func(statuses []string, age int) uuid.UUID {
		t.Helper()
		var id uuid.UUID
		err := pool.QueryRow(ctx, `INSERT INTO wakeups (workspace_id, chat_id, agent_id, created_by_type, created_by_id,
			prompt, fire_at, status, created_at, updated_at, kind, condition_type, watched_issue_id, watched_statuses)
			VALUES ($1,$2,$3,'agent',$4,'Report',now(),'pending',now(),now() - make_interval(secs => $5),
				'condition','issue_status',$6,$7) RETURNING id`, ws, chat, agent, creator, age, issue, statuses).Scan(&id)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	older := insert([]string{"done", "in_review"}, 1)
	newer := insert([]string{"in_review", "done", "done"}, 0)
	distinct := insert([]string{"cancelled"}, 0)
	through := migrationsThrough(t, version)
	if _, err := migrations.Up(ctx, pool, through); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[uuid.UUID]string{older: "cancelled", newer: "pending", distinct: "pending"} {
		var status, summary string
		err := pool.QueryRow(ctx, "SELECT status, summary FROM wakeups WHERE workspace_id=$1 AND id=$2", ws, id).Scan(&status, &summary)
		if err != nil || status != want || summary != "" {
			t.Fatalf("legacy wakeup %s, status=%q summary=%q err=%v, want status=%q", id, status, summary, err, want)
		}
	}
	if _, err := migrations.Down(ctx, pool, through, 1); err != nil {
		t.Fatal(err)
	}
}
