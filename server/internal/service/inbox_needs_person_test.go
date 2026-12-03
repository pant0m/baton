package service_test

import (
	"slices"
	"testing"

	"baton/server/internal/service"
	"baton/server/internal/testutil"
)

// The inbox holds only what a person has to act on.

func TestAgentMovingIssueToBlockedNeedsThePeopleResponsible(t *testing.T) {
	f := newRunFixture(t)
	inbox := service.NewInboxService(f.pool, f.q, statusClock)
	f.issues.Inbox = inbox
	f.runs.Inbox = inbox
	comments := service.NewCommentService(f.pool, f.q, statusClock, service.CommentHooks{})
	comments.Inbox = inbox

	creator := createWorkspaceUser(t, f.q, "blocked-creator@example.test")
	testutil.AddWorkspaceMember(t, f.pool, f.ws, creator, "member")
	ownerCtx := service.WithMemberActor(t.Context(), f.owner)
	creatorCtx := service.WithMemberActor(t.Context(), creator)
	agent := service.Actor{Type: service.ActorAgent, ID: f.agent}

	issue, err := f.issues.Create(creatorCtx, f.ws, service.Actor{Type: service.ActorMember, ID: creator}, service.IssueInput{
		Title: new("Needs a decision"), Assignee: &agent, SetAssignee: true,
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
	if _, err := comments.Create(runCtx, f.ws, issue.Identifier, agent, service.CreateCommentInput{Body: "I need the production API key to continue."}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.issues.Move(runCtx, f.ws, issue.Identifier, service.IssueMoveInput{StatusKey: "blocked"}); err != nil {
		t.Fatal(err)
	}
	list, err := inbox.List(creatorCtx, f.ws, creator, "inbox", 50)
	if err != nil {
		t.Fatal(err)
	}
	var blocked []service.InboxItemView
	for _, item := range list.Items {
		if item.Kind == "issue_blocked" {
			blocked = append(blocked, item)
		}
	}
	if len(blocked) != 1 || blocked[0].Body != "I need the production API key to continue." || blocked[0].IssueID == nil || *blocked[0].IssueID != issue.ID {
		t.Fatalf("creator inbox = %+v", list.Items)
	}
	if slices.ContainsFunc(list.Items, func(item service.InboxItemView) bool { return item.Kind == "comment_mention" }) {
		t.Fatalf("the agent's comment mentioned nobody but reached the inbox: %+v", list.Items)
	}

	// A person moving an issue to blocked already knows about it.
	other, err := f.issues.Create(creatorCtx, f.ws, service.Actor{Type: service.ActorMember, ID: creator}, service.IssueInput{Title: new("Parked by owner")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.issues.Move(ownerCtx, f.ws, other.Identifier, service.IssueMoveInput{StatusKey: "blocked"}); err != nil {
		t.Fatal(err)
	}
	list, err = inbox.List(creatorCtx, f.ws, creator, "inbox", 50)
	if err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(list.Items, func(item service.InboxItemView) bool { return item.IssueID != nil && *item.IssueID == other.ID }) {
		t.Fatalf("a person's move to blocked reached the inbox: %+v", list.Items)
	}
}

func TestFailedRunReachesInboxOnlyWhenNothingRetriesIt(t *testing.T) {
	f := newRunFixture(t)
	inbox := service.NewInboxService(f.pool, f.q, statusClock)
	f.issues.Inbox = inbox
	f.runs.Inbox = inbox
	ctx := service.WithMemberActor(t.Context(), f.owner)
	agent := service.Actor{Type: service.ActorAgent, ID: f.agent}

	issue, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Flaky work"), Assignee: &agent, SetAssignee: true})
	if err != nil {
		t.Fatal(err)
	}
	failedItems := func() int {
		list, err := inbox.List(ctx, f.ws, f.owner, "inbox", 50)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, item := range list.Items {
			if item.IssueID != nil && *item.IssueID == issue.ID && (item.Kind == "run_failed" || item.Kind == "run_completed") {
				n++
			}
		}
		return n
	}

	first := f.claimCollaborationRun(t)
	out, err := f.runs.FinishRun(ctx, f.ws, f.owner, first.Run.ID, f.finishRequest("failed", "transient"))
	if err != nil {
		t.Fatal(err)
	}
	if out.RetryRunID == nil {
		t.Fatal("a transient failure should queue a retry")
	}
	if n := failedItems(); n != 0 {
		t.Fatalf("a failure with a queued retry reached the inbox %d times", n)
	}

	retry := f.claimCollaborationRun(t)
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, retry.Run.ID, f.finishRequest("failed", "permanent")); err != nil {
		t.Fatal(err)
	}
	if n := failedItems(); n != 1 {
		t.Fatalf("a failure nothing retries reached the inbox %d times, want 1", n)
	}
}
