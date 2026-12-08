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

func TestChatAttachmentUpgradeAndDowngrade(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	pool := testutil.NewEmptyDB(t)
	files, err := fs.Glob(schema.FS, "???_chat_attachments.up.sql")
	if err != nil || len(files) != 1 {
		t.Fatalf("locate chat attachment migration: %v (%v)", files, err)
	}
	version, err := strconv.Atoi(files[0][:3])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := migrations.Up(ctx, pool, migrationsThrough(t, version-1)); err != nil {
		t.Fatal(err)
	}
	ws, uploader, issueFile, sharedFile, discarded := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	_, err = pool.Exec(ctx, `INSERT INTO attachments(id,workspace_id,uploader_type,uploader_id,issue_id,filename,storage_key,size,created_at,bound_at)
		VALUES ($1,$2,'member',$3,gen_random_uuid(),'old','issue-file',5,now(),now())`, issueFile, ws, uploader)
	if err != nil {
		t.Fatal(err)
	}
	through := migrationsThrough(t, version)
	if _, err := migrations.Up(ctx, pool, through); err != nil {
		t.Fatal(err)
	}
	_, err = pool.Exec(ctx, `INSERT INTO attachments(id,workspace_id,uploader_type,uploader_id,chat_id,chat_message_id,filename,storage_key,size,created_at)
		VALUES ($1,$3,'member',$4,gen_random_uuid(),gen_random_uuid(),'shared','issue-file',5,now()),
		       ($2,$3,'member',$4,gen_random_uuid(),NULL,'draft','draft-file',5,now())`, sharedFile, discarded, ws, uploader)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := migrations.Down(ctx, pool, through, 1); err != nil {
		t.Fatal(err)
	}
	var issueLive, draftQueued, sharedQueued bool
	err = pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM attachments WHERE workspace_id=$1 AND id=$2),
		EXISTS(SELECT 1 FROM attachment_file_deletions WHERE workspace_id=$1 AND id=$3),
		EXISTS(SELECT 1 FROM attachment_file_deletions WHERE workspace_id=$1 AND id=$4)`, ws, issueFile, discarded, sharedFile).
		Scan(&issueLive, &draftQueued, &sharedQueued)
	if err != nil || !issueLive || !draftQueued || sharedQueued {
		t.Fatalf("downgrade kept issue=%t, queued draft=%t and shared=%t: %v", issueLive, draftQueued, sharedQueued, err)
	}
}
