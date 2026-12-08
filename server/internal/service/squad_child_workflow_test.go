package service_test

import (
	"errors"
	"testing"

	"baton/server/internal/service"
	"baton/server/pkg/db/pgconv"
)

func TestWorkflowLeaderMovesDirectChildToClosed(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	squad := createTestSquad(t, service.NewSquadService(f.pool, f.q, statusClock), f.ws, f.owner, f.agent, "Workflow squad",
		[]service.SquadMemberInput{{MemberType: "agent", MemberID: f.agent}})
	in := workflowInput("Squad workflow", "in_progress", "blocked")
	for i := range in.Steps {
		if in.Steps[i].StatusKey == "in_progress" {
			in.Steps[i].Handler = service.StepHandler{Type: "squad", ID: &squad.ID}
		}
	}
	wf := f.create(t, in)
	project, err := service.NewProjectService(f.pool, f.q, statusClock, nil).Create(ctx, f.ws, f.owner, service.ProjectInput{Name: new("Workflow project")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.SwitchProjectWorkflow(ctx, f.ws, project.ID, "owner", &wf.ID, nil); err != nil {
		t.Fatal(err)
	}
	parent, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
		Title: new("Parent"), StatusKey: new("in_progress"), ProjectID: new(pgconv.UUID(project.ID)),
	})
	if err != nil {
		t.Fatal(err)
	}
	bundle := f.claimCollaborationRun(t)
	principal, err := f.runs.AuthenticateRunToken(ctx, bundle.RunToken)
	if err != nil || principal.WorkflowStep != "in_progress" || !principal.IsSquadLeader || principal.IssueID != parent.ID {
		t.Fatalf("parent workflow principal = %+v, %v", principal, err)
	}
	leaderCtx := service.WithRunPrincipal(ctx, principal, bundle.RunToken)
	child, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
		Title: new("Child"), StatusKey: new("todo"), ParentID: new(pgconv.UUID(parent.ID)),
	})
	if err != nil {
		t.Fatal(err)
	}
	cancel := service.IssueMoveInput{StatusKey: "cancelled"}
	if moved, err := f.issues.Move(leaderCtx, f.ws, child.Identifier, cancel); err != nil || moved.Issue.StatusKey != "cancelled" {
		t.Fatalf("cancel child while parent is at the run step = %s, %v", moved.Issue.StatusKey, err)
	}
	if _, err := f.issues.Move(ctx, f.ws, child.Identifier, service.IssueMoveInput{StatusKey: "todo"}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.issues.Move(ctx, f.ws, parent.Identifier, service.IssueMoveInput{StatusKey: "blocked"}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.issues.Move(leaderCtx, f.ws, child.Identifier, cancel); !errors.Is(err, service.ErrWorkflowStepMoved) {
		t.Fatalf("cancel child after parent left the run step = %v, want workflow step moved", err)
	}
	if _, err := f.issues.Update(leaderCtx, f.ws, child.Identifier, service.IssueInput{SetAssignee: true}); !errors.Is(err, service.ErrWorkflowStepMoved) {
		t.Fatalf("reassign child after parent left the run step = %v, want workflow step moved", err)
	}
}
