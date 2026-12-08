package service_test

import (
	"testing"

	"github.com/google/uuid"

	"baton/server/internal/service"
)

func TestDeferredBacklogStart(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	comments := service.NewCommentService(f.pool, f.q, statusClock, service.CommentHooks{})
	comments.Runs = f.runs

	createBacklog := func(t *testing.T, assignee service.Actor, blockers ...string) service.Issue {
		t.Helper()
		issue, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
			Title: new("Start later"), StatusKey: new("backlog"), SetAssignee: true, Assignee: &assignee, DependsOn: blockers,
		})
		if err != nil {
			t.Fatal(err)
		}
		return issue
	}
	wantRuns := func(t *testing.T, issue service.Issue, want int) {
		t.Helper()
		if got := len(f.listIssueRuns(t, issue.ID)); got != want {
			t.Fatalf("%s runs = %d, want %d", issue.Identifier, got, want)
		}
	}

	t.Run("move and opt in by comment", func(t *testing.T) {
		issue := createBacklog(t, service.Actor{Type: service.ActorAgent, ID: f.agent})
		moved, err := f.issues.Move(ctx, f.ws, issue.Identifier, service.IssueMoveInput{StatusKey: "todo", DeferStart: true})
		if err != nil || moved.Issue.StatusKey != "todo" || moved.Issue.AssigneeID != issue.AssigneeID || !moved.Issue.StartDeferred {
			t.Fatalf("deferred move = %+v, %v", moved, err)
		}
		wantRuns(t, issue, 0)
		edited, err := f.issues.Update(ctx, f.ws, issue.Identifier, service.IssueInput{Title: new("Updated title"), Revision: &moved.Issue.Revision})
		if err != nil || !edited.StartDeferred {
			t.Fatalf("edit deferred issue = %+v, %v", edited, err)
		}
		note, err := comments.CreateWithRouting(ctx, f.ws, issue.Identifier, f.actor, service.CreateCommentInput{Body: "Context only", IsNote: true})
		if err != nil || !note.Comment.IsNote || note.Comment.Body != "Context only" {
			t.Fatalf("plain note = %+v, %v", note, err)
		}
		wantRuns(t, issue, 0)
		out, err := comments.CreateWithRouting(ctx, f.ws, issue.Identifier, f.actor, service.CreateCommentInput{Body: "Please start"})
		if err != nil || len(out.TriggeredRuns) != 1 || out.TriggeredRuns[0].AgentID != f.agent {
			t.Fatalf("start by comment = %+v, %v", out, err)
		}
		started, err := f.issues.StartDeferred(ctx, f.ws, issue.Identifier)
		if err != nil || started.StartDeferred {
			t.Fatalf("read consumed deferral = %+v, %v", started, err)
		}
		wantRuns(t, issue, 1)
	})

	t.Run("batch move with squad and prerequisite", func(t *testing.T) {
		squads := service.NewSquadService(f.pool, f.q, statusClock)
		squad := createTestSquad(t, squads, f.ws, f.owner, f.agent, "Deferred squad", nil)
		blocker := f.createRunIssue(t, "todo")
		issue := createBacklog(t, service.Actor{Type: service.ActorSquad, ID: squad.ID}, blocker.Identifier)
		batch, err := f.issues.Batch(ctx, f.ws, f.actor, "owner", service.BatchIssuesInput{
			Action: "update", IssueIDs: []uuid.UUID{issue.ID}, StatusKey: new("todo"), DeferStart: true,
		})
		if err != nil || len(batch.UpdatedIDs) != 1 {
			t.Fatalf("batch defer = %+v, %v", batch, err)
		}
		moved, err := f.issues.Get(ctx, f.ws, issue.Identifier)
		if err != nil || !moved.StartDeferred || moved.DependencyStartHeld || moved.StatusKey != "todo" {
			t.Fatalf("deferred issue = %+v, %v", moved, err)
		}
		if _, err := f.issues.Move(ctx, f.ws, blocker.Identifier, service.IssueMoveInput{StatusKey: "done"}); err != nil {
			t.Fatal(err)
		}
		wantRuns(t, issue, 0)
		for range 2 {
			if started, err := f.issues.StartDeferred(ctx, f.ws, issue.Identifier); err != nil || started.StartDeferred {
				t.Fatalf("start squad = %+v, %v", started, err)
			}
		}
		wantRuns(t, issue, 1)
		run := f.listIssueRuns(t, issue.ID)[0]
		if run.SquadID.Bytes != squad.ID || run.AgentID != f.agent {
			t.Fatalf("squad run = %+v", run)
		}
	})

	t.Run("start with a prerequisite still open", func(t *testing.T) {
		blocker := f.createRunIssue(t, "todo")
		issue := createBacklog(t, service.Actor{Type: service.ActorAgent, ID: f.agent}, blocker.Identifier)
		if _, err := f.issues.Update(ctx, f.ws, issue.Identifier, service.IssueInput{StatusKey: new("todo"), DeferStart: true}); err != nil {
			t.Fatal(err)
		}
		started, err := f.issues.StartDeferred(ctx, f.ws, issue.Identifier)
		if err != nil || started.StartDeferred || !started.DependencyStartHeld {
			t.Fatalf("start with prerequisites = %+v, %v", started, err)
		}
		wantRuns(t, issue, 0)
		if _, err := f.issues.Move(ctx, f.ws, blocker.Identifier, service.IssueMoveInput{StatusKey: "done"}); err != nil {
			t.Fatal(err)
		}
		requireDependencyRuns(t, f, issue, 1)
	})
}
