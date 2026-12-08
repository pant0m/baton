package migrations_test

import (
	"slices"
	"testing"

	"github.com/google/uuid"

	"baton/server/internal/migrations"
	"baton/server/internal/testutil"
)

func TestMigration048RoundTripsWithExistingIssues(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	pool := testutil.NewEmptyDB(t)
	if _, err := migrations.Up(ctx, pool, migrationsThrough(t, 47)); err != nil {
		t.Fatalf("migrate to 047: %v", err)
	}
	var id uuid.UUID
	if err := pool.QueryRow(ctx, `
		INSERT INTO issues (workspace_id, number, title, status_key, priority, creator_type, creator_id, position, created_at, updated_at)
		VALUES ($1, 1, 'Existing issue', 'todo', 'none', 'member', $2, 0, now(), now())
		RETURNING id`, uuid.New(), uuid.New()).Scan(&id); err != nil {
		t.Fatal(err)
	}
	schema := migrationsThrough(t, 48)
	want := []string{"048_v090_issue_types_summon_health"}
	for _, up := range []bool{true, false, true} {
		if up {
			applied, err := migrations.Up(ctx, pool, schema)
			if err != nil || !slices.Equal(applied, want) {
				t.Fatalf("up 048 = %v, %v", applied, err)
			}
			var key, fields string
			var owner *uuid.UUID
			err = pool.QueryRow(ctx, "SELECT issue_type_key, custom_fields::text, owner_id FROM issues WHERE id=$1", id).Scan(&key, &fields, &owner)
			if err != nil || key != "task" || fields != "{}" || owner != nil {
				t.Fatalf("existing issue defaults = %q %q %v, %v", key, fields, owner, err)
			}
			continue
		}
		reverted, err := migrations.Down(ctx, pool, schema, 1)
		if err != nil || !slices.Equal(reverted, want) {
			t.Fatalf("down 048 = %v, %v", reverted, err)
		}
		var title string
		var tablesGone bool
		err = pool.QueryRow(ctx, `
			SELECT title, to_regclass('issue_types') IS NULL AND to_regclass('issue_summons') IS NULL
			FROM issues WHERE id=$1`, id).Scan(&title, &tablesGone)
		if err != nil || title != "Existing issue" || !tablesGone {
			t.Fatalf("rollback issue = %q, tables gone = %t, %v", title, tablesGone, err)
		}
	}
}
