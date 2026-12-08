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

func TestIMThreadUpgradePreservesOnlyMemberOwnedMappings(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	pool := testutil.NewEmptyDB(t)
	files, err := fs.Glob(schema.FS, "???_message_issue_drafts.up.sql")
	if err != nil || len(files) != 1 {
		t.Fatalf("locate migration: %v, %v", files, err)
	}
	v, err := strconv.Atoi(files[0][:3])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := migrations.Up(ctx, pool, migrationsThrough(t, v-1)); err != nil {
		t.Fatal(err)
	}
	ws, owner, channel, chat, agent := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("INSERT INTO agent_messaging_channels(id,workspace_id,owner_user_id,agent_id,provider) VALUES($1,$2,$3,$4,'slack')", channel, ws, owner, agent)
	exec("INSERT INTO chats(id,workspace_id,owner_user_id,agent_id,title,created_at,updated_at) VALUES($1,$2,$3,$4,'Old chat',now(),now())", chat, ws, owner, agent)
	exec("INSERT INTO im_thread_sessions(workspace_id,channel_id,external_thread_key,chat_id,updated_at) VALUES($1,$2,'thread',$3,now())", ws, channel, chat)
	through := migrationsThrough(t, v)
	if _, err := migrations.Up(ctx, pool, through); err != nil {
		t.Fatal(err)
	}
	var got uuid.UUID
	if err := pool.QueryRow(ctx, "SELECT user_id FROM im_thread_sessions WHERE workspace_id=$1 AND chat_id=$2", ws, chat).Scan(&got); err != nil || got != owner {
		t.Fatalf("owner=%v err=%v", got, err)
	}
	exec("INSERT INTO im_thread_sessions(workspace_id,channel_id,user_id,external_thread_key,chat_id,updated_at) VALUES($1,$2,$3,'thread',$4,now())", ws, channel, uuid.New(), uuid.New())
	if _, err := migrations.Down(ctx, pool, through, 1); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, "SELECT chat_id FROM im_thread_sessions WHERE workspace_id=$1 AND channel_id=$2 AND external_thread_key='thread'", ws, channel).Scan(&got); err != nil || got != chat {
		t.Fatalf("legacy chat=%v err=%v", got, err)
	}
}
