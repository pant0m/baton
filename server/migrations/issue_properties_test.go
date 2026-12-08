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

func TestIssuePropertiesMigrationRoundTrip(t *testing.T) {
	t.Parallel()
	files, err := fs.Glob(schema.FS, "*_issue_properties.up.sql")
	if err != nil || len(files) != 1 {
		t.Fatalf("find issue properties migration: %v, %v", files, err)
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
	ws, owner, issue := uuid.New(), uuid.New(), uuid.New()
	if _, err := pool.Exec(ctx, `INSERT INTO issues (workspace_id, creator_id, id, number, title, status_key, priority, creator_type, position, created_at, updated_at)
VALUES ($1, $2, $3, 1, 'Existing', 'todo', 'none', 'member', 0, now(), now())`, ws, owner, issue); err != nil {
		t.Fatalf("seed issue before migration: %v", err)
	}
	through := migrationsThrough(t, version)
	if _, err := migrations.Up(ctx, pool, through); err != nil {
		t.Fatal(err)
	}

	var values string
	if err := pool.QueryRow(ctx, `SELECT property_values::text FROM issues WHERE id = $1`, issue).Scan(&values); err != nil || values != "{}" {
		t.Fatalf("existing issue property_values = %q, %v; want {}", values, err)
	}
	if _, err := pool.Exec(ctx, `UPDATE issues SET property_values = '[]' WHERE id = $1`, issue); err == nil {
		t.Error("migration accepted property_values that is not a JSON object")
	}

	insert := `INSERT INTO issue_properties (workspace_id, name, kind, options, created_by) VALUES ($1, $2, $3, $4, $5)`
	if _, err := pool.Exec(ctx, insert, ws, "Severity", "select", `["Low","High"]`, owner); err != nil {
		t.Fatalf("insert property: %v", err)
	}
	if _, err := pool.Exec(ctx, insert, ws, "severity", "text", `[]`, owner); err == nil {
		t.Error("migration accepted two active properties whose names differ only in case")
	}
	if _, err := pool.Exec(ctx, `UPDATE issue_properties SET archived_at = now() WHERE workspace_id = $1`, ws); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, insert, ws, "severity", "text", `[]`, owner); err != nil {
		t.Errorf("archived property blocked its name: %v", err)
	}
	if _, err := pool.Exec(ctx, insert, uuid.New(), "Severity", "select", `["Low"]`, owner); err != nil {
		t.Errorf("another workspace could not reuse the name: %v", err)
	}
	for _, bad := range []struct {
		name, kind, options string
	}{
		{"", "text", `[]`},
		{"This property name is far longer than thirty two characters", "text", `[]`},
		{"Kind", "rating", `[]`},
		{"Options", "select", `{}`},
	} {
		if _, err := pool.Exec(ctx, insert, ws, bad.name, bad.kind, bad.options, owner); err == nil {
			t.Errorf("migration accepted property %+v", bad)
		}
	}

	if _, err := migrations.Down(ctx, pool, through, 1); err != nil {
		t.Fatal(err)
	}
	var tables, columns int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM information_schema.tables WHERE table_name = 'issue_properties'`).Scan(&tables); err != nil || tables != 0 {
		t.Fatalf("issue_properties after down = %d, err = %v", tables, err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM information_schema.columns WHERE table_name = 'issues' AND column_name = 'property_values'`).Scan(&columns); err != nil || columns != 0 {
		t.Fatalf("issues.property_values after down = %d, err = %v", columns, err)
	}
}
