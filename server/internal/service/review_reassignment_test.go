package service_test

import (
	"baton/server/internal/service"
	"baton/server/internal/testutil"
	"slices"
	"testing"
)

func TestReassignedCreatorGetsCompletion(t *testing.T) {
	f := newRunFixture(t)
	inbox := service.NewInboxService(f.pool, f.q, statusClock)
	f.issues.Inbox = inbox
	f.runs.Inbox = inbox
	comments := service.NewCommentService(f.pool, f.q, statusClock, service.CommentHooks{})
	comments.Inbox = inbox

	creator := createWorkspaceUser(t, f.q, "squad-creator@example.test")
	testutil.AddWorkspaceMember(t, f.pool, f.ws, creator, "member")
	colleague := createWorkspaceUser(t, f.q, "squad-colleague@example.test")
	testutil.AddWorkspaceMember(t, f.pool, f.ws, colleague, "member")

	ownerCtx := service.WithMemberActor(t.Context(), f.owner)
	creatorCtx := service.WithMemberActor(t.Context(), creator)

	agent := service.Actor{Type: service.ActorAgent, ID: f.agent}

	issue, err := f.issues.Create(creatorCtx, f.ws, service.Actor{Type: service.ActorMember, ID: creator}, service.IssueInput{
		Title:       new("Squad delivery inbox dedup"),
		Assignee:    &agent,
		SetAssignee: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	bundle := f.claimCollaborationRun(t)
	f.startSteerable(t, bundle.Run.ID)
	principal, err := f.runs.AuthenticateRunToken(ownerCtx, bundle.RunToken)
	if err != nil {
		t.Fatal(err)
	}
	runCtx := service.WithRunPrincipal(ownerCtx, principal, bundle.RunToken)
	delivery, err := comments.Create(runCtx, f.ws, issue.Identifier, agent, service.CreateCommentInput{
		Body: "Delivered",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.issues.Move(runCtx, f.ws, issue.Identifier, service.IssueMoveInput{StatusKey: "in_review", Delivery: service.ReviewDelivery{CommentID: &delivery.Comment.ID}}); err != nil {
		t.Fatal(err)
	}

	rounds, err := f.issues.Reviews(ownerCtx, f.ws, issue.Identifier)
	if err != nil || len(rounds) != 1 || rounds[0].ReviewerID != creator {
		t.Fatalf("initial review: %+v %v", rounds, err)
	}
	if err = f.issues.ReassignReview(ownerCtx, f.ws, issue.Identifier, rounds[0].ID, colleague, service.RoleOwner); err != nil {
		t.Fatal(err)
	}
	rounds, err = f.issues.Reviews(ownerCtx, f.ws, issue.Identifier)
	if err != nil || len(rounds) != 1 || rounds[0].ReviewerID != colleague {
		t.Fatalf("reassigned review: %+v %v", rounds, err)
	}
	if _, err = f.runs.FinishRun(ownerCtx, f.ws, f.owner, bundle.Run.ID, f.finishRequest("completed", "")); err != nil {
		t.Fatal(err)
	}

	creatorInbox, err := inbox.List(creatorCtx, f.ws, creator, "inbox", 50)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(creatorInbox.Items, func(item service.InboxItemView) bool { return item.Kind == "run_completed" }) {
		t.Fatal("creator received no completion after reassigning the review")
	}
	if slices.ContainsFunc(creatorInbox.Items, func(item service.InboxItemView) bool { return item.Kind == "review_requested" }) {
		t.Fatal("former reviewer still sees action request")
	}
}
