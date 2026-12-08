package migrations_test

import (
	"io/fs"
	"strconv"
	"testing"

	"baton/server/internal/migrations"
	"baton/server/internal/testutil"
	schema "baton/server/migrations"
)

func TestIssueCollabMigration(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	pool := testutil.NewEmptyDB(t)
	files, err := fs.Glob(schema.FS, "???_issue_collab.up.sql")
	if err != nil || len(files) != 1 {
		t.Fatalf("locate issue collab migration: %v (%v)", files, err)
	}
	version, err := strconv.Atoi(files[0][:3])
	if err != nil {
		t.Fatal(err)
	}
	through := migrationsThrough(t, version)
	if _, err := migrations.Up(ctx, pool, through); err != nil {
		t.Fatal(err)
	}
	var columns int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM information_schema.columns
		WHERE table_name = 'issues' AND column_name IN ('title_revision', 'description_revision') AND column_default = '1'`).Scan(&columns); err != nil || columns != 2 {
		t.Fatalf("revision columns = %d, err = %v", columns, err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO issue_collab_states (workspace_id, issue_id) VALUES (gen_random_uuid(), gen_random_uuid())`); err != nil {
		t.Fatalf("insert collab state: %v", err)
	}
	if _, err := migrations.Down(ctx, pool, through, 1); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM information_schema.columns
		WHERE table_name = 'issues' AND column_name IN ('title_revision', 'description_revision')`).Scan(&columns); err != nil || columns != 0 {
		t.Fatalf("revision columns after down = %d, err = %v", columns, err)
	}
}
