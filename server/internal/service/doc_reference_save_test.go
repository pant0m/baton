package service_test

import (
	"baton/server/internal/service"
	"baton/server/internal/testutil"
	"errors"
	"fmt"
	"github.com/google/uuid"
	"strings"
	"testing"
)

func TestSaveWithStaleDocumentReference(t *testing.T) {
	f := newRunFixture(t)
	owner := service.Actor{Type: service.ActorMember, ID: f.owner}
	ctx := service.WithMemberActor(t.Context(), f.owner)
	docs := service.NewDocService(f.pool, f.q, nil, nil, nil)
	b, err := docs.Create(ctx, f.ws, owner, service.CreateDocInput{Title: "Target"})
	if err != nil {
		t.Fatal(err)
	}
	link := "[snapshot](mention://doc/" + b.ID.String() + ")"
	a, err := docs.Create(ctx, f.ws, owner, service.CreateDocInput{Title: "Source", Content: link + "\n\nfirst"})
	if err != nil {
		t.Fatal(err)
	}
	if err = docs.Delete(ctx, f.ws, b.ID, owner); err != nil {
		t.Fatal(err)
	}
	a, err = docs.Edit(ctx, f.ws, a.ID, owner, service.EditDocInput{Old: "first", New: "second"})
	if err != nil {
		t.Fatal(err)
	}
	a, err = docs.Update(ctx, f.ws, a.ID, owner, service.UpdateDocInput{ExpectedRevision: a.Revision, Title: new("New title"), Content: &a.Content})
	if err != nil {
		t.Fatal(err)
	}
	snap, err := docs.CollabSnapshot(ctx, f.ws, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	a, err = docs.SaveLive(ctx, f.ws, a.ID, owner, service.LiveSave{Revision: a.Revision, Epoch: snap.Epoch, Content: a.Content + "!", State: []byte{1}, Contributors: []service.Actor{owner}, Writers: []service.WriterRange{{Start: len(a.Content), End: len(a.Content) + 1, Actor: owner}}})
	if err != nil {
		t.Fatal(err)
	}
	a, err = docs.Rollback(ctx, f.ws, a.ID, owner, service.RollbackDocInput{ExpectedRevision: a.Revision, TargetRevision: 1})
	if err != nil {
		t.Fatal(err)
	}
	for _, content := range []string{a.Content + "\n\n" + link} {
		_, err = docs.Update(ctx, f.ws, a.ID, owner, service.UpdateDocInput{ExpectedRevision: a.Revision, Content: &content})
		if !errors.As(err, new(service.ErrValidation)) {
			t.Errorf("new occurrence: %v", err)
		}
	}
	a, err = docs.Update(ctx, f.ws, a.ID, owner, service.UpdateDocInput{ExpectedRevision: a.Revision, Content: new("removed")})
	if err != nil {
		t.Fatal(err)
	}
	_, err = docs.Rollback(ctx, f.ws, a.ID, owner, service.RollbackDocInput{ExpectedRevision: a.Revision, TargetRevision: 1})
	if !errors.As(err, new(service.ErrValidation)) {
		t.Errorf("restore: %v", err)
	}
}

func TestDocumentReferenceVisibilityOnSave(t *testing.T) {
	f := newRunFixture(t)
	owner := service.Actor{Type: service.ActorMember, ID: f.owner}
	ctx := service.WithMemberActor(t.Context(), f.owner)
	docs := service.NewDocService(f.pool, f.q, nil, nil, nil)
	projects := service.NewProjectService(f.pool, f.q, statusClock, nil)
	p, err := projects.Create(ctx, f.ws, f.owner, service.ProjectInput{Name: new("Private"), Visibility: new("private")})
	if err != nil {
		t.Fatal(err)
	}
	target, err := docs.Create(ctx, f.ws, owner, service.CreateDocInput{Title: "Unshared title", ProjectID: &p.ID})
	if err != nil {
		t.Fatal(err)
	}
	link := "[reference](mention://doc/" + target.ID.String() + ")"
	a, err := docs.Create(ctx, f.ws, owner, service.CreateDocInput{Title: "Source", Content: link})
	if err != nil {
		t.Fatal(err)
	}
	actor := service.Actor{Type: service.ActorMember, ID: createWorkspaceUser(t, f.q, "doc-ref-writer@example.test")}
	testutil.AddWorkspaceMember(t, f.pool, f.ws, actor.ID, service.RoleMember)
	viewer := service.WithViewer(service.WithMemberActor(t.Context(), actor.ID), actor.ID, service.RoleMember)
	saved, err := docs.Update(viewer, f.ws, a.ID, actor, service.UpdateDocInput{ExpectedRevision: a.Revision, Content: new(link + "\n\nedit")})
	if err != nil {
		t.Fatal(err)
	}
	if saved.Content != service.NeutralDocMentions(link)+"\n\nedit" {
		t.Errorf("unexpected resolution: %q", saved.Content)
	}
	_, err = docs.Get(viewer, f.ws, target.ID)
	if !errors.Is(err, service.ErrDocNotFound) {
		t.Errorf("visibility: %v", err)
	}
	for _, kind := range []string{"doc", "project", "issue", "workflow", "squad", "member", "agent"} {
		t.Run(kind, func(t *testing.T) {
			id := uuid.New()
			if kind == "doc" {
				id = target.ID
			}
			if kind == "project" {
				id = p.ID
			}
			_, err := docs.Update(viewer, f.ws, a.ID, actor, service.UpdateDocInput{ExpectedRevision: saved.Revision, Content: new(saved.Content + "\n\n" + fmt.Sprintf("[new](mention://%s/%s)", kind, id))})
			if !errors.As(err, new(service.ErrValidation)) {
				t.Errorf("new %s: %v", kind, err)
			}
		})
	}
}
func TestPreserveLegacyBodyReferencesOfEveryKind(t *testing.T) {
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	docs := service.NewDocService(f.pool, f.q, nil, nil, nil)
	var links []string
	for _, kind := range []string{"doc", "issue", "project", "workflow", "member", "agent", "squad"} {
		links = append(links, fmt.Sprintf("[%s](mention://%s/%s)", kind, kind, uuid.New()))
	}
	body := strings.Join(links, " ")
	d, err := docs.Create(ctx, f.ws, f.actor, service.CreateDocInput{Title: "Historical references", Content: "initial"})
	if err != nil {
		t.Fatal(err)
	}
	// Seed a historical body whose targets have all since disappeared.
	if _, err = f.pool.Exec(ctx, "UPDATE docs SET content=$1 WHERE workspace_id=$2 AND id=$3", body, f.ws, d.ID); err != nil {
		t.Fatal(err)
	}
	d, err = docs.Update(ctx, f.ws, d.ID, f.actor, service.UpdateDocInput{ExpectedRevision: d.Revision, Content: new(body + "\n\nunrelated")})
	if err != nil {
		t.Fatal(err)
	}
	for _, link := range links {
		_, err = docs.Update(ctx, f.ws, d.ID, f.actor, service.UpdateDocInput{ExpectedRevision: d.Revision, Content: new(d.Content + "\n\n" + link)})
		if !errors.As(err, new(service.ErrValidation)) {
			t.Errorf("copied stale link %s: %v", link, err)
		}
	}
}

func TestLiveReferencesUseContributorVisibility(t *testing.T) {
	f := newRunFixture(t)
	owner := service.Actor{Type: service.ActorMember, ID: f.owner}
	ctx := service.WithMemberActor(t.Context(), owner.ID)
	docs := service.NewDocService(f.pool, f.q, nil, nil, nil)
	projects := service.NewProjectService(f.pool, f.q, statusClock, nil)
	project, err := projects.Create(ctx, f.ws, f.owner, service.ProjectInput{Name: new("Private reference scope"), Visibility: new("private")})
	if err != nil {
		t.Fatal(err)
	}
	target, err := docs.Create(ctx, f.ws, owner, service.CreateDocInput{Title: "Reference target", ProjectID: &project.ID})
	if err != nil {
		t.Fatal(err)
	}
	source, err := docs.Create(ctx, f.ws, owner, service.CreateDocInput{Title: "Public source", Content: "first\n\nsecond"})
	if err != nil {
		t.Fatal(err)
	}
	snap, err := docs.CollabSnapshot(ctx, f.ws, source.ID)
	if err != nil {
		t.Fatal(err)
	}
	member := service.Actor{Type: service.ActorMember, ID: createWorkspaceUser(t, f.q, "review-live@example.test")}
	testutil.AddWorkspaceMember(t, f.pool, f.ws, member.ID, service.RoleMember)
	viewer, err := docs.CollabViewer(t.Context(), f.ws, member.ID)
	if err != nil {
		t.Fatal(err)
	}
	body := "first\n\nsecond\n\n[reference](mention://doc/" + target.ID.String() + ")"
	save := service.LiveSave{Revision: snap.Revision, Epoch: snap.Epoch, Content: body, State: []byte{1}, Contributors: []service.Actor{owner}, Writers: []service.WriterRange{{Start: len("first\n\nsecond\n\n"), End: len(body), Actor: owner}}}
	second := save
	second.Contributors = []service.Actor{member, owner}
	_, err = docs.SaveLive(ctx, f.ws, source.ID, owner, second)
	if !errors.As(err, new(service.ErrValidation)) {
		t.Fatal("want rejected when second contributor is unable to read target:", err)
	}
	t.Log("unrelated edit by limited contributor", err)
	out, err := docs.SaveLive(viewer, f.ws, source.ID, member, save)
	if err != nil || out.Content != service.NeutralDocMentions(body) {
		t.Fatal(out, err)
	}
	t.Log("same writer via own viewer saved at revision", out.Revision)
}
