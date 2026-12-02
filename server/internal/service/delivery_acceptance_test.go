package service_test

import (
	"baton/server/internal/service"
	"baton/server/internal/testutil"
	"baton/server/pkg/db/pgconv"
	"strings"
	"testing"
)

func TestProjectlessAgentDeliveryAndReturn(t *testing.T) {
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	agent := service.Actor{Type: "agent", ID: f.agent}
	reviewer := createWorkspaceUser(t, f.q, "delivery-owner@example.test")
	testutil.AddWorkspaceMember(t, f.pool, f.ws, reviewer, "member")
	owner := pgconv.UUID(reviewer)
	issue, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{OwnerID: &owner, Title: new("Delivery"), Assignee: &agent, SetAssignee: true})
	if err != nil {
		t.Fatal(err)
	}
	bundle := f.claimCollaborationRun(t)
	f.startSteerable(t, bundle.Run.ID)
	principal, err := f.runs.AuthenticateRunToken(ctx, bundle.RunToken)
	if err != nil {
		t.Fatal(err)
	}
	runCtx := service.WithRunPrincipal(ctx, principal, bundle.RunToken)
	_, err = f.issues.Move(runCtx, f.ws, issue.Identifier, service.IssueMoveInput{StatusKey: "done"})
	if err == nil || !strings.Contains(err.Error(), "in_review") {
		t.Fatalf("completion error = %v", err)
	}
	comments := service.NewCommentService(f.pool, f.q, statusClock, service.CommentHooks{})
	if _, err = comments.Create(runCtx, f.ws, issue.Identifier, agent, service.CreateCommentInput{Body: "Signed delivery"}); err != nil {
		t.Fatal(err)
	}
	moved, err := f.issues.Move(runCtx, f.ws, issue.Identifier, service.IssueMoveInput{StatusKey: "in_review"})
	if err != nil || moved.Issue.AssigneeID.Bytes != reviewer {
		t.Fatalf("delivery assignee = %v, %v", moved.Issue.AssigneeID, err)
	}
	rounds, err := f.issues.Reviews(ctx, f.ws, issue.Identifier)
	if err != nil || len(rounds) != 1 || rounds[0].SourceRunID.Bytes != bundle.Run.ID || rounds[0].Delivery != "Signed delivery" {
		t.Fatalf("rounds = %+v, %v", rounds, err)
	}
	if _, err = f.issues.Move(ctx, f.ws, issue.Identifier, service.IssueMoveInput{StatusKey: "done"}); err == nil {
		t.Fatal("pending round was bypassed")
	}
	ws := service.NewWorkspaceService(f.pool, f.q, statusClock)
	if err := ws.RemoveMember(ctx, f.ws, f.owner, reviewer); err != nil {
		t.Fatal(err)
	}
	queue, err := f.issues.MyReviews(ctx, f.ws, f.owner)
	if err != nil || len(queue) != 1 || queue[0].ID != rounds[0].ID {
		t.Fatalf("replacement queue = %v, %v", queue, err)
	}
	returned, err := f.issues.DecideReview(ctx, f.ws, issue.Identifier, service.ReviewDecision{ID: rounds[0].ID, State: "returned", Reason: "Fix tests"})
	if err != nil || returned.Issue.AssigneeID.Bytes != f.agent {
		t.Fatalf("return = %+v, %v", returned, err)
	}
}

func TestHumanMovesWithoutDeliveryRound(t *testing.T) {
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	for _, key := range []string{"done", "blocked", "cancelled", "in_review"} {
		issue, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Manual move")})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.issues.Move(ctx, f.ws, issue.Identifier, service.IssueMoveInput{StatusKey: key}); err != nil {
			t.Fatal(key, err)
		}
		rounds, err := f.issues.Reviews(ctx, f.ws, issue.Identifier)
		if err != nil || len(rounds) != 0 {
			t.Fatal(rounds, err)
		}
	}
}

func TestUnownedAutomatedIssueCompletesWithoutReview(t *testing.T) {
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	agent := service.Actor{Type: "agent", ID: f.agent}
	issue, err := f.issues.Create(ctx, f.ws, agent, service.IssueInput{Title: new("Scheduled work")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.issues.Update(ctx, f.ws, issue.Identifier, service.IssueInput{SetAssignee: true, Assignee: &agent}); err != nil {
		t.Fatal(err)
	}
	bundle := f.claimCollaborationRun(t)
	if bundle.Issue.DeliveryStatus != "done" {
		t.Fatal(bundle.Issue.DeliveryStatus)
	}
	f.startSteerable(t, bundle.Run.ID)
	principal, err := f.runs.AuthenticateRunToken(ctx, bundle.RunToken)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.issues.Move(service.WithRunPrincipal(ctx, principal, bundle.RunToken), f.ws, issue.Identifier, service.IssueMoveInput{StatusKey: "done"}); err != nil {
		t.Fatal(err)
	}
	rounds, err := f.issues.Reviews(ctx, f.ws, issue.Identifier)
	if err != nil || len(rounds) != 0 {
		t.Fatal(rounds, err)
	}
}
