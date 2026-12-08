package service_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"baton/server/internal/service"
	"baton/server/internal/testutil"
	db "baton/server/pkg/db/generated"
)

func createWorkspaceUser(t *testing.T, q *db.Queries, email string) uuid.UUID {
	t.Helper()
	user, err := q.CreateUser(t.Context(), db.CreateUserParams{Email: email, Name: "Workspace creator"})
	if err != nil {
		t.Fatal(err)
	}
	return user.ID
}

func TestCreateWorkspaceMakesCreatorOwner(t *testing.T) {
	t.Parallel()
	pool := testutil.NewDB(t)
	q := db.New(pool)
	workspaces := service.NewWorkspaceService(pool, q, time.Now)
	userID := createWorkspaceUser(t, q, email)

	workspace, err := workspaces.Create(t.Context(), userID, service.CreateWorkspaceInput{
		Name: "  Acme Inc  ", Slug: "acme-inc",
	})
	if err != nil {
		t.Fatal(err)
	}
	if workspace.Name != "Acme Inc" || workspace.Slug != "acme-inc" || workspace.IssuePrefix != "ACM" {
		t.Errorf("workspace = %+v, want Acme Inc, acme-inc and ACM", workspace)
	}
	member, err := q.GetMember(t.Context(), db.GetMemberParams{WorkspaceID: workspace.ID, UserID: userID})
	if err != nil || member.Role != "owner" {
		t.Fatalf("member = %+v, err = %v, want owner", member, err)
	}
}

func TestCreateWorkspaceValidatesName(t *testing.T) {
	t.Parallel()
	pool := testutil.NewDB(t)
	q := db.New(pool)
	workspaces := service.NewWorkspaceService(pool, q, time.Now)
	userID := createWorkspaceUser(t, q, "name@example.com")

	for _, test := range []struct {
		name  string
		input string
	}{
		{name: "empty", input: ""},
		{name: "whitespace only", input: " \t\n"},
		{name: "81 runes", input: strings.Repeat("界", 81)},
		{name: "control character", input: "Work\x1bspace"},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := workspaces.Create(t.Context(), userID, service.CreateWorkspaceInput{Name: test.input, Slug: "acme"})
			var validation service.ErrValidation
			if !errors.As(err, &validation) || validation.Field != "name" {
				t.Errorf("Create() error = %v, want validation on name", err)
			}
		})
	}

	workspace, err := workspaces.Create(t.Context(), userID, service.CreateWorkspaceInput{
		Name: "  " + strings.Repeat("界", 80) + "  ", Slug: "acme",
	})
	if err != nil {
		t.Fatal(err)
	}
	if workspace.Name != strings.Repeat("界", 80) {
		t.Errorf("stored name = %q, want trimmed 80-rune name", workspace.Name)
	}
}

func TestCreateWorkspaceKeepsGivenPrefix(t *testing.T) {
	t.Parallel()
	pool := testutil.NewDB(t)
	q := db.New(pool)
	workspaces := service.NewWorkspaceService(pool, q, time.Now)
	userID := createWorkspaceUser(t, q, email)

	workspace, err := workspaces.Create(t.Context(), userID, service.CreateWorkspaceInput{
		Name: "Acme", Slug: "acme", IssuePrefix: "XY",
	})
	if err != nil || workspace.IssuePrefix != "XY" {
		t.Fatalf("workspace = %+v, err = %v, want prefix XY", workspace, err)
	}
	_, err = workspaces.Create(t.Context(), userID, service.CreateWorkspaceInput{
		Name: "Other", Slug: "other", IssuePrefix: "x!",
	})
	var validation service.ErrValidation
	if !errors.As(err, &validation) || validation.Field != "issue_prefix" {
		t.Errorf("Create() error = %v, want validation on issue_prefix", err)
	}
}

func TestCreateWorkspaceRejectsTakenSlug(t *testing.T) {
	t.Parallel()
	pool := testutil.NewDB(t)
	q := db.New(pool)
	workspaces := service.NewWorkspaceService(pool, q, time.Now)
	userID := createWorkspaceUser(t, q, email)

	input := service.CreateWorkspaceInput{Name: "Acme", Slug: "acme"}
	created, err := workspaces.Create(t.Context(), userID, input)
	if err != nil {
		t.Fatal(err)
	}
	input.Name = "Duplicate"
	_, err = workspaces.Create(t.Context(), userID, input)
	if !errors.Is(err, service.ErrSlugTaken) {
		t.Errorf("duplicate Create() error = %v, want ErrSlugTaken", err)
	}
	rows, err := q.ListWorkspacesForUser(t.Context(), userID)
	if err != nil || len(rows) != 1 || rows[0].ID != created.ID || rows[0].Name != created.Name {
		t.Fatalf("owner's workspaces = %+v, err = %v, want only the original", rows, err)
	}
}

