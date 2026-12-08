package service_test

import (
	"errors"
	"testing"
	"time"

	"baton/server/internal/service"
	"baton/server/pkg/db/pgconv"
)

func TestRunResubmitsRevisedPendingDelivery(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	agent := service.Actor{Type: service.ActorAgent, ID: f.agent}
	owner := pgconv.UUID(f.owner)
	issue, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
		OwnerID: &owner, Title: new("Opening slogan"), StatusKey: new("in_progress"), Assignee: &agent, SetAssignee: true,
	})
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
	now := statusNow
	comments := service.NewCommentService(f.pool, f.q, func() time.Time { return now }, service.CommentHooks{})
	deliver := func(body string) service.Comment {
		t.Helper()
		comment, err := comments.Create(runCtx, f.ws, issue.Identifier, agent, service.CreateCommentInput{Body: body})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.issues.Move(runCtx, f.ws, issue.Identifier, service.IssueMoveInput{StatusKey: "in_review"}); err != nil {
			t.Fatal(err)
		}
		return comment
	}

	first := deliver("新店开张，来喝杯咖啡吧！")
	now = now.Add(time.Second)
	revised := deliver("开业啦，来喝杯咖啡吧！")
	if _, err := f.issues.Move(runCtx, f.ws, issue.Identifier, service.IssueMoveInput{StatusKey: "in_review"}); err != nil {
		t.Fatal(err)
	}
	rounds, err := f.issues.Reviews(ctx, f.ws, issue.Identifier)
	if err != nil || len(rounds) != 2 {
		t.Fatalf("expected two rounds after resubmission and retry, got %+v, %v", rounds, err)
	}
	pending, prior := rounds[0], rounds[1]
	if pending.State != "pending" || pending.RoundNo != 2 || pending.Delivery != revised.Body ||
		pending.SourceCommentID != pgconv.UUID(revised.ID) || pending.SourceRunID != pgconv.UUID(bundle.Run.ID) ||
		pending.ReviewerID != f.owner || pending.ReturnToID != f.agent || pending.BackStatusKey != prior.BackStatusKey {
		t.Fatalf("revised round: %+v", pending)
	}
	if prior.State != "cancelled" || prior.Delivery != first.Body || prior.SourceCommentID != pgconv.UUID(first.ID) {
		t.Fatalf("previous snapshot: %+v", prior)
	}
	if _, err := f.issues.DecideReview(ctx, f.ws, issue.Identifier, service.ReviewDecision{ID: prior.ID, State: "approved"}); !errors.Is(err, service.ErrReviewConflict) {
		t.Fatalf("approval of superseded round: %v", err)
	}
	result, err := f.issues.DecideReview(ctx, f.ws, issue.Identifier, service.ReviewDecision{ID: pending.ID, State: "approved"})
	if err != nil || result.Issue.StatusKey != "done" {
		t.Fatalf("approval of revised round: status=%q, %v", result.Issue.StatusKey, err)
	}
}
