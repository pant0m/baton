package service_test

import (
	"testing"

	"baton/server/internal/service"
)

func TestLeaderReplyOnReassignedChildReachesCurrentAgent(t *testing.T) {
	t.Parallel()
	f := newSquadChildrenFixture(t)
	previous := service.Actor{Type: "agent", ID: f.backend.ID}
	comment, err := f.comments.Create(t.Context(), f.ws, f.child.Identifier, previous, service.CreateCommentInput{Body: "Initial progress"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.issues.Update(f.leaderCtx, f.ws, f.child.Identifier, service.IssueInput{
		SetAssignee: true, Assignee: &service.Actor{Type: "agent", ID: f.frontend.ID},
	}); err != nil {
		t.Fatal(err)
	}
	result, err := f.comments.CreateWithRouting(f.leaderCtx, f.ws, f.child.Identifier, f.leader, service.CreateCommentInput{
		Body: "Please continue from here", ReplyToID: &comment.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.TriggeredRuns) != 1 || result.TriggeredRuns[0].AgentID != f.frontend.ID {
		t.Fatalf("reply triggered %+v, want only current assignee %s", result.TriggeredRuns, f.frontend.ID)
	}
}
