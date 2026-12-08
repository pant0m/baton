package migrations_test

import (
	"io/fs"
	"strconv"
	"testing"

	"baton/server/internal/migrations"
	"baton/server/internal/testutil"
	schema "baton/server/migrations"

	"github.com/google/uuid"
)

func TestMCPTeamReconnectNoticeMigration(t *testing.T) {
	t.Parallel()
	files, err := fs.Glob(schema.FS, "???_mcp_team_reconnect_notice.up.sql")
	if err != nil || len(files) != 1 {
		t.Fatalf("locate team reconnect notice migration: %v %v", files, err)
	}
	version, err := strconv.Atoi(files[0][:3])
	if err != nil {
		t.Fatal(err)
	}
	pool := testutil.NewEmptyDB(t)
	ctx := t.Context()
	through := migrationsThrough(t, version)
	if _, err = migrations.Up(ctx, pool, through); err != nil {
		t.Fatal(err)
	}
	ws, user, app := uuid.New(), uuid.New(), uuid.New()
	insert := func(episode string) error {
		_, err := pool.Exec(ctx, `INSERT INTO inbox_items (workspace_id,user_id,kind,title,body,actor_type,details,created_at)
VALUES ($1,$2,'app_connection_required','Reconnect','','system',jsonb_build_object('app_id',$3::text,'episode',$4::text),now())`, ws, user, app, episode)
		return err
	}
	if err = insert("1"); err != nil {
		t.Fatal(err)
	}
	if insert("1") == nil {
		t.Fatal("a second notice for the same failed team authorization was accepted")
	}
	if err = insert("2"); err != nil {
		t.Fatalf("a later failure was rejected: %v", err)
	}
	if _, err = migrations.Down(ctx, pool, through, 1); err != nil {
		t.Fatal(err)
	}
	if _, err = migrations.Up(ctx, pool, through); err != nil {
		t.Fatal(err)
	}
}
