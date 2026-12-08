package migrations_test

import (
	"io/fs"
	"strconv"
	"testing"

	"baton/server/internal/migrations"
	"baton/server/internal/testutil"
	schema "baton/server/migrations"
)

func TestWorkspaceGuestsMigration(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	pool := testutil.NewEmptyDB(t)
	files, err := fs.Glob(schema.FS, "???_workspace_guests.up.sql")
	if err != nil || len(files) != 1 {
		t.Fatalf("locate workspace guests migration: %v (%v)", files, err)
	}
	version, err := strconv.Atoi(files[0][:3])
	if err != nil {
		t.Fatal(err)
	}
	through := migrationsThrough(t, version)
	if _, err := migrations.Up(ctx, pool, through); err != nil {
		t.Fatal(err)
	}
	exec := func(sql string, args ...any) error {
		_, err := pool.Exec(ctx, sql, args...)
		return err
	}
	var ws, guest, member, project string
	if err := pool.QueryRow(ctx, `SELECT gen_random_uuid(), gen_random_uuid(), gen_random_uuid(), gen_random_uuid()`).Scan(&ws, &guest, &member, &project); err != nil {
		t.Fatal(err)
	}
	if err := exec(`INSERT INTO members (workspace_id, user_id, role) VALUES ($1, $2, 'guest'), ($1, $3, 'member')`, ws, guest, member); err != nil {
		t.Fatalf("insert guest member: %v", err)
	}
	if err := exec(`INSERT INTO members (workspace_id, user_id, role) VALUES ($1, gen_random_uuid(), 'viewer')`, ws); err == nil {
		t.Fatal("members accepted an unknown role")
	}
	invite := `INSERT INTO workspace_invites (workspace_id, role, token_hash, token_prefix, invited_by, expires_at, project_ids)
		VALUES ($1, $2, gen_random_uuid()::text, 'bati_test', $3, now(), $4)`
	if err := exec(invite, ws, "guest", member, []string{project}); err != nil {
		t.Fatalf("insert guest invite: %v", err)
	}
	if err := exec(invite, ws, "member", member, []string{project}); err == nil {
		t.Fatal("a member invite accepted projects")
	}
	tooMany := make([]string, 101)
	for i := range tooMany {
		tooMany[i] = project
	}
	if err := exec(invite, ws, "guest", member, tooMany); err == nil {
		t.Fatal("a guest invite accepted more than 100 projects")
	}
	if err := exec(`INSERT INTO project_members (workspace_id, project_id, user_id, added_by) VALUES ($1, $2, $3, $4)`, ws, project, guest, member); err != nil {
		t.Fatal(err)
	}
	if _, err := migrations.Down(ctx, pool, through, 1); err != nil {
		t.Fatal(err)
	}
	var guests, grants, invites int
	if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM members WHERE role = 'guest'), (SELECT count(*) FROM project_members),
		(SELECT count(*) FROM workspace_invites)`).Scan(&guests, &grants, &invites); err != nil {
		t.Fatal(err)
	}
	if guests != 0 || grants != 0 || invites != 0 {
		t.Fatalf("after down: guests=%d grants=%d invites=%d, want none", guests, grants, invites)
	}
	if err := exec(`INSERT INTO workspace_invites (workspace_id, role, token_hash, token_prefix, invited_by, expires_at)
		VALUES ($1, 'guest', 'x', 'bati_test', $2, now())`, ws, member); err == nil {
		t.Fatal("down kept the guest invite role")
	}
}
