package service_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	"baton/server/internal/service"
)

func TestArchivedPrivateProjectIsNotNamedToOutsiders(t *testing.T) {
	f := newRunFixture(t)
	projects := service.NewProjectService(f.pool, f.q, statusClock, nil)
	creator := addPhase3Member(t, f, "archived-creator@example.com", service.RoleMember)
	outsider := addPhase3Member(t, f, "archived-outsider@example.com", service.RoleMember)
	creatorCtx := service.WithViewer(service.WithMemberActor(t.Context(), creator), creator, service.RoleMember)
	outsiderCtx := service.WithViewer(service.WithMemberActor(t.Context(), outsider), outsider, service.RoleMember)

	project, err := projects.Create(creatorCtx, f.ws, creator, service.ProjectInput{
		Name: new("Project Stealth"), Visibility: new(service.ProjectVisibilityPrivate),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := projects.Archive(creatorCtx, f.ws, project.ID, creator, service.RoleMember); err != nil {
		t.Fatal(err)
	}
	outsiderActor := service.Actor{Type: service.ActorMember, ID: outsider}
	own, err := f.issues.Create(outsiderCtx, f.ws, outsiderActor, service.IssueInput{Title: new("Outsider task")})
	if err != nil {
		t.Fatal(err)
	}

	_, err = f.issues.Batch(outsiderCtx, f.ws, outsiderActor, service.RoleMember, service.BatchIssuesInput{
		Action: "update", IssueIDs: []uuid.UUID{own.ID}, ProjectID: &project.ID,
	})
	if err == nil {
		t.Fatal("moving an issue into an archived project the caller cannot see succeeded")
	}
	if strings.Contains(err.Error(), "Project Stealth") {
		t.Fatalf("the refusal names a private project to a member outside it: %v", err)
	}

	// A member of the project is told which project is archived and how to restore it.
	mine, err := f.issues.Create(creatorCtx, f.ws, service.Actor{Type: service.ActorMember, ID: creator}, service.IssueInput{Title: new("Creator task")})
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.issues.Batch(creatorCtx, f.ws, service.Actor{Type: service.ActorMember, ID: creator}, service.RoleMember, service.BatchIssuesInput{
		Action: "update", IssueIDs: []uuid.UUID{mine.ID}, ProjectID: &project.ID,
	})
	if !errors.Is(err, service.ErrProjectArchived) || !strings.Contains(err.Error(), "Project Stealth") {
		t.Fatalf("refusal for a project member = %v", err)
	}
}
