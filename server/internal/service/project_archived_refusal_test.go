package service_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	"baton/server/internal/service"
	"baton/server/pkg/db/pgconv"
)

func TestArchivedPrivateProjectIsNotNamedToOutsiders(t *testing.T) {
	t.Parallel()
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
	// The answer must be the one a project that does not exist gets, so it tells nothing about this one.
	missing := uuid.New()
	_, missingErr := f.issues.Batch(outsiderCtx, f.ws, outsiderActor, service.RoleMember, service.BatchIssuesInput{
		Action: "update", IssueIDs: []uuid.UUID{own.ID}, ProjectID: &missing,
	})
	if missingErr == nil || errors.Is(err, service.ErrProjectArchived) || err.Error() != missingErr.Error() {
		t.Fatalf("refusal for a hidden archived project = %v, for a missing project = %v; they must match", err, missingErr)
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

func TestMembersOutsideAPrivateProjectCannotPutIssuesIntoIt(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	projects := service.NewProjectService(f.pool, f.q, statusClock, nil)
	creator := addPhase3Member(t, f, "private-creator@example.com", service.RoleMember)
	outsider := addPhase3Member(t, f, "private-outsider@example.com", service.RoleMember)
	creatorCtx := service.WithViewer(service.WithMemberActor(t.Context(), creator), creator, service.RoleMember)
	outsiderCtx := service.WithViewer(service.WithMemberActor(t.Context(), outsider), outsider, service.RoleMember)
	outsiderActor := service.Actor{Type: service.ActorMember, ID: outsider}

	project, err := projects.Create(creatorCtx, f.ws, creator, service.ProjectInput{
		Name: new("Project Stealth"), Visibility: new(service.ProjectVisibilityPrivate),
	})
	if err != nil {
		t.Fatal(err)
	}
	missing := uuid.New()
	_, missingErr := f.issues.Create(outsiderCtx, f.ws, outsiderActor, service.IssueInput{Title: new("Nowhere"), ProjectID: new(pgconv.UUID(missing))})
	if missingErr == nil {
		t.Fatal("creating an issue in a project that does not exist succeeded")
	}

	_, err = f.issues.Create(outsiderCtx, f.ws, outsiderActor, service.IssueInput{Title: new("Smuggled"), ProjectID: new(pgconv.UUID(project.ID))})
	if err == nil || err.Error() != missingErr.Error() {
		t.Fatalf("create in a hidden private project = %v, want the answer for a missing project (%v)", err, missingErr)
	}
	own, err := f.issues.Create(outsiderCtx, f.ws, outsiderActor, service.IssueInput{Title: new("Outsider task")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.issues.Update(outsiderCtx, f.ws, own.Identifier, service.IssueInput{ProjectID: new(pgconv.UUID(project.ID))}); err == nil {
		t.Fatal("moving an issue into a hidden private project succeeded")
	}
	if _, err := f.issues.Get(outsiderCtx, f.ws, own.Identifier); err != nil {
		t.Fatalf("the outsider lost sight of their own issue: %v", err)
	}

	// A member of the project can still file into it.
	if _, err := f.issues.Create(creatorCtx, f.ws, service.Actor{Type: service.ActorMember, ID: creator}, service.IssueInput{Title: new("Inside"), ProjectID: new(pgconv.UUID(project.ID))}); err != nil {
		t.Fatalf("a project member could not create an issue in it: %v", err)
	}
}
