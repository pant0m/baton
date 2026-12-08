package service_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"baton/server/internal/service"
	"baton/server/pkg/db/pgconv"
	"baton/server/pkg/protocol"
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
	t.Parallel()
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
	t.Parallel()
	f := newSquadChildrenFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	for _, status := range []string{"done", "cancelled"} {
		child, err := f.issues.Create(f.leaderCtx, f.ws, f.leader, service.IssueInput{
			Title: new("Part " + status), ParentID: new(pgconv.UUID(f.parent.ID)), SetAssignee: true, Assignee: &service.Actor{Type: "agent", ID: f.backend.ID},
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.issues.Move(ctx, f.ws, child.Identifier, service.IssueMoveInput{StatusKey: status}); err != nil {
			t.Fatal(err)
		}
		// The reviewer's late comment, then the leader's mention, plain comment and reply.
		review, err := f.comments.CreateWithRouting(ctx, f.ws, child.Identifier, service.Actor{Type: "agent", ID: f.review.ID}, service.CreateCommentInput{
			Body: "Found one more thing " + mentionRunTarget("agent", f.backend.ID),
		})
		if err != nil || len(review.TriggeredRuns) != 0 {
			t.Fatalf("%s: reviewer comment started %+v, %v", status, review.TriggeredRuns, err)
		}
		for name, in := range map[string]service.CreateCommentInput{
			"mention": {Body: "Late review request " + mentionRunTarget("agent", f.review.ID)},
			"plain":   {Body: "Anything left?"},
			"reply":   {Body: "Thanks, noted.", ReplyToID: &review.Comment.ID},
		} {
			out, err := f.comments.CreateWithRouting(f.leaderCtx, f.ws, child.Identifier, f.leader, in)
			if err != nil {
				t.Fatalf("%s %s: %v", status, name, err)
			}
			if len(out.TriggeredRuns) != 0 {
				t.Fatalf("%s: an agent's %s comment started %+v", status, name, out.TriggeredRuns)
			}
		}
		// A person can still restart the work.
		human, err := f.comments.CreateWithRouting(ctx, f.ws, child.Identifier, f.actor, service.CreateCommentInput{
			Body: "Please look again " + mentionRunTarget("agent", f.review.ID),
		})
		if err != nil || len(human.TriggeredRuns) != 1 || human.TriggeredRuns[0].AgentID != f.review.ID {
			t.Fatalf("%s: a person's comment = %+v, %v", status, human.TriggeredRuns, err)
		}
	}
}

func TestParentRunManagesOnlyWhatItMay(t *testing.T) {
	t.Parallel()
	f := newSquadChildrenFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	principal, _ := service.RunPrincipalFrom(f.leaderCtx)
	token := "bat_run_test"
	asRun := func(p service.RunPrincipal) context.Context { return service.WithRunPrincipal(ctx, p, token) }
	reassign := service.IssueInput{SetAssignee: true, Assignee: &service.Actor{Type: "agent", ID: f.frontend.ID}}

	// Reassigning starts the new assignee on the sub-issue.
	if _, err := f.issues.Update(f.leaderCtx, f.ws, f.child.Identifier, reassign); err != nil {
		t.Fatalf("reassign sub-issue: %v", err)
	}
	var queued int
	if err := f.pool.QueryRow(ctx, "SELECT count(*) FROM runs WHERE workspace_id=$1 AND issue_id=$2 AND agent_id=$3 AND status='queued'", f.ws, f.child.ID, f.frontend.ID).Scan(&queued); err != nil || queued != 1 {
		t.Fatalf("queued runs for the new assignee = %d, %v", queued, err)
	}

	// No other field and no other status, even on its own sub-issue.
	for name, in := range map[string]service.IssueInput{
		"title":              {Title: new("Renamed")},
		"assignee and title": {Title: new("Renamed"), SetAssignee: true, Assignee: &service.Actor{Type: "agent", ID: f.backend.ID}},
		"status by update":   {StatusKey: new("cancelled")},
	} {
		if _, err := f.issues.Update(f.leaderCtx, f.ws, f.child.Identifier, in); !errors.Is(err, service.ErrRunForbidden) {
			t.Fatalf("update %s of sub-issue = %v, want forbidden", name, err)
		}
	}
	for _, status := range []string{"done", "in_progress", "in_review", "blocked", "todo"} {
		if _, err := f.issues.Move(f.leaderCtx, f.ws, f.child.Identifier, service.IssueMoveInput{StatusKey: status}); !errors.Is(err, service.ErrRunForbidden) {
			t.Fatalf("move sub-issue to %s = %v, want forbidden", status, err)
		}
	}

	// Guest and chat-scoped runs get nothing new.
	guest := principal
	guest.IsGuest = true
	chat := principal
	chat.Scope, chat.IssueID = "chat", uuid.Nil
	for name, runCtx := range map[string]context.Context{"guest": asRun(guest), "chat": asRun(chat)} {
		if _, err := f.comments.CreateWithRouting(runCtx, f.ws, f.child.Identifier, f.leader, service.CreateCommentInput{Body: "hello"}); !errors.Is(err, service.ErrRunForbidden) {
			t.Fatalf("%s run comment on sub-issue = %v, want forbidden", name, err)
		}
		if _, err := f.issues.Move(runCtx, f.ws, f.child.Identifier, service.IssueMoveInput{StatusKey: "cancelled"}); err == nil {
			t.Fatalf("%s run cancelled a sub-issue", name)
		}
		if _, err := f.issues.Update(runCtx, f.ws, f.child.Identifier, reassign); !errors.Is(err, service.ErrRunForbidden) {
			t.Fatalf("%s run reassign of sub-issue = %v, want forbidden", name, err)
		}
	}

	// A run on one sub-issue cannot manage a sibling or the parent.
	sibling, err := f.issues.Create(f.leaderCtx, f.ws, f.leader, service.IssueInput{
		Title: new("Frontend part"), ParentID: new(pgconv.UUID(f.parent.ID)), SetAssignee: true, Assignee: &service.Actor{Type: "agent", ID: f.frontend.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	childRun := principal
	childRun.IssueID, childRun.AgentID, childRun.IsSquadLeader = f.child.ID, f.backend.ID, false
	childCtx := asRun(childRun)
	backend := service.Actor{Type: "agent", ID: f.backend.ID}
	for _, other := range []service.Issue{sibling, f.parent} {
		if _, err := f.comments.CreateWithRouting(childCtx, f.ws, other.Identifier, backend, service.CreateCommentInput{Body: "hello"}); !errors.Is(err, service.ErrRunForbidden) {
			t.Fatalf("sub-issue run comment on %s = %v, want forbidden", other.Title, err)
		}
		if _, err := f.issues.Move(childCtx, f.ws, other.Identifier, service.IssueMoveInput{StatusKey: "cancelled"}); !errors.Is(err, service.ErrRunForbidden) {
			t.Fatalf("sub-issue run cancel of %s = %v, want forbidden", other.Title, err)
		}
		if _, err := f.issues.Update(childCtx, f.ws, other.Identifier, reassign); !errors.Is(err, service.ErrRunForbidden) {
			t.Fatalf("sub-issue run reassign of %s = %v, want forbidden", other.Title, err)
		}
	}
}

func TestCancellingTheLastSubIssueWakesTheParent(t *testing.T) {
	t.Parallel()
	f := newSquadChildrenFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	principal, _ := service.RunPrincipalFrom(f.leaderCtx)
	finish := protocol.FinishRunRequest{RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation, Outcome: "completed"}
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, principal.RunID, finish); err != nil {
		t.Fatal(err)
	}
	// As observed: the sub-issue's own run failed and nobody picks it up again.
	if _, err := f.pool.Exec(ctx, "UPDATE runs SET status='failed', finished_at=created_at WHERE workspace_id=$1 AND issue_id=$2", f.ws, f.child.ID); err != nil {
		t.Fatal(err)
	}
	// The parent is held while its sub-issue is open; a person starts the leader again.
	if next, err := f.runs.Claim(ctx, f.ws, f.owner, f.claim); err != nil || next != nil {
		t.Fatalf("claim while the sub-issue is open = %+v, %v", next, err)
	}
	if _, err := f.comments.CreateWithRouting(ctx, f.ws, f.parent.Identifier, f.actor, service.CreateCommentInput{
		Body: "The backend part is stuck " + mentionRunTarget("agent", f.agent),
	}); err != nil {
		t.Fatal(err)
	}
	bundle := f.claimCollaborationRun(t)
	if bundle.Run.IssueID != f.parent.ID || bundle.Run.AgentID != f.agent {
		t.Fatalf("unexpected leader run: %+v", bundle.Run)
	}
	again, err := f.runs.AuthenticateRunToken(ctx, bundle.RunToken)
	if err != nil {
		t.Fatal(err)
	}
	leaderCtx := service.WithRunPrincipal(ctx, again, bundle.RunToken)
	if _, err := f.issues.Move(leaderCtx, f.ws, f.child.Identifier, service.IssueMoveInput{StatusKey: "cancelled"}); err != nil {
		t.Fatalf("cancel the last sub-issue: %v", err)
	}
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, bundle.Run.ID, finish); err != nil {
		t.Fatal(err)
	}
	synthesis, err := f.runs.Claim(ctx, f.ws, f.owner, f.claim)
	if err != nil || synthesis == nil || synthesis.Run.IssueID != f.parent.ID || synthesis.Run.TriggerKind != "children_completed" {
		t.Fatalf("parent synthesis after cancelling the last sub-issue = %+v, %v", synthesis, err)
	}
}
