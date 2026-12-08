package migrations_test

import (
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"baton/server/internal/migrations"
	"baton/server/internal/testutil"
)

func TestProjectWorkflowMigrationPinsCurrentDefaults(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	pool := testutil.NewEmptyDB(t)
	if _, err := migrations.Up(ctx, pool, migrationsThrough(t, 65)); err != nil {
		t.Fatal(err)
	}
	wsA, wsB, owner := uuid.New(), uuid.New(), uuid.New()
	defaultA, defaultB, custom := uuid.New(), uuid.New(), uuid.New()
	legacyA, legacyB, explicit := uuid.New(), uuid.New(), uuid.New()
	if _, err := pool.Exec(ctx, `
		INSERT INTO workflows (workspace_id, id, name, is_default, created_at, updated_at)
		VALUES ($1, $3, 'Promoted A', true, now(), now()),
		       ($2, $4, 'Promoted B', true, now(), now()),
		       ($1, $5, 'Default', false, now(), now())`, wsA, wsB, defaultA, defaultB, custom); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO projects (workspace_id, id, name, workflow_id, creator_type, creator_id, created_at, updated_at)
		VALUES ($1, $3, 'Legacy A', NULL, 'member', $7, now(), now()),
		       ($2, $4, 'Legacy B', NULL, 'member', $7, now(), now()),
		       ($1, $5, 'Explicit', $6, 'member', $7, now(), now())`, wsA, wsB, legacyA, legacyB, explicit, custom, owner); err != nil {
		t.Fatal(err)
	}
	through066 := migrationsThrough(t, 66)
	if _, err := migrations.Up(ctx, pool, through066); err != nil {
		t.Fatal(err)
	}
	assertBindings := func() {
		t.Helper()
		for _, project := range []struct{ workspace, id, workflow uuid.UUID }{
			{wsA, legacyA, defaultA}, {wsB, legacyB, defaultB}, {wsA, explicit, custom},
		} {
			var got uuid.NullUUID
			if err := pool.QueryRow(ctx, "SELECT workflow_id FROM projects WHERE workspace_id=$1 AND id=$2", project.workspace, project.id).Scan(&got); err != nil {
				t.Fatal(err)
			}
			if !got.Valid || got.UUID != project.workflow {
				t.Errorf("project %s workflow = %v, want %s", project.id, got, project.workflow)
			}
		}
	}
	assertBindings()
	const clearWorkflow = "UPDATE projects SET workflow_id=NULL WHERE workspace_id=$1 AND id=$2"
	_, err := pool.Exec(ctx, clearWorkflow, wsA, explicit)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23502" {
		t.Fatalf("clearing project workflow after upgrade: %v, want not_null_violation", err)
	}
	if _, err := migrations.Down(ctx, pool, through066, 1); err != nil {
		t.Fatal(err)
	}
	assertBindings()
	if _, err := pool.Exec(ctx, clearWorkflow, wsA, explicit); err != nil {
		t.Fatalf("clearing project workflow after downgrade: %v", err)
	}
}
