package service_test

import (
	"context"
	"errors"
	"io/fs"
	"slices"
	"testing"
	"testing/fstest"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"baton/server/internal/migrations"
	"baton/server/internal/service"
	"baton/server/internal/testutil"
	schema "baton/server/migrations"
	db "baton/server/pkg/db/generated"
)

var statusNow = time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC)

func statusClock() time.Time { return statusNow }

type builtinStatus struct {
	key, name, category string
	position            int32
}

var expectedBuiltins = []builtinStatus{
	{"backlog", "Backlog", "unstarted", 0},
	{"todo", "Todo", "unstarted", 1},
	{"in_progress", "In Progress", "started", 0},
	{"in_review", "In Review", "started", 1},
	{"blocked", "Blocked", "started", 2},
	{"done", "Done", "done", 0},
	{"cancelled", "Cancelled", "closed", 0},
}

func statusWorkspace(t *testing.T, workspaces *service.WorkspaceService, q *db.Queries, slug string) db.Workspace {
	t.Helper()
	userID := createWorkspaceUser(t, q, slug+"@example.com")
	workspace, err := workspaces.Create(t.Context(), userID, service.CreateWorkspaceInput{Name: slug, Slug: slug})
	if err != nil {
		t.Fatal(err)
	}
	return workspace
}

func statusFixture(t *testing.T) (*service.StatusService, uuid.UUID) {
	t.Helper()
	pool := testutil.NewDB(t)
	q := db.New(pool)
	workspace := statusWorkspace(t, service.NewWorkspaceService(pool, q, statusClock), q, "status-test")
	return service.NewStatusService(pool, q, statusClock, service.StatusUsage{}), workspace.ID
}

