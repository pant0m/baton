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

func TestProjectArchiveSubscriptionsMigrationRoundTrip(t *testing.T) {
	t.Parallel()
	files, err := fs.Glob(schema.FS, "*_project_archive_subscriptions.up.sql")
	if err != nil || len(files) != 1 {
		t.Fatalf("find project archive migration: %v, %v", files, err)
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
	ws, project, owner, outsider := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	if _, err := pool.Exec(ctx, `INSERT INTO projects (id, workspace_id, name, status, priority, visibility, workflow_id, creator_type, creator_id, created_at, updated_at)
VALUES ($1, $2, 'Existing', 'planned', 'none', 'private', gen_random_uuid(), 'member', $3, now(), now())`, project, ws, owner); err != nil {
		t.Fatal(err)
	}
	through := migrationsThrough(t, version)
	if _, err := migrations.Up(ctx, pool, through); err != nil {
		t.Fatal(err)
	}
	var archived bool
	if err := pool.QueryRow(ctx, "SELECT archived_at IS NOT NULL OR archived_by IS NOT NULL FROM projects WHERE id = $1", project).Scan(&archived); err != nil || archived {
		t.Fatalf("existing project archived = %v, error = %v", archived, err)
	}
	if _, err := pool.Exec(ctx, "UPDATE projects SET archived_by = gen_random_uuid() WHERE id = $1", project); err == nil {
		t.Error("migration accepted an archiver without an archive time")
	}
	if _, err := pool.Exec(ctx, "UPDATE projects SET archived_at = now(), archived_by = $2 WHERE id = $1", project, owner); err != nil {
		t.Fatalf("archive project: %v", err)
	}

	subscribe := `INSERT INTO project_subscribers (workspace_id, project_id, user_id, created_at) VALUES ($1, $2, $3, now())`
	if _, err := pool.Exec(ctx, subscribe, ws, project, owner); err != nil {
		t.Fatalf("subscribe: %v", err)
	}
	if _, err := pool.Exec(ctx, subscribe, ws, project, owner); err == nil {
		t.Error("migration accepted a duplicate project subscription")
	}
	if _, err := pool.Exec(ctx, `INSERT INTO project_activities (workspace_id, project_id, actor_type, actor_id, action, created_at)
VALUES ($1, $2, 'member', $3, 'project_renamed', now())`, ws, project, owner); err == nil {
		t.Error("migration accepted an unknown project activity")
	}

	// A project-level inbox item follows the recipient's current project access.
	for _, user := range []uuid.UUID{owner, outsider} {
		if _, err := pool.Exec(ctx, `INSERT INTO members (workspace_id, user_id, role, created_at) VALUES ($1, $2, 'member', now())`, ws, user); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO inbox_items (workspace_id, user_id, kind, title, body, actor_type, details, created_at)
VALUES ($1, $2, 'project_archived', 'Existing', '', 'member', jsonb_build_object('project_id', $3::text), now())`, ws, user, project); err != nil {
			t.Fatal(err)
		}
	}
	visible := func(user uuid.UUID) bool {
		t.Helper()
		var ok bool
		if err := pool.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM visible_inbox_items WHERE workspace_id = $1 AND user_id = $2)", ws, user).Scan(&ok); err != nil {
			t.Fatal(err)
		}
		return ok
	}
	if !visible(owner) || visible(outsider) {
		t.Fatalf("project inbox visibility: creator %v, outsider %v", visible(owner), visible(outsider))
	}

	if _, err := migrations.Down(ctx, pool, through, 1); err != nil {
		t.Fatal(err)
	}
	var leftovers int
	if err := pool.QueryRow(ctx, `SELECT
    (SELECT count(*) FROM information_schema.columns WHERE table_name = 'projects' AND column_name LIKE 'archived_%') +
    (SELECT count(*) FROM information_schema.tables WHERE table_name IN ('project_subscribers', 'project_activities'))`).Scan(&leftovers); err != nil || leftovers != 0 {
		t.Fatalf("schema after down = %d, error = %v", leftovers, err)
	}
	if !visible(outsider) {
		t.Fatal("down migration did not restore the previous inbox view")
	}
}
