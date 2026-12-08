package migrations_test

import (
	"io/fs"
	"strconv"
	"testing"
	"time"

	"baton/server/internal/migrations"
	"baton/server/internal/testutil"
	schema "baton/server/migrations"

	"github.com/google/uuid"
)

func TestMCPAppReconnectMigration(t *testing.T) {
	t.Parallel()
	files, err := fs.Glob(schema.FS, "???_mcp_app_reconnect.up.sql")
	if err != nil || len(files) != 1 {
		t.Fatalf("locate app reconnect migration: %v %v", files, err)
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
	ws, app, user := uuid.New(), uuid.New(), uuid.New()
	for _, scope := range []string{"team", "personal"} {
		if _, err = pool.Exec(ctx, `INSERT INTO mcp_oauth_states(state,workspace_id,mcp_server_id,user_id,code_verifier,expires_at,created_at,account_scope)
			VALUES($1,$2,$3,$4,'verifier',$5,$5,$1)`, scope, ws, app, user, time.Now().Add(time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = pool.Exec(ctx, `INSERT INTO mcp_personal_connections(workspace_id,mcp_server_id,user_id,access_token_enc,secret_key_version) VALUES($1,$2,$3,'sealed',1)`, ws, app, user); err != nil {
		t.Fatal(err)
	}
	through := migrationsThrough(t, version)
	if _, err = migrations.Up(ctx, pool, through); err != nil {
		t.Fatal(err)
	}
	for scope, want := range map[string]string{"team": "settings", "personal": "apps"} {
		var got string
		if err = pool.QueryRow(ctx, `SELECT return_to FROM mcp_oauth_states WHERE state=$1`, scope).Scan(&got); err != nil || got != want {
			t.Fatalf("%s flow returns to %q, want %q: %v", scope, got, want, err)
		}
	}
	var failed bool
	if err = pool.QueryRow(ctx, `SELECT refresh_failed FROM mcp_personal_connections WHERE workspace_id=$1 AND user_id=$2`, ws, user).Scan(&failed); err != nil || failed {
		t.Fatalf("existing connection marked as failed: %v", err)
	}
	if _, err = migrations.Down(ctx, pool, through, 1); err != nil {
		t.Fatal(err)
	}
	if _, err = migrations.Up(ctx, pool, through); err != nil {
		t.Fatal(err)
	}
}