func listStatuses(t *testing.T, statuses *service.StatusService, wsID uuid.UUID) []service.Status {
	t.Helper()
	rows, err := statuses.List(t.Context(), wsID)
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func assertBuiltins(t *testing.T, rows []service.Status, now time.Time) {
	t.Helper()
	if len(rows) != len(expectedBuiltins) {
		t.Fatalf("status count = %d, want %d", len(rows), len(expectedBuiltins))
	}
	colors := make(map[string]string)
	for i, want := range expectedBuiltins {
		row := rows[i]
		got := builtinStatus{row.Key, row.Name, row.Category, row.Position}
		if got != want || !row.IsBuiltin || row.ArchivedAt.Valid {
			t.Errorf("status %d = %+v, want active built-in %+v", i, row, want)
		}
		if !row.CreatedAt.Equal(now) || !row.UpdatedAt.Equal(now) {
			t.Errorf("timestamps on %q = %v, %v, want %v", row.Key, row.CreatedAt, row.UpdatedAt, now)
		}
		if color, exists := colors[row.Category]; exists && color != row.Color {
			t.Errorf("status %q color = %q, want category color %q", row.Key, row.Color, color)
		}
		colors[row.Category] = row.Color
	}
	seen := make(map[string]bool)
	for category, color := range colors {
		if len(color) != 7 || color[0] != '#' || seen[color] {
			t.Errorf("category %q color %q must be a distinct #RRGGBB value", category, color)
		}
		seen[color] = true
	}
}

func TestNewWorkspaceGetsSevenBuiltins(t *testing.T) {
	t.Parallel()
	statuses, wsID := statusFixture(t)
	assertBuiltins(t, listStatuses(t, statuses, wsID), statusNow)
}

func TestMigrationBackfillsExistingWorkspaces(t *testing.T) {
	t.Parallel()
	pool := testutil.NewEmptyDB(t)
	legacy := fstest.MapFS{}
	names, err := fs.Glob(schema.FS, "00[1-7]_*.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		data, err := schema.FS.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		legacy[name] = &fstest.MapFile{Data: data}
	}
	ctx := t.Context()
	if _, err := migrations.Up(ctx, pool, legacy); err != nil {
		t.Fatal(err)
	}
	q := db.New(pool)
	var legacyWorkspaces []db.Workspace
	for _, slug := range []string{"legacy-one", "legacy-two"} {
		workspace := insertLegacyWorkspace(t, pool, slug, slug)
		legacyWorkspaces = append(legacyWorkspaces, workspace)
	}
	applied, err := migrations.Up(ctx, pool, schema.FS)
	if err != nil || !slices.Contains(applied, "008_issue_statuses") {
		t.Fatalf("migration applied %v, err = %v, want 008 among applied migrations", applied, err)
	}
	statuses := service.NewStatusService(pool, q, statusClock, service.StatusUsage{})
	fresh := statusWorkspace(t, service.NewWorkspaceService(pool, q, statusClock), q, "fresh-workspace")
	freshRows := listStatuses(t, statuses, fresh.ID)
	assertBuiltins(t, freshRows, statusNow)
	for _, workspace := range legacyWorkspaces {
		rows := listStatuses(t, statuses, workspace.ID)
		assertBuiltins(t, rows, workspace.CreatedAt)
		for i, row := range rows {
			if row.Color != freshRows[i].Color {
				t.Errorf("backfilled %q color = %q, seeded color = %q", row.Key, row.Color, freshRows[i].Color)
			}
		}
	}
}

func createStatus(t *testing.T, statuses *service.StatusService, wsID uuid.UUID, name string) service.Status {
	t.Helper()
	status, err := statuses.Create(t.Context(), wsID, service.CreateStatusInput{Name: name, Category: "started"})
	if err != nil {
		t.Fatal(err)
	}
	return status
}

func TestCreateCustomStatus(t *testing.T) {
	t.Parallel()
	statuses, wsID := statusFixture(t)
	defaultColor := listStatuses(t, statuses, wsID)[2].Color
	got := createStatus(t, statuses, wsID, "  QA Review ")
	if got.Key != "qa_review" || got.Name != "QA Review" || got.Category != "started" ||
		got.Position != 3 || got.Color != defaultColor || got.IsBuiltin ||
		!got.CreatedAt.Equal(statusNow) || !got.UpdatedAt.Equal(statusNow) {
		t.Errorf("created status = %+v, want QA Review at position 3 with category color and injected timestamps", got)
	}
	for _, name := range []string{"测试", "🧪", "QA-Review"} {
		want := map[string]string{"测试": "started_2", "🧪": "started_3", "QA-Review": "qa_review_2"}[name]
		if got := createStatus(t, statuses, wsID, name); got.Key != want {
			t.Errorf("key for %q = %q, want %q", name, got.Key, want)
		}
	}
}

func requireStatusValidation(t *testing.T, err error, field string) {
	t.Helper()
	var validation service.ErrValidation
	if !errors.As(err, &validation) || validation.Field != field {
		t.Errorf("error = %v, want validation on %q", err, field)
	}
}

func TestNameSluggingOntoBuiltinKeyIsRejected(t *testing.T) {
	t.Parallel()
	statuses, wsID := statusFixture(t)
	for _, name := range []string{"In Progress", "Todo", "In-Progress", "TODO!", "done", "started", "unstarted", "closed"} {
		t.Run(name, func(t *testing.T) {
			_, err := statuses.Create(t.Context(), wsID, service.CreateStatusInput{Name: name, Category: "started"})
			requireStatusValidation(t, err, "name")
		})
	}
}

func TestDuplicateNameIsRejectedCaseInsensitively(t *testing.T) {
	t.Parallel()
	statuses, wsID := statusFixture(t)
	first := createStatus(t, statuses, wsID, "Quality Assurance")
	second := createStatus(t, statuses, wsID, "QA")
	_, err := statuses.Create(t.Context(), wsID, service.CreateStatusInput{Name: "QUALITY ASSURANCE", Category: "closed"})
	requireStatusValidation(t, err, "name")
	_, err = statuses.Rename(t.Context(), wsID, second.Key, first.Name)
	requireStatusValidation(t, err, "name")
}

func TestRenameKeepsKey(t *testing.T) {
	t.Parallel()
	statuses, wsID := statusFixture(t)
	status := createStatus(t, statuses, wsID, "QA")
	renamed, err := statuses.Rename(t.Context(), wsID, status.Key, "QA Review")
	if err != nil || renamed.Key != status.Key || renamed.Name != "QA Review" {
		t.Fatalf("Rename() = %+v, err = %v, want new name and original key %q", renamed, err, status.Key)
	}
}

func TestBuiltinsAreImmutable(t *testing.T) {
	t.Parallel()
	statuses, wsID := statusFixture(t)
	ctx := t.Context()
	_, renameErr := statuses.Rename(ctx, wsID, "todo", "Renamed")
	_, recolorErr := statuses.Recolor(ctx, wsID, "todo", "#123456")
	archiveErr := statuses.Archive(ctx, wsID, "todo")
	for _, err := range []error{renameErr, recolorErr, archiveErr} {
		if !errors.Is(err, service.ErrBuiltinStatus) {
			t.Errorf("error = %v, want ErrBuiltinStatus", err)
		}
	}
	assertBuiltins(t, listStatuses(t, statuses, wsID), statusNow)
}

func TestReorderNeedsTheCompleteSet(t *testing.T) {
	t.Parallel()
	statuses, wsID := statusFixture(t)
	custom := createStatus(t, statuses, wsID, "QA")
	original := listStatuses(t, statuses, wsID)
	for _, keys := range [][]string{
		{"in_review", "blocked", custom.Key},
		{"in_review", "in_progress", "blocked", custom.Key, "todo"},
		{"in_review", "in_progress", "blocked", "blocked"},
	} {
		err := statuses.Reorder(t.Context(), wsID, "started", keys)
		requireStatusValidation(t, err, "keys")
		rows := listStatuses(t, statuses, wsID)
		if !slices.EqualFunc(rows, original, func(a, b service.Status) bool {
			return a.Key == b.Key && a.Position == b.Position
		}) {
			t.Fatalf("invalid reorder with %v changed the status order", keys)
		}
	}
}

func TestArchivedKeyStaysReserved(t *testing.T) {
	t.Parallel()
	statuses, wsID := statusFixture(t)
	status := createStatus(t, statuses, wsID, "qa")
	if err := statuses.Archive(t.Context(), wsID, status.Key); err != nil {
		t.Fatal(err)
	}
	got := createStatus(t, statuses, wsID, "QA")
	if got.Key != "qa_2" {
		t.Errorf("key = %q, want qa_2", got.Key)
	}
	for _, row := range listStatuses(t, statuses, wsID) {
		if row.Key == status.Key {
			t.Errorf("archived %q returned by List", row.Key)
		}
	}
}

func TestStatusesAreWorkspaceScoped(t *testing.T) {
	t.Parallel()
	pool := testutil.NewDB(t)
	q := db.New(pool)
	workspaces := service.NewWorkspaceService(pool, q, statusClock)
	a := statusWorkspace(t, workspaces, q, "status-alpha")
	b := statusWorkspace(t, workspaces, q, "status-beta")
	statuses := service.NewStatusService(pool, q, statusClock, service.StatusUsage{})
	created := createStatus(t, statuses, a.ID, "QA")
	if rows := listStatuses(t, statuses, b.ID); len(rows) != 7 {
		t.Errorf("workspace B has %d statuses, want only its seven built-ins", len(rows))
	}
	_, renameErr := statuses.Rename(t.Context(), b.ID, created.Key, "Foreign")
	_, recolorErr := statuses.Recolor(t.Context(), b.ID, created.Key, "#123456")
	for _, err := range []error{renameErr, recolorErr, statuses.Archive(t.Context(), b.ID, created.Key)} {
		if !errors.Is(err, service.ErrStatusNotFound) {
			t.Errorf("cross-workspace mutation error = %v, want ErrStatusNotFound", err)
		}
	}
	got := createStatus(t, statuses, b.ID, "QA")
	if got.Key != created.Key {
		t.Errorf("workspace B key = %q, want %q", got.Key, created.Key)
	}
}

func TestConcurrentCreateWithSameStatusName(t *testing.T) {
	t.Parallel()
	statuses, wsID := statusFixture(t)
	start := make(chan struct{})
	results := make(chan error, 2)
	for range 2 {
		go func() {
			<-start
			_, err := statuses.Create(t.Context(), wsID, service.CreateStatusInput{Name: "QA", Category: "started"})
			results <- err
		}()
	}
	close(start)
	successes := 0
	for range 2 {
		if err := <-results; err == nil {
			successes++
		} else {
			requireStatusValidation(t, err, "name")
		}
	}
	rows := listStatuses(t, statuses, wsID)
	if successes != 1 || len(rows) != 8 || rows[5].Key != "qa" {
		t.Errorf("successes = %d, persisted statuses = %+v, want exactly one custom status 'qa'", successes, rows)
	}
}

func TestRenameStatusCanDeriveReservedKey(t *testing.T) {
	t.Parallel()
	statuses, wsID := statusFixture(t)
	status := createStatus(t, statuses, wsID, "QA")
	got, err := statuses.Rename(t.Context(), wsID, status.Key, "Started")
	if err != nil || got.Name != "Started" || got.Key != status.Key {
		t.Fatalf("rename = %+v, %v, want Started with original key", got, err)
	}
	_, err = statuses.Rename(t.Context(), wsID, status.Key, "Todo")
	requireStatusValidation(t, err, "name")
}

func TestStatusColorsAreNormalized(t *testing.T) {
	t.Parallel()
	statuses, wsID := statusFixture(t)
	created, err := statuses.Create(t.Context(), wsID, service.CreateStatusInput{Name: "QA", Category: "started", Color: "#aabbcc"})
	if err != nil || created.Color != "#AABBCC" {
		t.Fatalf("create color = %q, %v, want #AABBCC", created.Color, err)
	}
	updated, err := statuses.Recolor(t.Context(), wsID, created.Key, "#ddeeff")
	if err != nil || updated.Color != "#DDEEFF" {
		t.Fatalf("recolor = %q, %v, want #DDEEFF", updated.Color, err)
	}
}

func waitForStatusRowLock(t *testing.T, ctx context.Context, pool *pgxpool.Pool, result <-chan error) {
	t.Helper()
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		var waiting bool
		err := pool.QueryRow(ctx, `SELECT EXISTS (
			SELECT 1 FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock' AND query LIKE '%FROM issue_statuses%'
		)`).Scan(&waiting)
		if err != nil {
			t.Fatal(err)
		}
		if waiting {
			return
		}
		select {
		case err := <-result:
			t.Fatalf("operation finished before releasing the row lock: %v", err)
		case <-ctx.Done():
			t.Fatal("operation did not wait for the row lock")
		case <-ticker.C:
		}
	}
}

