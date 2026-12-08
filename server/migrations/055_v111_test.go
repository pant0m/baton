package migrations_test

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"baton/server/internal/migrations"
	"baton/server/internal/testutil"
)

func TestPerHarnessSessionsMigration055RoundTrips(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	pool := testutil.NewEmptyDB(t)
	if _, err := migrations.Up(ctx, pool, migrationsThrough(t, 54)); err != nil {
		t.Fatal(err)
	}
	ws, agent, target := uuid.New(), uuid.New(), uuid.New()
	seed := func(runtime uuid.UUID, session string, at time.Time) {
		t.Helper()
		for _, query := range []string{
			`INSERT INTO agent_chat_sessions(workspace_id, agent_id, chat_id, owner_user_id, runtime_id, session_id, updated_at)
			 VALUES ($1, $2, $3, $2, $4, $5, $6)`,
			`INSERT INTO agent_issue_sessions(workspace_id, agent_id, issue_id, runtime_id, session_id, updated_at)
			 VALUES ($1, $2, $3, $4, $5, $6)`,
		} {
			if _, err := pool.Exec(ctx, query, ws, agent, target, runtime, session, at); err != nil {
				t.Fatal(err)
			}
		}
	}
	at := time.Now()
	first := uuid.New()
	seed(first, "first", at)
	schema := migrationsThrough(t, 55)
	if _, err := migrations.Up(ctx, pool, schema); err != nil {
		t.Fatal(err)
	}
	seed(uuid.New(), "second", at.Add(time.Minute))
	if _, err := migrations.Down(ctx, pool, schema, 1); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"agent_chat_sessions", "agent_issue_sessions"} {
		var count int
		var kept string
		if err := pool.QueryRow(ctx, "SELECT count(*), max(session_id) FROM "+table+" WHERE workspace_id=$1 AND agent_id=$2", ws, agent).Scan(&count, &kept); err != nil || count != 1 || kept != "second" {
			t.Fatalf("%s downgrade kept %d rows, session %q: %v", table, count, kept, err)
		}
	}
	if _, err := migrations.Up(ctx, pool, schema); err != nil {
		t.Fatal(err)
	}
	seed(first, "restored", at.Add(time.Hour))
}
