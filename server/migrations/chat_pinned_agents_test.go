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

func TestChatPinnedAgentsMigrationRoundTrip(t *testing.T) {
	t.Parallel()
	files, err := fs.Glob(schema.FS, "*_chat_pinned_agents.up.sql")
	if err != nil || len(files) != 1 {
		t.Fatalf("locate chat pinned agents migration: %v (%v)", files, err)
	}
	version, err := strconv.Atoi(migrationName.FindStringSubmatch(files[0])[1])
	if err != nil {
		t.Fatal(err)
	}

	ctx := t.Context()
	pool := testutil.NewEmptyDB(t)
	if _, err := migrations.Up(ctx, pool, migrationsThrough(t, version-1)); err != nil {
		t.Fatal(err)
	}

	ws, user, agent := uuid.New(), uuid.New(), uuid.New()
	if _, err := pool.Exec(ctx, `INSERT INTO agents (id, workspace_id, name, created_by, created_at, updated_at)
VALUES ($1, $2, 'Existing Agent', $3, now(), now())`, agent, ws, user); err != nil {
		t.Fatal(err)
	}

	through := migrationsThrough(t, version)
	if _, err := migrations.Up(ctx, pool, through); err != nil {
		t.Fatal(err)
	}

	insert := `INSERT INTO chat_pinned_agents (workspace_id, user_id, agent_id, position, created_at) VALUES ($1, $2, $3, $4, now())`
	if _, err := pool.Exec(ctx, insert, ws, user, agent, 0); err != nil {
		t.Fatalf("insert chat pinned agent: %v", err)
	}
	if _, err := pool.Exec(ctx, insert, ws, user, agent, 1); err == nil {
		t.Error("migration accepted a duplicate (workspace_id, user_id, agent_id) pin")
	}
	if _, err := pool.Exec(ctx, insert, ws, user, uuid.New(), -1); err == nil {
		t.Error("migration accepted a negative position")
	}

	if _, err := migrations.Down(ctx, pool, through, 1); err != nil {
		t.Fatal(err)
	}
	var agentExists, tableExists bool
	if err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM agents WHERE workspace_id = $1 AND id = $2),
		to_regclass('chat_pinned_agents') IS NOT NULL`, ws, agent).Scan(&agentExists, &tableExists); err != nil || !agentExists || tableExists {
		t.Fatalf("downgrade left agent=%t, table=%t: %v", agentExists, tableExists, err)
	}
}
