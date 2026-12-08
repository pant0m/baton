package migrations_test

import (
	"io/fs"
	"strconv"
	"testing"

	"baton/server/internal/migrations"
	"baton/server/internal/testutil"
	schema "baton/server/migrations"

	"github.com/google/uuid"
)

func TestMCPAppGrantsMigration(t *testing.T) {
	t.Parallel()
	files, err := fs.Glob(schema.FS, "???_mcp_apps.up.sql")
	if err != nil || len(files) != 1 {
		t.Fatalf("locate apps migration: %v %v", files, err)
	}
	version, err := strconv.Atoi(files[0][:3])
	if err != nil {
		t.Fatal(err)
	}
	pool := testutil.NewEmptyDB(t)
	ctx := t.Context()
	if _, err = migrations.Up(ctx, pool, migrationsThrough(t, version-1)); err != nil {
		t.Fatal(err)
	}
	ws, agent, app := uuid.New(), uuid.New(), uuid.New()
	if _, err = pool.Exec(ctx, `INSERT INTO agent_mcp_servers(workspace_id,agent_id,mcp_server_id,created_at,updated_at) VALUES($1,$2,$3,now(),now())`, ws, agent, app); err != nil {
		t.Fatal(err)
	}
	through := migrationsThrough(t, version)
	if _, err = migrations.Up(ctx, pool, through); err != nil {
		t.Fatal(err)
	}
	var scope string
	if err = pool.QueryRow(ctx, `SELECT account_scope FROM agent_mcp_servers WHERE workspace_id=$1 AND mcp_server_id=$2`, ws, app).Scan(&scope); err != nil || scope != "team" {
		t.Fatalf("old grant: %s %v", scope, err)
	}
	if _, err = pool.Exec(ctx, `UPDATE agent_mcp_servers SET account_scope='personal' WHERE workspace_id=$1 AND mcp_server_id=$2`, ws, app); err != nil {
		t.Fatal(err)
	}
	if _, err = migrations.Down(ctx, pool, through, 1); err != nil {
		t.Fatal(err)
	}
	var exists bool
	if err = pool.QueryRow(ctx, `SELECT EXISTS(SELECT FROM agent_mcp_servers WHERE workspace_id=$1 AND mcp_server_id=$2)`, ws, app).Scan(&exists); err != nil || exists {
		t.Fatal("downgrade promoted a personal grant to team")
	}
}
