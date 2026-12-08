package service_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"baton/server/internal/service"
	db "baton/server/pkg/db/generated"
)

func TestPinCleanupRollsBackWithTargetDeletion(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	q := db.New(f.pool)
	pins := service.NewPinService(f.pool, q, statusClock)
	actor := service.Actor{Type: "member", ID: f.owner}
	failure := errors.New("later delete hook failed")
	fail := func(context.Context, pgx.Tx, uuid.UUID, uuid.UUID) error { return failure }
	issues := service.NewIssueService(f.pool, q, statusClock, f.statuses, &service.IssueDeleteHooks{Pins: func(ctx context.Context, tx pgx.Tx, wsID, id uuid.UUID) error {
		if err := pins.OnIssueDeleted(ctx, tx, wsID, id); err != nil {
			return err
		}
		return fail(ctx, tx, wsID, id)
	}})
	projects := service.NewProjectService(f.pool, q, statusClock, []service.ProjectDeletedHook{pins.OnProjectDeleted, fail})
	issue, err := issues.Create(t.Context(), f.ws, actor, service.IssueInput{Title: new("Pinned issue")})
	if err != nil {
		t.Fatal(err)
	}
	project, err := projects.Create(t.Context(), f.ws, f.owner, service.ProjectInput{Name: new("Pinned project")})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		kind   string
		id     uuid.UUID
		remove func() error
	}{
		{"issue", issue.ID, func() error { return issues.Delete(t.Context(), f.ws, issue.ID.String(), actor, "owner") }},
		{"project", project.ID, func() error { return projects.Delete(t.Context(), f.ws, project.ID, f.owner, "owner", nil) }},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			if _, err := pins.Create(t.Context(), f.ws, f.owner, tc.kind, tc.id); err != nil {
				t.Fatal(err)
			}
			if err := tc.remove(); !errors.Is(err, failure) {
				t.Fatalf("delete = %v, want later hook failure", err)
			}
			var exists bool
			if err := f.pool.QueryRow(t.Context(), `SELECT EXISTS (SELECT 1 FROM pins
				WHERE workspace_id=$1 AND user_id=$2 AND item_type=$3 AND item_id=$4)`,
				f.ws, f.owner, tc.kind, tc.id).Scan(&exists); err != nil || !exists {
				t.Fatalf("pin exists after rollback = %t, %v", exists, err)
			}
		})
	}
}
