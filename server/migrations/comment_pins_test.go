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

func TestCommentPinsMigrationRoundTrip(t *testing.T) {
	t.Parallel()
	files, err := fs.Glob(schema.FS, "*_comment_pins.up.sql")
	if err != nil || len(files) != 1 {
		t.Fatalf("find comment pins migration: %v, %v", files, err)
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
	ws, issue, id := uuid.New(), uuid.New(), uuid.New()
	if _, err := pool.Exec(ctx, `INSERT INTO comments (workspace_id, id, issue_id, author_type, author_id, body, created_at, updated_at)
VALUES ($1, $2, $3, 'member', $4, 'Existing comment', now(), now())`, ws, id, issue, uuid.New()); err != nil {
		t.Fatal(err)
	}
	through := migrationsThrough(t, version)
	if _, err := migrations.Up(ctx, pool, through); err != nil {
		t.Fatal(err)
	}
	var pinned bool
	if err := pool.QueryRow(ctx, "SELECT pinned_at IS NOT NULL FROM comments WHERE workspace_id=$1 AND id=$2", ws, id).Scan(&pinned); err != nil || pinned {
		t.Fatalf("existing comment pinned = %v, error = %v", pinned, err)
	}
	for name, query := range map[string]string{
		"time without pinner": "UPDATE comments SET pinned_at = now() WHERE id = $1",
		"unknown pinner type": "UPDATE comments SET pinned_at = now(), pinned_by_type = 'squad', pinned_by_id = gen_random_uuid() WHERE id = $1",
		"pinner without time": "UPDATE comments SET pinned_by_type = 'member', pinned_by_id = gen_random_uuid() WHERE id = $1",
	} {
		if _, err := pool.Exec(ctx, query, id); err == nil {
			t.Errorf("%s: migration accepted an incomplete pin", name)
		}
	}
	for _, pinnerType := range []string{"member", "agent"} {
		if _, err := pool.Exec(ctx, "UPDATE comments SET pinned_at = now(), pinned_by_type = $2, pinned_by_id = gen_random_uuid() WHERE id = $1", id, pinnerType); err != nil {
			t.Fatalf("pin by %s: %v", pinnerType, err)
		}
	}
	if _, err := migrations.Down(ctx, pool, through, 1); err != nil {
		t.Fatal(err)
	}
	var columns int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM information_schema.columns
WHERE table_name = 'comments' AND column_name LIKE 'pinned_%'`).Scan(&columns); err != nil || columns != 0 {
		t.Fatalf("pin columns after down = %d, error = %v", columns, err)
	}
}
