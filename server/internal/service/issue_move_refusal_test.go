package service_test

import (
	"errors"
	"strings"
	"testing"
	"unicode"

	"github.com/google/uuid"

	"baton/server/internal/service"
	"baton/server/pkg/db/pgconv"
)

func TestIssueMoveRunForbiddenReasons(t *testing.T) {
	t.Parallel()
	f := newSquadChildrenFixture(t)
	memberCtx := service.WithMemberActor(t.Context(), f.owner)
	other, err := f.issues.Create(memberCtx, f.ws, f.actor, service.IssueInput{
		Title: new("Unrelated issue"),
	})
	if err != nil {
		t.Fatal(err)
	}

	workerCtx := service.WithRunPrincipal(t.Context(), service.RunPrincipal{
		RunID: uuid.New(), AgentID: f.review.ID, IssueID: f.parent.ID, WorkspaceID: f.ws, Scope: "issue",
		TriggerUserID: f.owner, TriggerUserRole: "owner",
	}, "bat_run_0000000000000000000000000000000000000081")

	guestCtx := service.WithRunPrincipal(t.Context(), service.RunPrincipal{
		RunID: uuid.New(), AgentID: f.review.ID, IssueID: f.parent.ID, WorkspaceID: f.ws, Scope: "issue",
		IsGuest: true,
	}, "bat_run_0000000000000000000000000000000000000082")

	// Create an extra "done"-category status outside the workflow to exercise Return #4 (done status not in workflow),
	// plus handled in_review (Return #5) and workflow without in_review (Return #5).
	ss := service.NewStatusService(f.pool, f.q, statusClock, service.StatusUsage{})
	shipped, err := ss.Create(memberCtx, f.ws, service.CreateStatusInput{
		Name: "Shipped", Category: "done", Color: "#22c55e",
	})
	if err != nil {
		t.Fatal(err)
	}
	handledFlow := workflowInput("Handled review", "in_progress", "in_review")
	for i := range handledFlow.Steps {
		if handledFlow.Steps[i].StatusKey == "in_review" {
			handledFlow.Steps[i].Handler = service.StepHandler{Type: "member", ID: &f.owner}
		}
	}
	handledWF := f.create(t, handledFlow)
	noReviewWF := f.create(t, workflowInput("No review step", "in_progress"))
	ps := service.NewProjectService(f.pool, f.q, statusClock, nil)

	handledProj, err := ps.Create(memberCtx, f.ws, f.owner, service.ProjectInput{Name: new("Handled project")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.SwitchProjectWorkflow(memberCtx, f.ws, handledProj.ID, "owner", &handledWF.ID, nil); err != nil {
		t.Fatal(err)
	}
	handledIssue, err := f.issues.Create(memberCtx, f.ws, f.actor, service.IssueInput{
		Title: new("Handled issue"), StatusKey: new("in_progress"), ProjectID: new(pgconv.UUID(handledProj.ID)),
	})
	if err != nil {
		t.Fatal(err)
	}
	handledCtx := service.WithRunPrincipal(t.Context(), service.RunPrincipal{
		RunID: uuid.New(), AgentID: f.review.ID, IssueID: handledIssue.ID, WorkspaceID: f.ws, Scope: "issue",
		TriggerUserID: f.owner, TriggerUserRole: "owner",
	}, "bat_run_0000000000000000000000000000000000000083")

	noReviewProj, err := ps.Create(memberCtx, f.ws, f.owner, service.ProjectInput{Name: new("No review project")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.SwitchProjectWorkflow(memberCtx, f.ws, noReviewProj.ID, "owner", &noReviewWF.ID, nil); err != nil {
		t.Fatal(err)
	}
	noReviewIssue, err := f.issues.Create(memberCtx, f.ws, f.actor, service.IssueInput{
		Title: new("No review issue"), StatusKey: new("in_progress"), ProjectID: new(pgconv.UUID(noReviewProj.ID)),
	})
	if err != nil {
		t.Fatal(err)
	}
	noReviewCtx := service.WithRunPrincipal(t.Context(), service.RunPrincipal{
		RunID: uuid.New(), AgentID: f.review.ID, IssueID: noReviewIssue.ID, WorkspaceID: f.ws, Scope: "issue",
		TriggerUserID: f.owner, TriggerUserRole: "owner",
	}, "bat_run_0000000000000000000000000000000000000084")

	commentID := uuid.New()
	cases := []struct {
		name     string
		call     func() error
		mustHave []string
	}{
		{
			name: "guest run moving issue",
			call: func() error {
				_, err := f.issues.Move(guestCtx, f.ws, f.parent.Identifier, service.IssueMoveInput{StatusKey: "in_progress"})
				return err
			},
			mustHave: []string{"guest"},
		},
		{
			name: "run moving issue with defer_start",
			call: func() error {
				_, err := f.issues.Move(workerCtx, f.ws, f.parent.Identifier, service.IssueMoveInput{StatusKey: "in_progress", DeferStart: true})
				return err
			},
			mustHave: []string{"defer_start"},
		},
		{
			name: "run moving another unrelated issue",
			call: func() error {
				_, err := f.issues.Move(workerCtx, f.ws, other.Identifier, service.IssueMoveInput{StatusKey: "in_progress"})
				return err
			},
			mustHave: []string{f.parent.Identifier, other.Identifier, "target " + f.parent.Identifier},
		},
		{
			name: "non-leader run moving direct sub-issue",
			call: func() error {
				_, err := f.issues.Move(workerCtx, f.ws, f.child.Identifier, service.IssueMoveInput{StatusKey: "cancelled"})
				return err
			},
			mustHave: []string{f.parent.Identifier, f.child.Identifier, "squad leader", "sub-issue"},
		},
		{
			name: "squad leader passing review comment on sub-issue",
			call: func() error {
				_, err := f.issues.Move(f.leaderCtx, f.ws, f.child.Identifier, service.IssueMoveInput{
					StatusKey: "cancelled", Delivery: service.ReviewDelivery{CommentID: &commentID},
				})
				return err
			},
			mustHave: []string{f.parent.Identifier, f.child.Identifier, "closed", "cancelled"},
		},
		{
			name: "squad leader moving sub-issue to non-closed status",
			call: func() error {
				_, err := f.issues.Move(f.leaderCtx, f.ws, f.child.Identifier, service.IssueMoveInput{StatusKey: "done"})
				return err
			},
			mustHave: []string{f.parent.Identifier, f.child.Identifier, `"done"`, "closed", "baton issue status " + f.child.Identifier + " cancelled"},
		},
		{
			name: "top-level issue done status not in workflow",
			call: func() error {
				_, err := f.issues.Move(handledCtx, f.ws, handledIssue.Identifier, service.IssueMoveInput{StatusKey: shipped.Key})
				return err
			},
			mustHave: []string{handledIssue.Identifier, `"` + shipped.Key + `"`, "in_review", "baton issue status " + handledIssue.Identifier + " in_review"},
		},
		{
			name: "top-level issue done in workflow with handled in_review",
			call: func() error {
				_, err := f.issues.Move(handledCtx, f.ws, handledIssue.Identifier, service.IssueMoveInput{StatusKey: "done"})
				return err
			},
			mustHave: []string{handledIssue.Identifier, `"done"`, "in_review", "baton issue status " + handledIssue.Identifier + " in_review"},
		},
		{
			name: "top-level issue done in workflow without in_review step",
			call: func() error {
				_, err := f.issues.Move(noReviewCtx, f.ws, noReviewIssue.Identifier, service.IssueMoveInput{StatusKey: "done"})
				return err
			},
			mustHave: []string{noReviewIssue.Identifier, `"done"`, "in_review"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.call()
			if !errors.Is(err, service.ErrRunForbidden) {
				t.Fatalf("err = %v, want errors.Is(_, ErrRunForbidden)", err)
			}
			msg := err.Error()
			if msg == "forbidden" {
				t.Fatalf("got bare %q, want actionable reason", msg)
			}
			for _, want := range tc.mustHave {
				if !strings.Contains(msg, want) {
					t.Errorf("err = %q, missing %q", msg, want)
				}
			}
		})
	}
}

func TestDeliveryRequiredErrorIsEnglishAndExplainsReviewSteps(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	parent, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
		Title: new("Human parent"), SetAssignee: true, Assignee: &f.actor,
	})
	if err != nil {
		t.Fatal(err)
	}
	agent := service.Actor{Type: "agent", ID: f.agent}
	child, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
		Title: new("Child needing review"), ParentID: new(pgconv.UUID(parent.ID)), SetAssignee: true, Assignee: &agent,
	})
	if err != nil {
		t.Fatal(err)
	}
	b := f.claimCollaborationRun(t)
	principal, err := f.runs.AuthenticateRunToken(ctx, b.RunToken)
	if err != nil {
		t.Fatal(err)
	}
	rc := service.WithRunPrincipal(ctx, principal, b.RunToken)

	_, err = f.issues.Move(rc, f.ws, child.Identifier, service.IssueMoveInput{StatusKey: "done"})
	if !errors.Is(err, service.ErrDeliveryRequired) {
		t.Fatalf("err = %v, want ErrDeliveryRequired", err)
	}
	msg := err.Error()
	for _, r := range msg {
		if unicode.Is(unicode.Han, r) {
			t.Fatalf("ErrDeliveryRequired contains Han character in %q; must be English", msg)
		}
	}
	for _, want := range []string{
		child.Identifier + " cannot be moved to \"done\" yet",
		"a member must review the delivery first",
		"comment",
		"baton issue status " + child.Identifier + " in_review --review-comment <comment-id>",
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("ErrDeliveryRequired = %q, missing %q", msg, want)
		}
	}
}
