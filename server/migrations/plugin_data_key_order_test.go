package migrations_test

import (
	"io/fs"
	"strconv"
	"testing"

	"baton/server/internal/migrations"
	"baton/server/internal/testutil"
	schema "baton/server/migrations"
)

func TestPluginDataKeyOrderMigration(t *testing.T) {
	t.Parallel()
	files, err := fs.Glob(schema.FS, "???_plugin_data_key_order.up.sql")
	if err != nil || len(files) != 1 {
		t.Fatalf("locate plugin data key order migration: %v (%v)", files, err)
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
	const insert = `INSERT INTO plugin_data (workspace_id, plugin_id, key, value, size_bytes)
		VALUES (gen_random_uuid(), gen_random_uuid(), $1, $2, 1)`
	if _, err := pool.Exec(t.Context(), insert, "rows", `[{"zeta":1,"alpha":2}]`); err != nil {
		t.Fatal(err)
	}
	var stored string
	if err := pool.QueryRow(t.Context(), "SELECT value::text FROM plugin_data WHERE key = 'rows'").Scan(&stored); err != nil || stored != `[{"zeta":1,"alpha":2}]` {
		t.Fatalf("stored value %q: %v", stored, err)
	}
	if _, err := pool.Exec(t.Context(), insert, "scalar", `7`); err == nil {
		t.Fatal("scalar value accepted")
	}
	if _, err := migrations.Down(t.Context(), pool, through, 1); err != nil {
		t.Fatal(err)
	}
	var kind string
	if err := pool.QueryRow(t.Context(), "SELECT data_type FROM information_schema.columns WHERE table_name = 'plugin_data' AND column_name = 'value'").Scan(&kind); err != nil || kind != "jsonb" {
		t.Fatalf("down: %s %v", kind, err)
	}
}