func TestArchiveAndStatusReferencesSerialize(t *testing.T) {
	t.Parallel()
	for _, archiveFirst := range []bool{false, true} {
		name := "reference first"
		if archiveFirst {
			name = "archive first"
		}
		t.Run(name, func(t *testing.T) {
			pool := testutil.NewDB(t)
			q := db.New(pool)
			wsID := statusWorkspace(t, service.NewWorkspaceService(pool, q, statusClock), q, "status-lock").ID
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			if _, err := pool.Exec(ctx, "CREATE TABLE test_status_references (workspace_id uuid, status_key text)"); err != nil {
				t.Fatal(err)
			}
			locked := make(chan struct{})
			release := make(chan struct{})
			usage := service.StatusUsage{Issues: func(ctx context.Context, tx pgx.Tx, wsID uuid.UUID, key string) (bool, error) {
				if archiveFirst {
					close(locked)
					select {
					case <-release:
					case <-ctx.Done():
						return false, ctx.Err()
					}
				}
				var used bool
				err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM test_status_references WHERE workspace_id = $1 AND status_key = $2)", wsID, key).Scan(&used)
				return used, err
			}}
			statuses := service.NewStatusService(pool, q, statusClock, usage)
			status := createStatus(t, statuses, wsID, "QA")
			archive := func() error { return statuses.Archive(ctx, wsID, status.Key) }
			reference := func() error {
				return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
					if _, err := statuses.LockForUse(ctx, tx, wsID, status.Key); err != nil {
						return err
					}
					if _, err := tx.Exec(ctx, "INSERT INTO test_status_references VALUES ($1, $2)", wsID, status.Key); err != nil {
						return err
					}
					if !archiveFirst {
						close(locked)
						select {
						case <-release:
						case <-ctx.Done():
							return ctx.Err()
						}
					}
					return nil
				})
			}

			first, second, want := reference, archive, service.ErrStatusInUse
			if archiveFirst {
				first, second, want = archive, reference, service.ErrStatusNotFound
			}
			firstResult, secondResult := make(chan error, 1), make(chan error, 1)
			go func() { firstResult <- first() }()
			select {
			case <-locked:
			case err := <-firstResult:
				t.Fatalf("first operation exited before locking status: %v", err)
			case <-ctx.Done():
				t.Fatal("first operation did not acquire lock")
			}
			go func() { secondResult <- second() }()
			waitForStatusRowLock(t, ctx, pool, secondResult)
			close(release)
			if err := <-firstResult; err != nil {
				t.Fatalf("first operation: %v", err)
			}
			if err := <-secondResult; !errors.Is(err, want) {
				t.Fatalf("second operation = %v, want %v", err, want)
			}
		})
	}
}

// Use the historical column list so migration tests can create pre-011 workspaces.
func insertLegacyWorkspace(t *testing.T, pool *pgxpool.Pool, name, slug string) db.Workspace {
	t.Helper()
	var ws db.Workspace
	err := pool.QueryRow(t.Context(), `
		INSERT INTO workspaces (name, slug, issue_prefix) VALUES ($1, $2, 'LEG')
		RETURNING id, created_at`, name, slug).Scan(&ws.ID, &ws.CreatedAt)
	if err != nil {
		t.Fatal(err)
	}
	return ws
}
