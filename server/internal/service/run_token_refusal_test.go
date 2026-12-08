package service_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"baton/server/internal/service"
)

func TestRunForbiddenErrorMatchesSentinel(t *testing.T) {
	t.Parallel()
	err := service.RunForbidden("run token is bound to issue BAT-1, not BAT-2; target BAT-1 instead")
	if !errors.Is(err, service.ErrRunForbidden) {
		t.Fatalf("errors.Is(err, ErrRunForbidden) = false, want true")
	}
	var target service.RunForbiddenError
	if !errors.As(err, &target) {
		t.Fatalf("errors.As(err, &RunForbiddenError) = false, want true")
	}
	if target.Reason == "" || err.Error() != target.Reason {
		t.Fatalf("err.Error() = %q, target = %+v", err.Error(), target)
	}
}

func TestRunScopeRefusalMessages(t *testing.T) {
	t.Parallel()
	f := newSquadChildrenFixture(t)
	other, err := f.issues.Create(service.WithMemberActor(t.Context(), f.owner), f.ws, f.actor, service.IssueInput{
		Title: new("Unrelated issue"),
	})
	if err != nil {
		t.Fatal(err)
	}
	chatID := uuid.New()
	chatCtx := service.WithRunPrincipal(t.Context(), service.RunPrincipal{
		RunID: uuid.New(), AgentID: f.leader.ID, ChatID: chatID, WorkspaceID: f.ws, Scope: "chat",
		TriggerUserID: f.owner, TriggerUserRole: "owner",
	}, "bat_run_0000000000000000000000000000000000000099")
	workerAgent := service.Actor{Type: "agent", ID: f.review.ID}
	workerCtx := service.WithRunPrincipal(t.Context(), service.RunPrincipal{
		RunID: uuid.New(), AgentID: f.review.ID, IssueID: f.parent.ID, WorkspaceID: f.ws, Scope: "issue",
		TriggerUserID: f.owner, TriggerUserRole: "owner",
	}, "bat_run_0000000000000000000000000000000000000098")
	otherWS := uuid.New()

	cases := []struct {
		name     string
		call     func() error
		mustHave []string
	}{
		{
			name: "chat run denied issue write",
			call: func() error {
				return service.DenyChatRunPrincipal(chatCtx)
			},
			mustHave: []string{chatID.String(), "chat", "Chief of Staff"},
		},
		{
			name: "ordinary chat run denied doc write",
			call: func() error {
				return service.DenyOrdinaryChatRunForDoc(chatCtx)
			},
			mustHave: []string{chatID.String(), "document", "Chief of Staff"},
		},
		{
			name: "comment on another issue names bound issue",
			call: func() error {
				_, err := f.comments.CreateWithRouting(workerCtx, f.ws, other.Identifier, workerAgent, service.CreateCommentInput{Body: "hello"})
				return err
			},
			mustHave: []string{f.parent.Identifier, other.Identifier},
		},
		{
			name: "update another issue text names bound issue",
			call: func() error {
				_, err := f.issues.Update(workerCtx, f.ws, other.Identifier, service.IssueInput{Title: new("New title")})
				return err
			},
			mustHave: []string{f.parent.Identifier, other.Identifier},
		},
		{
			name: "edit description on another issue names bound issue",
			call: func() error {
				_, err := f.issues.EditDescription(workerCtx, f.ws, other.Identifier, service.IssueDescriptionEditInput{
					OldText: "x", NewText: "y",
				})
				return err
			},
			mustHave: []string{f.parent.Identifier, other.Identifier},
		},
		{
			name: "dependency change on another issue names bound issue",
			call: func() error {
				return f.issues.AddDependency(workerCtx, f.ws, other.Identifier, f.parent.Identifier)
			},
			mustHave: []string{f.parent.Identifier, other.Identifier},
		},
		{
			name: "checkpoint on another issue names bound issue",
			call: func() error {
				_, err := f.runs.CreateCheckpoint(workerCtx, f.ws, other.Identifier, service.CreateIssueCheckpointInput{Body: "progress"})
				return err
			},
			mustHave: []string{f.parent.Identifier, other.Identifier},
		},
		{
			name: "create issue with non-own parent names bound issue",
			call: func() error {
				parentUUID := pgtype.UUID{Bytes: other.ID, Valid: true}
				_, err := f.issues.Create(workerCtx, f.ws, workerAgent, service.IssueInput{
					Title:    new("Wrong child"),
					ParentID: &parentUUID,
				})
				return err
			},
			mustHave: []string{f.parent.Identifier, "parent_id"},
		},
		{
			name: "create issue with disallowed assignee names field and allowed fields",
			call: func() error {
				_, err := f.issues.Create(workerCtx, f.ws, workerAgent, service.IssueInput{
					Title:       new("Assigned"),
					SetAssignee: true,
					Assignee:    &workerAgent,
				})
				return err
			},
			mustHave: []string{"assignee", "title", "status_key"},
		},
		{
			name: "non-leader reassigns child issue explains squad leader requirement",
			call: func() error {
				_, err := f.issues.Update(workerCtx, f.ws, f.child.Identifier, service.IssueInput{
					SetAssignee: true,
					Assignee:    &workerAgent,
				})
				return err
			},
			mustHave: []string{"assignee", "squad leader"},
		},
		{
			name: "batch update refused for ordinary run names Chief of Staff",
			call: func() error {
				_, err := f.issues.Batch(workerCtx, f.ws, workerAgent, "", service.BatchIssuesInput{
					IssueIDs: []uuid.UUID{f.parent.ID},
					Action:   "update",
					Priority: new("high"),
				})
				return err
			},
			mustHave: []string{"Chief of Staff", "batch"},
		},
		{
			name: "workspace mismatch names run workspace",
			call: func() error {
				_, err := f.runs.CreateCheckpoint(workerCtx, otherWS, f.parent.Identifier, service.CreateIssueCheckpointInput{Body: "progress"})
				return err
			},
			mustHave: []string{f.ws.String(), "workspace"},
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
			if strings.Contains(msg, otherWS.String()) {
				t.Errorf("err = %q, must not leak foreign workspace ID %s", msg, otherWS)
			}
		})
	}
}
