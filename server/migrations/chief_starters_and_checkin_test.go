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

func TestChiefStartersAndCheckinMigration(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	pool := testutil.NewEmptyDB(t)
	files, err := fs.Glob(schema.FS, "???_chief_starters_and_checkin.up.sql")
	if err != nil || len(files) != 1 {
		t.Fatalf("locate chief starters migration: %v (%v)", files, err)
	}
	version, err := strconv.Atoi(files[0][:3])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := migrations.Up(ctx, pool, migrationsThrough(t, version-1)); err != nil {
		t.Fatal(err)
	}

	ws, userID, chiefID := uuid.New(), uuid.New(), uuid.New()
	if _, err := pool.Exec(ctx, `INSERT INTO agents (
		id, workspace_id, name, description, instructions, model, thinking_level,
		env_vars, custom_args, max_concurrency, is_chief_of_staff, created_by, created_at, updated_at
	) VALUES ($1, $2, 'Chief', '', '', '', '', '{}'::jsonb, '[]'::jsonb, 6, TRUE, $3, now(), now())`,
		chiefID, ws, userID); err != nil {
		t.Fatal(err)
	}

	through := migrationsThrough(t, version)
	if _, err := migrations.Up(ctx, pool, through); err != nil {
		t.Fatal(err)
	}

	// Default conversation_starters is an empty JSON array.
	var starters string
	if err := pool.QueryRow(ctx, `SELECT conversation_starters::text FROM agents WHERE workspace_id = $1 AND id = $2`, ws, chiefID).Scan(&starters); err != nil || starters != "[]" {
		t.Fatalf("conversation_starters = %q: %v", starters, err)
	}
	// Non-array conversation_starters is rejected.
	if _, err := pool.Exec(ctx, `UPDATE agents SET conversation_starters = '{}'::jsonb WHERE workspace_id = $1 AND id = $2`, ws, chiefID); err == nil {
		t.Fatal("expected check constraint error for non-array conversation_starters")
	}

	// Archiving the Chief still prevents inserting a second Chief in the same workspace.
	if _, err := pool.Exec(ctx, `UPDATE agents SET archived_at = now() WHERE workspace_id = $1 AND id = $2`, ws, chiefID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO agents (
		id, workspace_id, name, description, instructions, model, thinking_level,
		env_vars, custom_args, max_concurrency, is_chief_of_staff, created_by, created_at, updated_at
	) VALUES ($1, $2, 'Chief 2', '', '', '', '', '{}'::jsonb, '[]'::jsonb, 6, TRUE, $3, now(), now())`,
		uuid.New(), ws, userID); err == nil {
		t.Fatal("expected unique index violation when inserting second chief while first is archived")
	}

	// Restoring the Chief succeeds cleanly.
	if _, err := pool.Exec(ctx, `UPDATE agents SET archived_at = NULL WHERE workspace_id = $1 AND id = $2`, ws, chiefID); err != nil {
		t.Fatal(err)
	}

	if _, err := migrations.Down(ctx, pool, through, 1); err != nil {
		t.Fatal(err)
	}
}
