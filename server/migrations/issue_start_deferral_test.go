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

func TestIssueStartDeferralUpgradeAndDowngrade(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	pool := testutil.NewEmptyDB(t)
	files, err := fs.Glob(schema.FS, "???_issue_start_deferral.up.sql")
	if err != nil || len(files) != 1 {
		t.Fatalf("locate issue start deferral migration: %v (%v)", files, err)
	}
	version, err := strconv.Atoi(files[0][:3])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := migrations.Up(ctx, pool, migrationsThrough(t, version-1)); err != nil {
		t.Fatal(err)
	}
	ws, issue, owner := uuid.New(), uuid.New(), uuid.New()
	_, err = pool.Exec(ctx, `INSERT INTO issues (id,workspace_id,number,title,status_key,priority,creator_type,creator_id,position,created_at,updated_at)
		VALUES ($1,$2,1,'Existing issue','todo','none','member',$3,0,now(),now())`, issue, ws, owner)
	if err != nil {
		t.Fatal(err)
	}
	through := migrationsThrough(t, version)
	if _, err := migrations.Up(ctx, pool, through); err != nil {
		t.Fatal(err)
	}
	var deferred bool
	if err := pool.QueryRow(ctx, `SELECT start_deferred FROM issues WHERE workspace_id=$1 AND id=$2`, ws, issue).Scan(&deferred); err != nil || deferred {
		t.Fatalf("existing issue deferred=%t: %v", deferred, err)
	}
	if _, err := migrations.Down(ctx, pool, through, 1); err != nil {
		t.Fatal(err)
	}
	var title string
	if err := pool.QueryRow(ctx, `SELECT title FROM issues WHERE workspace_id=$1 AND id=$2`, ws, issue).Scan(&title); err != nil || title != "Existing issue" {
		t.Fatalf("issue after downgrade = %q: %v", title, err)
	}
}
