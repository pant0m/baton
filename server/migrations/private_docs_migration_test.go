package migrations_test

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"baton/server/internal/migrations"
	"baton/server/internal/testutil"
)

func TestPrivateDocsMigrationRefusesDestructiveRollback(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	pool := testutil.NewEmptyDB(t)
	through := migrationsThrough(t, 116)
	if _, err := migrations.Up(ctx, pool, through); err != nil {
		t.Fatal(err)
	}

	wsID := uuid.New()
	userID := uuid.New()
	privDocID := uuid.New()
	pubDocID := uuid.New()

	if _, err := pool.Exec(ctx,
		`INSERT INTO users (id, email, name) VALUES ($1, 'alice@example.test', 'Alice')`,
		userID,
	); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx,
		`INSERT INTO workspaces (id, name, slug, issue_prefix) VALUES ($1, 'Acme', 'acme', 'ACM')`,
		wsID,
	); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx,
		`INSERT INTO members (workspace_id, user_id, role) VALUES ($1, $2, 'owner')`,
		wsID, userID,
	); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO docs (id, workspace_id, title, content, icon, position, visibility, revision, created_by_type, created_by_id, updated_by_type, updated_by_id, created_at, updated_at)
		VALUES
			($1, $3, 'Private Note', 'secret', '', 0, 'private', 1, 'member', $4, 'member', $4, now(), now()),
			($2, $3, 'Workspace Doc', 'shared', '', 1, 'workspace', 1, 'member', $4, 'member', $4, now(), now())`,
		privDocID, pubDocID, wsID, userID,
	); err != nil {
		t.Fatal(err)
	}

	// Rollback must be refused while a live private document exists, without deleting it.
	if _, err := migrations.Down(ctx, pool, through, 1); err == nil || !strings.Contains(err.Error(), "cannot roll back private docs") {
		t.Fatalf("downgrade with live private doc = %v, want refusal", err)
	}
	var privStillThere int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM docs WHERE id = $1 AND content = 'secret'`, privDocID).Scan(&privStillThere); err != nil || privStillThere != 1 {
		t.Fatalf("private doc after refused rollback: count=%d, err=%v", privStillThere, err)
	}

	// Rollback must also be refused while a purge-pending document exists.
	if _, err := pool.Exec(ctx, `UPDATE docs SET visibility = 'workspace', purge_pending_at = now() WHERE id = $1`, privDocID); err != nil {
		t.Fatal(err)
	}
	if _, err := migrations.Down(ctx, pool, through, 1); err == nil || !strings.Contains(err.Error(), "cannot roll back private docs") {
		t.Fatalf("downgrade with purge-pending doc = %v, want refusal", err)
	}

	// Once private and purge-pending rows are cleared, rollback succeeds and preserves workspace docs.
	if _, err := pool.Exec(ctx, `DELETE FROM docs WHERE id = $1`, privDocID); err != nil {
		t.Fatal(err)
	}
	if _, err := migrations.Down(ctx, pool, through, 1); err != nil {
		t.Fatalf("downgrade after clearing private docs: %v", err)
	}
	var pubStillThere int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM docs WHERE id = $1 AND content = 'shared'`, pubDocID).Scan(&pubStillThere); err != nil || pubStillThere != 1 {
		t.Fatalf("workspace doc after rollback: count=%d, err=%v", pubStillThere, err)
	}
	if _, err := migrations.Up(ctx, pool, through); err != nil {
		t.Fatalf("re-apply migration 116: %v", err)
	}
}
