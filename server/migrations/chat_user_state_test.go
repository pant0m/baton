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

func TestChatUserStateUpgradeAndDowngrade(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	pool := testutil.NewEmptyDB(t)
	files, err := fs.Glob(schema.FS, "???_chat_user_state.up.sql")
	if err != nil || len(files) != 1 {
		t.Fatalf("locate chat user state migration: %v (%v)", files, err)
	}
	version, err := strconv.Atoi(files[0][:3])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := migrations.Up(ctx, pool, migrationsThrough(t, version-1)); err != nil {
		t.Fatal(err)
	}
	ws, chat, owner := uuid.New(), uuid.New(), uuid.New()
	_, err = pool.Exec(ctx, `INSERT INTO chats(id,workspace_id,owner_user_id,agent_id,title,created_at,updated_at)
		VALUES ($1,$2,$3,gen_random_uuid(),'existing chat',now(),now())`, chat, ws, owner)
	if err != nil {
		t.Fatal(err)
	}
	through := migrationsThrough(t, version)
	if _, err := migrations.Up(ctx, pool, through); err != nil {
		t.Fatal(err)
	}
	_, err = pool.Exec(ctx, `INSERT INTO chat_user_states(workspace_id,chat_id,user_id,pinned_at) VALUES ($1,$2,$3,now())`, ws, chat, owner)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := migrations.Down(ctx, pool, through, 1); err != nil {
		t.Fatal(err)
	}
	var chatExists, stateExists bool
	err = pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM chats WHERE workspace_id=$1 AND id=$2),
		to_regclass('chat_user_states') IS NOT NULL`, ws, chat).Scan(&chatExists, &stateExists)
	if err != nil || !chatExists || stateExists {
		t.Fatalf("downgrade left chat=%t, state table=%t: %v", chatExists, stateExists, err)
	}
}
