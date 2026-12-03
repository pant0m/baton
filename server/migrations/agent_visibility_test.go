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

func TestAgentVisibilityMigration(t *testing.T) {
	ctx := t.Context()
	pool := testutil.NewEmptyDB(t)
	files, err := fs.Glob(schema.FS, "???_agent_visibility.up.sql")
	if err != nil || len(files) != 1 {
		t.Fatalf("locate agent visibility migration: %v (%v)", files, err)
	}
	version, err := strconv.Atoi(files[0][:3])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := migrations.Up(ctx, pool, migrationsThrough(t, version-1)); err != nil {
		t.Fatal(err)
	}
	ws, owner, ordinary, chief := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	if _, err := pool.Exec(ctx, `INSERT INTO agents (id, workspace_id, created_by, name, is_chief_of_staff, created_at, updated_at)
		VALUES ($1, $2, $3, 'Agent', FALSE, now(), now()), ($4, $2, $3, 'Chief', TRUE, now(), now())`, ordinary, ws, owner, chief); err != nil {
		t.Fatal(err)
	}
	through := migrationsThrough(t, version)
	if _, err := migrations.Up(ctx, pool, through); err != nil {
		t.Fatal(err)
	}
	for _, id := range []uuid.UUID{ordinary, chief} {
		var visibility string
		if err := pool.QueryRow(ctx, "SELECT visibility FROM agents WHERE workspace_id = $1 AND id = $2", ws, id).Scan(&visibility); err != nil || visibility != "workspace" {
			t.Fatalf("migrated visibility = %q: %v", visibility, err)
		}
	}
	if _, err := pool.Exec(ctx, "UPDATE agents SET visibility = 'private' WHERE workspace_id = $1 AND id = $2", ws, ordinary); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "UPDATE agents SET visibility = 'private' WHERE workspace_id = $1 AND id = $2", ws, chief); err == nil {
		t.Fatal("chief accepted private visibility")
	}
	if _, err := migrations.Down(ctx, pool, through, 1); err != nil {
		t.Fatal(err)
	}
	var name string
	if err := pool.QueryRow(ctx, "SELECT name FROM agents WHERE workspace_id = $1 AND id = $2", ws, ordinary).Scan(&name); err != nil || name != "Agent" {
		t.Fatalf("agent after downgrade = %q: %v", name, err)
	}
}
