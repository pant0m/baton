package service_test

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"baton/server/internal/service"
	db "baton/server/pkg/db/generated"
)

func TestIssuesOnWorkflowStepCountDefaultAndExplicitProjects(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	ctx, q := t.Context(), db.New(f.pool)
	projects := service.NewProjectService(f.pool, q, statusClock, nil)
	custom := f.create(t, workflowInput("Delivery", "in_review"))
	defaultID := f.defaultWorkflow(t).ID
	explicit, err := projects.Create(ctx, f.ws, f.owner, service.ProjectInput{Name: new("Explicit")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, "UPDATE projects SET workflow_id=$1 WHERE workspace_id=$2 AND id=$3", custom.ID, f.ws, explicit.ID); err != nil {
		t.Fatal(err)
	}
	fallback, err := projects.Create(ctx, f.ws, f.owner, service.ProjectInput{Name: new("Fallback")})
	if err != nil {
		t.Fatal(err)
	}
	s := service.NewIssueService(f.pool, q, statusClock, f.statuses, nil)
	actor := service.Actor{Type: "member", ID: f.owner}
	for _, projectID := range []pgtype.UUID{{}, {Bytes: fallback.ID, Valid: true}, {Bytes: explicit.ID, Valid: true}} {
		_, err := s.Create(ctx, f.ws, actor, service.IssueInput{Title: new("Issue"), StatusKey: new("in_review"), ProjectID: &projectID})
		if err != nil {
			t.Fatal(err)
		}
	}
	defaultCount, err := q.CountIssuesOnWorkflowStep(ctx, db.CountIssuesOnWorkflowStepParams{WorkspaceID: f.ws, WorkflowID: defaultID, StatusKey: "in_review"})
	if err != nil || defaultCount != 2 {
		t.Errorf("default count = %d, %v", defaultCount, err)
	}
	customCount, err := q.CountIssuesOnWorkflowStep(ctx, db.CountIssuesOnWorkflowStepParams{WorkspaceID: f.ws, WorkflowID: custom.ID, StatusKey: "in_review"})
	if err != nil || customCount != 1 {
		t.Errorf("custom count = %d, %v", customCount, err)
	}
}

func TestExplicitIssuePositionRequiresStatusChange(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	s := service.NewIssueService(f.pool, db.New(f.pool), statusClock, f.statuses, nil)
	actor := service.Actor{Type: "member", ID: f.owner}
	issue, err := s.Create(ctx, f.ws, actor, service.IssueInput{Title: new("Issue")})
	if err != nil {
		t.Fatal(err)
	}

	updated, err := s.Update(ctx, f.ws, issue.Identifier, service.IssueInput{StatusKey: new("in_review"), Position: new(42.5)})
	if err != nil || updated.Position != 42.5 {
		t.Fatalf("position = %v, update error = %v", updated.Position, err)
	}
	_, err = s.Update(ctx, f.ws, issue.Identifier, service.IssueInput{Position: new(17.0)})
	var validation service.ErrValidation
	if !errors.As(err, &validation) || validation.Field != "position" {
		t.Fatalf("standalone position update error = %v", err)
	}
}
