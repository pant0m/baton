package service_test

import (
	"context"
	"errors"
	"testing"

	"baton/server/internal/service"
	"baton/server/pkg/db/pgconv"
)

type squadChildrenFixture struct {
	runFixture
	comments                  *service.CommentService
	leaderCtx                 context.Context
	leader                    service.Actor
	backend, frontend, review service.AgentResponse
	parent, child             service.Issue
}

// A squad leader whose run split the parent into sub-issues.
func newSquadChildrenFixture(t *testing.T) squadChildrenFixture {
	t.Helper()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	backend := createSquadAgent(t, f.agents, f.ws, f.owner, "Backend")
	frontend := createSquadAgent(t, f.agents, f.ws, f.owner, "Frontend")
	review := createSquadAgent(t, f.agents, f.ws, f.owner, "Reviewer")
	mode := "leader_dispatch"
	squad, err := service.NewSquadService(f.pool, f.q, statusClock).Create(ctx, f.ws, f.owner, service.SquadInput{
		Name: new("Delivery Squad"), Mode: &mode, LeaderAgentID: &f.agent,
		Members: &[]service.SquadMemberInput{
			{MemberType: "agent", MemberID: f.agent}, {MemberType: "agent", MemberID: backend.ID},
			{MemberType: "agent", MemberID: frontend.ID}, {MemberType: "agent", MemberID: review.ID},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	parent, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
		Title: new("Parent feature"), StatusKey: new("in_progress"), SetAssignee: true, Assignee: &service.Actor{Type: "squad", ID: squad.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	bundle := f.claimCollaborationRun(t)
	if bundle.Run.IssueID != parent.ID || bundle.Run.AgentID != f.agent {
		t.Fatalf("unexpected leader run: %+v", bundle.Run)
	}
	principal, err := f.runs.AuthenticateRunToken(ctx, bundle.RunToken)
	if err != nil {
		t.Fatal(err)
	}
	leaderCtx := service.WithRunPrincipal(ctx, principal, bundle.RunToken)
	leader := service.Actor{Type: "agent", ID: f.agent}
	child, err := f.issues.Create(leaderCtx, f.ws, leader, service.IssueInput{
		Title: new("Backend part"), ParentID: new(pgconv.UUID(parent.ID)), SetAssignee: true, Assignee: &service.Actor{Type: "agent", ID: backend.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	comments := service.NewCommentService(f.pool, f.q, statusClock, service.CommentHooks{})
	comments.Runs = f.runs
	return squadChildrenFixture{runFixture: f, comments: comments, leaderCtx: leaderCtx, leader: leader,
		backend: backend, frontend: frontend, review: review, parent: parent, child: child}
}

func TestParentRunManagesItsSubIssues(t *testing.T) {
	f := newSquadChildrenFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)

	// A comment on the sub-issue reaches its assignee.
	out, err := f.comments.CreateWithRouting(f.leaderCtx, f.ws, f.child.Identifier, f.leader, service.CreateCommentInput{Body: "The run on your part failed twice; please try again."})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.TriggeredRuns) != 1 || out.TriggeredRuns[0].AgentID != f.backend.ID || out.TriggeredRuns[0].IssueID.Bytes != f.child.ID {
		t.Fatalf("comment on sub-issue triggered %+v, want its assignee", out.TriggeredRuns)
	}

	// Reassigning the sub-issue is allowed; finishing it is not.
	if _, err := f.issues.Update(f.leaderCtx, f.ws, f.child.Identifier, service.IssueInput{SetAssignee: true, Assignee: &service.Actor{Type: "agent", ID: f.frontend.ID}}); err != nil {
		t.Fatalf("reassign sub-issue: %v", err)
	}
	if _, err := f.issues.Move(f.leaderCtx, f.ws, f.child.Identifier, service.IssueMoveInput{StatusKey: "done"}); !errors.Is(err, service.ErrRunForbidden) {
		t.Fatalf("finishing a sub-issue from the parent's run = %v, want forbidden", err)
	}

	// Nothing beyond the direct sub-issues.
	grandchild, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Grandchild"), ParentID: new(pgconv.UUID(f.child.ID))})
	if err != nil {
		t.Fatal(err)
	}
	unrelated, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Unrelated"), StatusKey: new("in_progress")})
	if err != nil {
		t.Fatal(err)
	}
	for _, other := range []service.Issue{grandchild, unrelated} {
		if _, err := f.comments.CreateWithRouting(f.leaderCtx, f.ws, other.Identifier, f.leader, service.CreateCommentInput{Body: "hello"}); !errors.Is(err, service.ErrRunForbidden) {
			t.Fatalf("comment on %s = %v, want forbidden", other.Title, err)
		}
		if _, err := f.issues.Move(f.leaderCtx, f.ws, other.Identifier, service.IssueMoveInput{StatusKey: "cancelled"}); !errors.Is(err, service.ErrRunForbidden) {
			t.Fatalf("cancel %s = %v, want forbidden", other.Title, err)
		}
		if _, err := f.issues.Update(f.leaderCtx, f.ws, other.Identifier, service.IssueInput{SetAssignee: true, Assignee: &service.Actor{Type: "agent", ID: f.review.ID}}); !errors.Is(err, service.ErrRunForbidden) {
			t.Fatalf("reassign %s = %v, want forbidden", other.Title, err)
		}
	}
	// A run still cannot reassign its own issue.
	if _, err := f.issues.Update(f.leaderCtx, f.ws, f.parent.Identifier, service.IssueInput{SetAssignee: true, Assignee: &service.Actor{Type: "agent", ID: f.review.ID}}); !errors.Is(err, service.ErrRunForbidden) {
		t.Fatalf("reassign own issue = %v, want forbidden", err)
	}

	// Cancelling the stuck sub-issue is allowed.
	moved, err := f.issues.Move(f.leaderCtx, f.ws, f.child.Identifier, service.IssueMoveInput{StatusKey: "cancelled"})
	if err != nil || moved.Issue.StatusKey != "cancelled" {
		t.Fatalf("cancel sub-issue = %+v, %v", moved.Issue.StatusKey, err)
	}
}

func TestAgentCommentsOnAFinishedIssueStartNoRuns(t *testing.T) {
	f := newSquadChildrenFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	if _, err := f.issues.Move(ctx, f.ws, f.child.Identifier, service.IssueMoveInput{StatusKey: "done"}); err != nil {
		t.Fatal(err)
	}
	out, err := f.comments.CreateWithRouting(f.leaderCtx, f.ws, f.child.Identifier, f.leader, service.CreateCommentInput{
		Body: "Late review request " + mentionRunTarget("agent", f.review.ID),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.TriggeredRuns) != 0 {
		t.Fatalf("an agent comment on a done issue started %+v", out.TriggeredRuns)
	}
	// A person can still restart the work.
	human, err := f.comments.CreateWithRouting(ctx, f.ws, f.child.Identifier, f.actor, service.CreateCommentInput{
		Body: "Please look again " + mentionRunTarget("agent", f.review.ID),
	})
	if err != nil || len(human.TriggeredRuns) != 1 || human.TriggeredRuns[0].AgentID != f.review.ID {
		t.Fatalf("a person's comment on a done issue = %+v, %v", human.TriggeredRuns, err)
	}
}