func TestConcurrentCreateWithSameSlug(t *testing.T) {
	t.Parallel()
	pool := testutil.NewDB(t)
	q := db.New(pool)
	workspaces := service.NewWorkspaceService(pool, q, time.Now)
	input := service.CreateWorkspaceInput{Name: "Acme", Slug: "acme"}

	const attempts = 8
	var userIDs [attempts]uuid.UUID
	for i := range userIDs {
		userIDs[i] = createWorkspaceUser(t, q, fmt.Sprintf("creator%d@example.com", i))
	}

	start := make(chan struct{})
	results := make(chan error, attempts)
	for _, userID := range userIDs {
		go func() {
			<-start
			_, err := workspaces.Create(t.Context(), userID, input)
			results <- err
		}()
	}
	close(start)

	var successes, conflicts int
	for range attempts {
		switch err := <-results; {
		case err == nil:
			successes++
		case errors.Is(err, service.ErrSlugTaken):
			conflicts++
		default:
			t.Errorf("Create() error = %v, want nil or ErrSlugTaken", err)
		}
	}
	if successes != 1 || conflicts != 7 {
		t.Errorf("successes = %d, conflicts = %d, want 1 and 7", successes, conflicts)
	}

	var workspaceCount, memberCount int
	err := pool.QueryRow(t.Context(), `
		SELECT (SELECT count(*) FROM workspaces WHERE slug = $1),
		       (SELECT count(*) FROM members WHERE user_id = ANY($2::uuid[]))
	`, input.Slug, userIDs[:]).Scan(&workspaceCount, &memberCount)
	if err != nil || workspaceCount != 1 || memberCount != 1 {
		t.Fatalf("workspace rows = %d, member rows = %d, err = %v, want one of each", workspaceCount, memberCount, err)
	}
}

func TestGetForMemberReturnsErrNotMember(t *testing.T) {
	t.Parallel()
	pool := testutil.NewDB(t)
	q := db.New(pool)
	workspaces := service.NewWorkspaceService(pool, q, time.Now)
	userID := createWorkspaceUser(t, q, "member@example.com")
	otherUserID := createWorkspaceUser(t, q, "other@example.com")
	workspace, err := workspaces.Create(t.Context(), otherUserID, service.CreateWorkspaceInput{Name: "Acme", Slug: "acme"})
	if err != nil {
		t.Fatal(err)
	}

	for _, workspaceID := range []uuid.UUID{uuid.New(), workspace.ID} {
		_, _, err := workspaces.GetForMember(t.Context(), workspaceID, userID)
		if !errors.Is(err, service.ErrNotMember) {
			t.Errorf("GetForMember(%s) error = %v, want ErrNotMember", workspaceID, err)
		}
	}
}

func TestUserCanOwnSeveralWorkspaces(t *testing.T) {
	t.Parallel()
	pool := testutil.NewDB(t)
	q := db.New(pool)
	workspaces := service.NewWorkspaceService(pool, q, time.Now)
	userID := createWorkspaceUser(t, q, email)

	wantIDs := make(map[uuid.UUID]bool)
	for _, slug := range []string{"acme", "other"} {
		workspace, err := workspaces.Create(t.Context(), userID, service.CreateWorkspaceInput{Name: slug, Slug: slug})
		if err != nil {
			t.Fatal(err)
		}
		wantIDs[workspace.ID] = true
	}
	rows, err := q.ListWorkspacesForUser(t.Context(), userID)
	if err != nil || len(rows) != 2 {
		t.Fatalf("owner's workspaces = %+v, err = %v, want two workspaces", rows, err)
	}
	for _, row := range rows {
		if !wantIDs[row.ID] || row.Role != "owner" {
			t.Errorf("unexpected workspace ownership: %+v", row)
		}
		delete(wantIDs, row.ID)
	}
}
