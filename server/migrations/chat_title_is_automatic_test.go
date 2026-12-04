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

func TestChatTitleIsAutomaticMigrationRoundTrip(t *testing.T) {
	files, err := fs.Glob(schema.FS, "*_chat_title_is_automatic.up.sql")
	if err != nil || len(files) != 1 {
		t.Fatalf("find chat title migration: %v, %v", files, err)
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
	ws, id := uuid.New(), uuid.New()
	const title = "Keep this title"
	if _, err := pool.Exec(ctx, `INSERT INTO chats (workspace_id, id, owner_user_id, agent_id, title, created_at, updated_at)
VALUES ($1, $2, $3, $4, $5, now(), now())`, ws, id, uuid.New(), uuid.New(), title); err != nil {
		t.Fatal(err)
	}
	through := migrationsThrough(t, version)
	if _, err := migrations.Up(ctx, pool, through); err != nil {
		t.Fatal(err)
	}
	var stored string
	var automatic bool
	if err := pool.QueryRow(ctx, "SELECT title, title_is_automatic FROM chats WHERE workspace_id=$1 AND id=$2", ws, id).Scan(&stored, &automatic); err != nil || stored != title || automatic {
		t.Fatalf("migrated title = %q, automatic = %v, error = %v", stored, automatic, err)
	}
	if _, err := migrations.Down(ctx, pool, through, 1); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, "SELECT title FROM chats WHERE workspace_id=$1 AND id=$2", ws, id).Scan(&stored); err != nil || stored != title {
		t.Fatalf("reverted title = %q, error = %v", stored, err)
	}
}
