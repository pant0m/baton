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

func TestDocFoldersMigration(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	pool := testutil.NewEmptyDB(t)
	files, err := fs.Glob(schema.FS, "???_doc_folders.up.sql")
	if err != nil || len(files) != 1 {
		t.Fatalf("locate doc folders migration: %v (%v)", files, err)
	}
	version, err := strconv.Atoi(files[0][:3])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := migrations.Up(ctx, pool, migrationsThrough(t, version-1)); err != nil {
		t.Fatal(err)
	}

	ws, docID, member := uuid.New(), uuid.New(), uuid.New()
	if _, err := pool.Exec(ctx, `INSERT INTO docs (id, workspace_id, title, content, created_by_type, created_by_id, updated_by_type, updated_by_id, created_at, updated_at)
		VALUES ($1, $2, 'Existing doc', '# Hello', 'member', $3, 'member', $3, now(), now())`, docID, ws, member); err != nil {
		t.Fatal(err)
	}

	through := migrationsThrough(t, version)
	if _, err := migrations.Up(ctx, pool, through); err != nil {
		t.Fatal(err)
	}

	var existingFolder *uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT folder_id FROM docs WHERE workspace_id = $1 AND id = $2`, ws, docID).Scan(&existingFolder); err != nil {
		t.Fatalf("read existing doc folder_id: %v", err)
	}
	if existingFolder != nil {
		t.Fatalf("existing doc folder_id = %v, want nil", existingFolder)
	}

	folderID := uuid.New()
	if _, err := pool.Exec(ctx, `INSERT INTO doc_folders (id, workspace_id, name, position, created_by_type, created_by_id, created_at, updated_at)
		VALUES ($1, $2, 'Engineering', 1000, 'member', $3, now(), now())`, folderID, ws, member); err != nil {
		t.Fatalf("insert doc folder: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE docs SET folder_id = $1 WHERE workspace_id = $2 AND id = $3`, folderID, ws, docID); err != nil {
		t.Fatalf("assign doc folder_id: %v", err)
	}

	if _, err := migrations.Down(ctx, pool, through, 1); err != nil {
		t.Fatal(err)
	}
	var title string
	if err := pool.QueryRow(ctx, `SELECT title FROM docs WHERE workspace_id = $1 AND id = $2`, ws, docID).Scan(&title); err != nil || title != "Existing doc" {
		t.Fatalf("doc after downgrade = %q: %v", title, err)
	}
}
