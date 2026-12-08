package migrations_test

import (
	"errors"
	"io/fs"
	"strconv"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"baton/server/internal/migrations"
	"baton/server/internal/testutil"
	schema "baton/server/migrations"
)

func TestQuickActionVisibilityAndProjectFoldersMigrationRoundTrip(t *testing.T) {
	t.Parallel()
	files, err := fs.Glob(schema.FS, "*_quick_action_visibility_and_project_folders.up.sql")
	if err != nil || len(files) != 1 {
		t.Fatalf("find quick action visibility and project folders migration: %v, %v", files, err)
	}
	version, err := strconv.Atoi(migrationName.FindStringSubmatch(files[0])[1])
	if err != nil {
		t.Fatal(err)
	}

	ctx := t.Context()
	pool := testutil.NewEmptyDB(t)
	if _, err := migrations.Up(ctx, pool, migrationsThrough(t, version-1)); err != nil {
		t.Fatal(err)
	}

	ws, creator, qaID, projectID, folderID := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	if _, err := pool.Exec(ctx, `INSERT INTO quick_actions (id, workspace_id, name, prompt, created_by)
VALUES ($1, $2, 'Legacy QA', 'Review changes', $3)`, qaID, ws, creator); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO projects (id, workspace_id, name, status, priority, visibility, workflow_id, creator_type, creator_id, created_at, updated_at)
VALUES ($1, $2, 'Legacy Project', 'planned', 'none', 'workspace', gen_random_uuid(), 'member', $3, now(), now())`, projectID, ws, creator); err != nil {
		t.Fatal(err)
	}

	through := migrationsThrough(t, version)
	if _, err := migrations.Up(ctx, pool, through); err != nil {
		t.Fatal(err)
	}

	// Existing quick actions default to workspace visibility.
	var visibility string
	if err := pool.QueryRow(ctx, `SELECT visibility FROM quick_actions WHERE workspace_id = $1 AND id = $2`, ws, qaID).Scan(&visibility); err != nil {
		t.Fatal(err)
	}
	if visibility != "workspace" {
		t.Fatalf("existing quick_action visibility = %q, want workspace", visibility)
	}

	// Invalid visibility rejected by CHECK constraint.
	if _, err := pool.Exec(ctx, `UPDATE quick_actions SET visibility = 'public' WHERE id = $1`, qaID); err == nil {
		t.Fatal("expected invalid quick_actions.visibility to fail check constraint")
	} else {
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "23514" || pgErr.ConstraintName != "quick_actions_visibility_check" {
			t.Fatalf("unexpected error for invalid visibility: %v", err)
		}
	}

	// Valid private visibility succeeds.
	if _, err := pool.Exec(ctx, `UPDATE quick_actions SET visibility = 'private' WHERE id = $1`, qaID); err != nil {
		t.Fatalf("update quick action to private: %v", err)
	}

	// Existing projects have NULL folder_id.
	var folder *uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT folder_id FROM projects WHERE workspace_id = $1 AND id = $2`, ws, projectID).Scan(&folder); err != nil {
		t.Fatal(err)
	}
	if folder != nil {
		t.Fatalf("existing project folder_id = %v, want nil", folder)
	}

	// Insert into project_folders and assign project to it.
	if _, err := pool.Exec(ctx, `INSERT INTO project_folders (id, workspace_id, name, position, created_by)
VALUES ($1, $2, 'Platform', 1, $3)`, folderID, ws, creator); err != nil {
		t.Fatalf("insert project_folder: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE projects SET folder_id = $2 WHERE workspace_id = $1 AND id = $3`, ws, folderID, projectID); err != nil {
		t.Fatalf("assign project folder_id: %v", err)
	}

	// Revert migration cleanly.
	if _, err := migrations.Down(ctx, pool, through, 1); err != nil {
		t.Fatalf("down migration: %v", err)
	}
	var leftovers int
	if err := pool.QueryRow(ctx, `SELECT
    (SELECT count(*) FROM information_schema.columns WHERE table_name = 'quick_actions' AND column_name = 'visibility') +
    (SELECT count(*) FROM information_schema.columns WHERE table_name = 'projects' AND column_name = 'folder_id') +
    (SELECT count(*) FROM information_schema.tables WHERE table_name = 'project_folders')`).Scan(&leftovers); err != nil || leftovers != 0 {
		t.Fatalf("leftovers after down = %d, err = %v", leftovers, err)
	}

	// Re-apply cleanly.
	if _, err := migrations.Up(ctx, pool, through); err != nil {
		t.Fatalf("re-up migration: %v", err)
	}
}
