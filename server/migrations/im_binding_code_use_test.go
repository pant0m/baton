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

func TestIMBindingCodeUseMigration(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	files, err := fs.Glob(schema.FS, "???_im_binding_code_use.up.sql")
	if err != nil || len(files) != 1 {
		t.Fatalf("locate migration: %v, %v", files, err)
	}
	v, err := strconv.Atoi(files[0][:3])
	if err != nil {
		t.Fatal(err)
	}
	pool := testutil.NewEmptyDB(t)
	if _, err := migrations.Up(ctx, pool, migrationsThrough(t, v-1)); err != nil {
		t.Fatal(err)
	}
	ws, channel := uuid.New(), uuid.New()
	if _, err := pool.Exec(ctx, "INSERT INTO im_binding_codes(workspace_id,channel_id,sender_id,token_hash,expires_at) VALUES($1,$2,'open','\\x01',now())", ws, channel); err != nil {
		t.Fatal(err)
	}
	through := migrationsThrough(t, v)
	if _, err := migrations.Up(ctx, pool, through); err != nil {
		t.Fatal(err)
	}
	var unused bool
	if err := pool.QueryRow(ctx, "SELECT used_at IS NULL FROM im_binding_codes WHERE workspace_id=$1 AND sender_id='open'", ws).Scan(&unused); err != nil || !unused {
		t.Fatalf("existing code unused=%v err=%v", unused, err)
	}
	if _, err := pool.Exec(ctx, "INSERT INTO im_binding_codes(workspace_id,channel_id,sender_id,token_hash,expires_at,used_at) VALUES($1,$2,'used','\\x02',now(),now())", ws, channel); err != nil {
		t.Fatal(err)
	}
	if _, err := migrations.Down(ctx, pool, through, 1); err != nil {
		t.Fatal(err)
	}
	var senders []string
	rows, err := pool.Query(ctx, "SELECT sender_id FROM im_binding_codes WHERE workspace_id=$1", ws)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		senders = append(senders, s)
	}
	if rows.Err() != nil || len(senders) != 1 || senders[0] != "open" {
		t.Fatalf("codes after down: %v %v", senders, rows.Err())
	}
}
