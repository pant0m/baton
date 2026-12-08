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

func TestRuntimeSharingMigrationRoundTrip(t *testing.T) {
	t.Parallel()
	files, err := fs.Glob(schema.FS, "*_runtime_sharing.up.sql")
	if err != nil || len(files) != 1 {
		t.Fatalf("find runtime sharing migration: %v, %v", files, err)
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
	ws, owner, existing := uuid.New(), uuid.New(), uuid.New()
	insertRuntime := `INSERT INTO runtimes (id, workspace_id, owner_user_id, machine_id, machine_name, cli_kind, daemon_secret_hash,
	boot_id, last_heartbeat_at, created_at, updated_at) VALUES ($1, $2, $3, 'machine-1', 'Laptop', $4, 'hash', $5, now(), now(), now())`
	if _, err := pool.Exec(ctx, insertRuntime, existing, ws, owner, "claude", uuid.New()); err != nil {
		t.Fatalf("seed runtime before migration: %v", err)
	}
	through := migrationsThrough(t, version)
	if _, err := migrations.Up(ctx, pool, through); err != nil {
		t.Fatal(err)
	}

	var mode, customName string
	if err := pool.QueryRow(ctx, `SELECT sharing_mode, custom_machine_name FROM runtimes WHERE id = $1`, existing).Scan(&mode, &customName); err != nil ||
		mode != "workspace" || customName != "" {
		t.Fatalf("existing runtime = %q, %q, %v; want workspace sharing and no custom name", mode, customName, err)
	}
	if _, err := pool.Exec(ctx, `UPDATE runtimes SET sharing_mode = 'team' WHERE id = $1`, existing); err == nil {
		t.Error("migration accepted an unknown sharing mode")
	}
	share := `INSERT INTO runtime_shared_members (workspace_id, runtime_id, user_id) VALUES ($1, $2, $3)`
	member := uuid.New()
	if _, err := pool.Exec(ctx, share, ws, existing, member); err != nil {
		t.Fatalf("share runtime: %v", err)
	}
	if _, err := pool.Exec(ctx, share, ws, existing, member); err == nil {
		t.Error("migration accepted the same member twice for one runtime")
	}

	if _, err := migrations.Down(ctx, pool, through, 1); err != nil {
		t.Fatal(err)
	}
	var tables, columns int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM information_schema.tables WHERE table_name = 'runtime_shared_members'`).Scan(&tables); err != nil || tables != 0 {
		t.Fatalf("runtime_shared_members after down = %d, err = %v", tables, err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM information_schema.columns WHERE table_name = 'runtimes'
		AND column_name IN ('sharing_mode', 'custom_machine_name')`).Scan(&columns); err != nil || columns != 0 {
		t.Fatalf("runtimes sharing columns after down = %d, err = %v", columns, err)
	}
}
