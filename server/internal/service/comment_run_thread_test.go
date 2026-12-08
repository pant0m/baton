package service_test

import (
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"baton/server/internal/service"
	"baton/server/pkg/db/pgconv"
)

func TestCommentRunRepliesUseTriggerThread(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	comments := service.NewCommentService(f.pool, f.q, statusClock, service.CommentHooks{})
	comments.Runs = f.runs
	issue := f.createRunIssue(t, "todo")
	root, err := comments.Create(ctx, f.ws, issue.Identifier, f.actor, service.CreateCommentInput{Body: "/note Original discussion"})
	if err != nil {
		t.Fatal(err)
	}
	trigger, err := comments.CreateWithRouting(ctx, f.ws, issue.Identifier, f.actor, service.CreateCommentInput{
		Body: "[Runner](mention://agent/" + f.agent.String() + ") Please review\nSecond line", ReplyToID: &root.ID,
	})
	if err != nil || len(trigger.TriggeredRuns) != 1 {
		t.Fatalf("trigger comment = %+v, %v", trigger, err)
	}
	bundle := f.mustClaim(t, trigger.TriggeredRuns[0].ID)
	principal, err := f.runs.AuthenticateRunToken(ctx, bundle.RunToken)
	if err != nil {
		t.Fatal(err)
	}
	runCtx := service.WithRunPrincipal(ctx, principal, bundle.RunToken)
	agent := service.Actor{Type: service.ActorAgent, ID: f.agent}
	for _, tt := range []struct {
		name string
		in   service.CreateCommentInput
		want pgtype.UUID
	}{
		{"default", service.CreateCommentInput{Body: "Review complete"}, pgconv.UUID(trigger.Comment.ID)},
		{"explicit reply", service.CreateCommentInput{Body: "Original context", ReplyToID: &root.ID}, pgconv.UUID(root.ID)},
		{"top level", service.CreateCommentInput{Body: "Independent update", TopLevel: true}, pgtype.UUID{}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := comments.Create(runCtx, f.ws, issue.Identifier, agent, tt.in)
			if err != nil || got.ReplyToID != tt.want || got.RootID.Valid != tt.want.Valid || tt.want.Valid && got.RootID.Bytes != root.ID ||
				got.SourceRunID.Bytes != bundle.Run.ID || got.AuthorID != f.agent {
				t.Fatalf("agent comment = %+v, %v", got, err)
			}
		})
	}

	if _, err := f.runs.CancelRun(ctx, f.ws, bundle.Run.ID); err != nil {
		t.Fatal(err)
	}
	assignment := f.mustClaim(t, f.seedRun(t, issue.ID))
	assignmentPrincipal, err := f.runs.AuthenticateRunToken(ctx, assignment.RunToken)
	if err != nil {
		t.Fatal(err)
	}
	assignmentCtx := service.WithRunPrincipal(ctx, assignmentPrincipal, assignment.RunToken)
	got, err := comments.Create(assignmentCtx, f.ws, issue.Identifier, agent, service.CreateCommentInput{Body: "Assignment progress"})
	if err != nil || got.ReplyToID.Valid || got.RootID.Valid {
		t.Fatalf("assignment comment = %+v, %v", got, err)
	}
}
