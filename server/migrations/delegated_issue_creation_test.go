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

func TestDelegatedIssueCreationMigration(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	pool := testutil.NewEmptyDB(t)
	files, err := fs.Glob(schema.FS, "???_delegated_issue_creation.up.sql")
	if err != nil || len(files) != 1 {
		t.Fatalf("locate delegated issue migration: %v (%v)", files, err)
	}
	version, err := strconv.Atoi(files[0][:3])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := migrations.Up(ctx, pool, migrationsThrough(t, version-1)); err != nil {
		t.Fatal(err)
	}
	ws, chat, member, agent := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	if _, err := pool.Exec(ctx, `INSERT INTO chats (id, workspace_id, owner_user_id, agent_id, title, created_at, updated_at)
		VALUES ($1, $2, $3, $4, 'Existing chat', now(), now())`, chat, ws, member, agent); err != nil {
		t.Fatal(err)
	}
	through := migrationsThrough(t, version)
	if _, err := migrations.Up(ctx, pool, through); err != nil {
		t.Fatal(err)
	}
	var delegated bool
	if err := pool.QueryRow(ctx, "SELECT issue_creation FROM chats WHERE workspace_id = $1 AND id = $2", ws, chat).Scan(&delegated); err != nil || delegated {
		t.Fatalf("existing chat delegated = %t: %v", delegated, err)
	}
	if _, err := pool.Exec(ctx, "UPDATE chats SET issue_creation = TRUE, visibility = 'workspace' WHERE workspace_id = $1 AND id = $2", ws, chat); err == nil {
		t.Fatal("shared chat accepted delegation")
	}
	if _, err := migrations.Down(ctx, pool, through, 1); err != nil {
		t.Fatal(err)
	}
	var owner uuid.UUID
	if err := pool.QueryRow(ctx, "SELECT owner_user_id FROM chats WHERE workspace_id = $1 AND id = $2", ws, chat).Scan(&owner); err != nil || owner != member {
		t.Fatalf("chat owner after downgrade = %s: %v", owner, err)
	}
}
