package service_test

import (
	"baton/server/internal/service"
	"baton/server/internal/testutil"
	"errors"
	"github.com/google/uuid"
	"testing"
	"time"
)

func TestPrivateDocPathsAndAgentDeletion(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	owner := service.Actor{Type: service.ActorMember, ID: f.owner}
	ctx := service.WithMemberActor(t.Context(), f.owner)
	docs := service.NewDocService(f.pool, f.q, nil, nil, nil)
	projects := service.NewProjectService(f.pool, f.q, time.Now, nil)
	p, err := projects.Create(ctx, f.ws, f.owner, service.ProjectInput{Name: new("Private"), Visibility: new("private")})
	if err != nil {
		t.Fatal(err)
	}
	d, err := docs.Create(ctx, f.ws, owner, service.CreateDocInput{Title: "Private", ProjectID: &p.ID})
	if err != nil {
		t.Fatal(err)
	}
	c, err := docs.CreateComment(ctx, f.ws, d.ID, owner, service.CreateDocCommentInput{Body: "Root"})
	if err != nil {
		t.Fatal(err)
	}
	outsider := service.Actor{Type: service.ActorMember, ID: createWorkspaceUser(t, f.q, "private-doc-outsider@example.test")}
	testutil.AddWorkspaceMember(t, f.pool, f.ws, outsider.ID, service.RoleMember)
	hidden := service.WithViewer(ctx, outsider.ID, service.RoleOwner)
	issue := f.createRunIssue(t, "backlog")
	deliverables := service.NewIssueDeliverableService(f.pool, f.q, nil, statusClock)
	if _, err := deliverables.Upsert(ctx, f.ws, issue.Identifier, owner, service.UpsertIssueDeliverableInput{Title: "Private file", DocID: &d.ID}); err != nil {
		t.Fatal(err)
	}
	if rows, err := deliverables.List(hidden, f.ws, issue.Identifier); err != nil || len(rows) != 0 {
		t.Fatalf("private deliverable metadata visible: %d, %v", len(rows), err)
	}
	tests := map[string]func() error{
		"read": func() error { _, e := docs.Get(hidden, f.ws, d.ID); return e },
		"update": func() error {
			_, e := docs.Update(hidden, f.ws, d.ID, outsider, service.UpdateDocInput{ExpectedRevision: 99, Content: new("overwrite")})
			return e
		},
		"rollback": func() error {
			_, e := docs.Rollback(hidden, f.ws, d.ID, outsider, service.RollbackDocInput{TargetRevision: 1, ExpectedRevision: 99})
			return e
		},
		"delete":         func() error { return docs.Delete(hidden, f.ws, d.ID, outsider, service.RoleOwner) },
		"delete comment": func() error { return docs.DeleteComment(hidden, f.ws, d.ID, c.ID, outsider, service.RoleOwner) },
		"edit quote": func() error {
			_, e := docs.Edit(hidden, f.ws, d.ID, outsider, service.EditDocInput{Old: "absent", New: "new"})
			return e
		},
		"revision": func() error { _, e := docs.Revision(hidden, f.ws, d.ID, 1); return e },
		"history":  func() error { _, e := docs.ListRevisions(hidden, f.ws, d.ID); return e },
		"comments": func() error { _, e := docs.ListComments(hidden, f.ws, d.ID); return e },
		"comment": func() error {
			_, e := docs.CreateComment(hidden, f.ws, d.ID, outsider, service.CreateDocCommentInput{Body: "Hidden"})
			return e
		},
		"resolve": func() error {
			_, e := docs.UpdateComment(hidden, f.ws, d.ID, c.ID, outsider, service.RoleOwner, service.UpdateDocCommentInput{Resolved: new(true)})
			return e
		},
		"move": func() error { _, e := docs.Move(hidden, f.ws, d.ID, outsider, service.MoveDocInput{}); return e },
		"create": func() error {
			_, e := docs.Create(hidden, f.ws, outsider, service.CreateDocInput{Title: "Invisible", ProjectID: &p.ID})
			return e
		},
	}
	for name, fn := range tests {
		t.Run(name, func(t *testing.T) {
			if err := fn(); !errors.Is(err, service.ErrDocNotFound) {
				t.Errorf("got %v", err)
			}
		})
	}
	agent := service.Actor{Type: service.ActorAgent, ID: uuid.New()}
	run := seedActiveDocRunCtx(t, f.pool, ctx, service.RunPrincipal{WorkspaceID: f.ws, AgentID: agent.ID, TriggerUserID: f.owner, IsChiefOfStaff: true})
	if _, err := docs.Update(run, f.ws, d.ID, agent, service.UpdateDocInput{ExpectedRevision: 1, Archived: new(true)}); err != nil {
		t.Fatal(err)
	}
	if err := docs.Delete(run, f.ws, d.ID, agent, ""); !errors.Is(err, service.ErrRunForbidden) {
		t.Fatalf("agent delete: %v", err)
	}
}
