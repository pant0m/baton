package migrations_test

import (
	"io/fs"
	"strconv"
	"testing"

	"baton/server/internal/migrations"
	"baton/server/internal/testutil"
	schema "baton/server/migrations"
)

func TestCommentSteeringIndexUpgradeAndDowngrade(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	pool := testutil.NewEmptyDB(t)
	files, err := fs.Glob(schema.FS, "???_comment_steering.up.sql")
	if err != nil || len(files) != 1 {
		t.Fatalf("locate comment steering migration: %v (%v)", files, err)
	}
	version, err := strconv.Atoi(files[0][:3])
	if err != nil {
		t.Fatal(err)
	}
	through := migrationsThrough(t, version)
	if _, err := migrations.Up(ctx, pool, through); err != nil {
		t.Fatal(err)
	}
	checkIndex := func(want bool) {
		t.Helper()
		var found bool
		err := pool.QueryRow(ctx, `SELECT to_regclass('run_inputs_comment_steering_idx') IS NOT NULL`).Scan(&found)
		if err != nil || found != want {
			t.Fatalf("index exists = %t, want %t: %v", found, want, err)
		}
	}
	checkIndex(true)
	if _, err := migrations.Down(ctx, pool, through, 1); err != nil {
		t.Fatal(err)
	}
	checkIndex(false)
}
