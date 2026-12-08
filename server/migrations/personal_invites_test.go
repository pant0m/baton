package migrations_test

import (
	"io/fs"
	"strconv"
	"testing"

	"baton/server/internal/migrations"
	"baton/server/internal/testutil"
	schema "baton/server/migrations"
)

func TestPersonalInviteDeclineSurvivesDowngrade(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	pool := testutil.NewEmptyDB(t)
	files, err := fs.Glob(schema.FS, "???_personal_invites.up.sql")
	if err != nil || len(files) != 1 {
		t.Fatalf("locate personal invites migration: %v (%v)", files, err)
	}
	version, err := strconv.Atoi(files[0][:3])
	if err != nil {
		t.Fatal(err)
	}
	through := migrationsThrough(t, version)
	if _, err := migrations.Up(ctx, pool, through); err != nil {
		t.Fatal(err)
	}
	var id string
	if err := pool.QueryRow(ctx, `INSERT INTO workspace_invites
		(workspace_id, email, role, token_hash, token_prefix, invited_by, expires_at, declined_at)
		VALUES (gen_random_uuid(), 'recipient@example.com', 'member', 'hash', 'prefix', gen_random_uuid(), now() + interval '7 days', now())
		RETURNING id`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if _, err := migrations.Down(ctx, pool, through, 1); err != nil {
		t.Fatal(err)
	}
	var closed bool
	if err := pool.QueryRow(ctx, "SELECT revoked_at IS NOT NULL FROM workspace_invites WHERE id=$1", id).Scan(&closed); err != nil || !closed {
		t.Fatalf("declined invitation after downgrade: closed=%v err=%v", closed, err)
	}
}
