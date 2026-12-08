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

func TestIssueReactionsMigrationRoundTrip(t *testing.T) {
	t.Parallel()
	files, err := fs.Glob(schema.FS, "*_issue_reactions.up.sql")
	if err != nil || len(files) != 1 {
		t.Fatalf("find issue reactions migration: %v, %v", files, err)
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
	through := migrationsThrough(t, version)
	if _, err := migrations.Up(ctx, pool, through); err != nil {
		t.Fatal(err)
	}

	ws, issue, member, agent := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	insert := `INSERT INTO issue_reactions (workspace_id, issue_id, actor_type, actor_id, emoji, created_at)
VALUES ($1, $2, $3, $4, $5, now())`
	if _, err := pool.Exec(ctx, insert, ws, issue, "member", member, "👍"); err != nil {
		t.Fatalf("insert member reaction: %v", err)
	}
	if _, err := pool.Exec(ctx, insert, ws, issue, "agent", agent, "👍"); err != nil {
		t.Fatalf("insert agent reaction: %v", err)
	}
	if _, err := pool.Exec(ctx, insert, ws, issue, "member", member, "👍"); err == nil {
		t.Error("migration accepted duplicate (workspace, issue, actor, emoji)")
	}
	if _, err := pool.Exec(ctx, insert, ws, issue, "squad", uuid.New(), "👍"); err == nil {
		t.Error("migration accepted unsupported actor_type")
	}

	if _, err := migrations.Down(ctx, pool, through, 1); err != nil {
		t.Fatal(err)
	}
	var leftover int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM information_schema.tables WHERE table_name = 'issue_reactions'`).Scan(&leftover); err != nil || leftover != 0 {
		t.Fatalf("issue_reactions after down = %d, err = %v", leftover, err)
	}
}
