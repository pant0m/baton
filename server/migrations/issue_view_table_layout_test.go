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

func TestIssueViewTableLayoutMigration(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	pool := testutil.NewEmptyDB(t)
	files, err := fs.Glob(schema.FS, "???_issue_view_table_layout.up.sql")
	if err != nil || len(files) != 1 {
		t.Fatalf("locate issue view table layout migration: %v (%v)", files, err)
	}
	version, err := strconv.Atoi(files[0][:3])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := migrations.Up(ctx, pool, migrationsThrough(t, version-1)); err != nil {
		t.Fatal(err)
	}
	ws, owner, viewID := uuid.New(), uuid.New(), uuid.New()
	if _, err := pool.Exec(ctx, `INSERT INTO issue_views (id, workspace_id, owner_id, name, layout, filters, shared, created_at, updated_at)
		VALUES ($1, $2, $3, 'Existing', 'board', '{}'::jsonb, FALSE, now(), now())`, viewID, ws, owner); err != nil {
		t.Fatal(err)
	}
	through := migrationsThrough(t, version)
	if _, err := migrations.Up(ctx, pool, through); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE issue_views SET layout = 'table' WHERE id = $1`, viewID); err != nil {
		t.Fatalf("expected table layout to be accepted after migration: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE issue_views SET layout = 'calendar' WHERE id = $1`, viewID); err == nil {
		t.Fatal("expected unknown layout to be rejected by check constraint")
	}
	if _, err := migrations.Down(ctx, pool, through, 1); err != nil {
		t.Fatal(err)
	}
	var layout string
	if err := pool.QueryRow(ctx, `SELECT layout FROM issue_views WHERE id = $1`, viewID).Scan(&layout); err != nil || layout != "list" {
		t.Fatalf("layout after downgrade = %q, %v; want list", layout, err)
	}
}
