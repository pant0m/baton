package migrations_test

import (
	"io/fs"
	"strconv"
	"testing"

	"baton/server/internal/migrations"
	"baton/server/internal/testutil"
	schema "baton/server/migrations"
)

func TestPluginPagesMigration(t *testing.T) {
	t.Parallel()
	files, err := fs.Glob(schema.FS, "???_plugin_pages.up.sql")
	if err != nil || len(files) != 1 {
		t.Fatalf("locate plugin pages migration: %v (%v)", files, err)
	}
	version, err := strconv.Atoi(files[0][:3])
	if err != nil {
		t.Fatal(err)
	}
	pool := testutil.NewEmptyDB(t)
	through := migrationsThrough(t, version)
	if _, err := migrations.Up(t.Context(), pool, through); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), "SELECT ui_json FROM plugins; SELECT project_id, value FROM plugin_data"); err != nil {
		t.Fatal(err)
	}
	if _, err := migrations.Down(t.Context(), pool, through, 1); err != nil {
		t.Fatal(err)
	}
	var dropped bool
	if err := pool.QueryRow(t.Context(), "SELECT to_regclass('plugin_data') IS NULL").Scan(&dropped); err != nil || !dropped {
		t.Fatalf("down: %t %v", dropped, err)
	}
}
