package service_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"baton/server/internal/service"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

func TestIssueDeleteHookRollsBack(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	q := db.New(f.pool)
	actor := service.Actor{Type: "member", ID: f.owner}
	hookFailure := errors.New("hook failed")
	var parentID uuid.UUID
	s := service.NewIssueService(f.pool, q, statusClock, f.statuses, &service.IssueDeleteHooks{Runs: []service.IssueDeletedHook{
		func(ctx context.Context, tx pgx.Tx, ws, id uuid.UUID) error {
			if ws != f.ws || id != parentID {
				t.Errorf("hook workspace = %s, issue = %s", ws, id)
			}
			return q.WithTx(tx).DeleteIssue(ctx, db.DeleteIssueParams{WorkspaceID: ws, ID: id})
		},
		func(context.Context, pgx.Tx, uuid.UUID, uuid.UUID) error { return hookFailure },
	}})
	parent, err := s.Create(t.Context(), f.ws, actor, service.IssueInput{Title: new("Parent")})
	if err != nil {
		t.Fatal(err)
	}
	parentID = parent.ID
	child, err := s.Create(t.Context(), f.ws, actor, service.IssueInput{
		Title: new("Child"), ParentID: new(pgconv.UUID(parent.ID)),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(t.Context(), f.ws, parent.Identifier, actor, "member"); !errors.Is(err, hookFailure) {
		t.Fatalf("delete = %v", err)
	}
	got, err := s.Get(t.Context(), f.ws, parent.Identifier)
	if err != nil || got.SubIssueCount != 1 {
		t.Fatalf("parent after rollback = %+v, %v", got, err)
	}
	got, err = s.Get(t.Context(), f.ws, child.Identifier)
	if err != nil || got.ParentID != child.ParentID {
		t.Fatalf("child after rollback = %+v, %v", got, err)
	}
}

func TestIssueUpdateRequiresActor(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	q := db.New(f.pool)
	s := service.NewIssueService(f.pool, q, statusClock, f.statuses, nil)
	issue, err := s.Create(t.Context(), f.ws, service.Actor{Type: "member", ID: f.owner}, service.IssueInput{Title: new("Before")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Update(t.Context(), f.ws, issue.Identifier, service.IssueInput{Title: new("After")}); err == nil {
		t.Error("update without actor succeeded")
	}
	got, err := s.Get(t.Context(), f.ws, issue.Identifier)
	if err != nil || got.Title != "Before" {
		t.Fatalf("issue after unauthenticated update = %+v, %v", got, err)
	}
}
