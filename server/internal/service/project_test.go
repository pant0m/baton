package service_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"baton/server/internal/service"
	db "baton/server/pkg/db/generated"
)

func TestConcurrentDuplicateProjectResources(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		refs [2]service.ResourceRefInput
	}{
		{"repository", [2]service.ResourceRefInput{
			{URL: new("https://example.com/Repo.git")},
			{URL: new(" https://example.com/Repo/ ")},
		}},
		{"local_directory", [2]service.ResourceRefInput{
			{MachineID: new("machine"), Path: new("/first")},
			{MachineID: new("machine"), Path: new("/second")},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newWorkflowFixture(t)
			s := service.NewProjectService(f.pool, db.New(f.pool), statusClock, nil)
			project, err := s.Create(t.Context(), f.ws, f.owner, service.ProjectInput{Name: new("A")})
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			start := make(chan struct{})
			results := make(chan error, 2)
			for _, ref := range tc.refs {
				go func() {
					<-start
					_, err := s.AddResource(ctx, f.ws, project.ID, f.owner, service.AddProjectResourceInput{Kind: tc.name, Ref: ref})
					results <- err
				}()
			}
			close(start)
			var successes, duplicates int
			for range 2 {
				err := <-results
				switch {
				case err == nil:
					successes++
				case errors.Is(err, service.ErrDuplicateResource):
					duplicates++
				default:
					t.Errorf("add resource: %v", err)
				}
			}
			if successes != 1 || duplicates != 1 {
				t.Errorf("successes = %d, duplicates = %d", successes, duplicates)
			}
			rows, truncated, err := s.ListResources(t.Context(), f.ws, project.ID)
			if err != nil || truncated || len(rows) != 1 || rows[0].Position != 0 {
				t.Errorf("resources = %+v, %v", rows, err)
			}
		})
	}
}

func TestProjectDeleteHookSharesTransaction(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	q := db.New(f.pool)
	hookFailure := errors.New("hook failed")
	var projectID uuid.UUID
	s := service.NewProjectService(f.pool, q, statusClock, []service.ProjectDeletedHook{
		func(ctx context.Context, tx pgx.Tx, ws, id uuid.UUID) error {
			if ws != f.ws || id != projectID {
				t.Errorf("hook workspace = %s, project = %s", ws, id)
			}
			return q.WithTx(tx).DeleteProject(ctx, db.DeleteProjectParams{WorkspaceID: ws, ID: id})
		},
		func(context.Context, pgx.Tx, uuid.UUID, uuid.UUID) error { return hookFailure },
	})
	project, err := s.Create(t.Context(), f.ws, f.owner, service.ProjectInput{Name: new("A")})
	if err != nil {
		t.Fatal(err)
	}
	projectID = project.ID
	if err := s.Delete(t.Context(), f.ws, projectID, f.owner, "member", nil); !errors.Is(err, hookFailure) {
		t.Fatalf("delete = %v", err)
	}
	if _, err := s.Get(t.Context(), f.ws, projectID); err != nil {
		t.Fatalf("project after rollback: %v", err)
	}
}

func TestProjectInputValidationPrecedesTransaction(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	s := service.NewProjectService(f.pool, db.New(f.pool), statusClock, nil)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	id := uuid.New()
	_, create := s.Create(ctx, f.ws, f.owner, service.ProjectInput{})
	_, update := s.Update(ctx, f.ws, id, f.owner, "owner", service.ProjectInput{Status: new("bad")})
	_, dates := s.Update(ctx, f.ws, id, f.owner, "owner", service.ProjectInput{
		StartDate:  &pgtype.Date{Valid: true, Time: statusNow},
		TargetDate: &pgtype.Date{Valid: true, Time: statusNow.AddDate(0, 0, -1)},
	})
	_, lead := s.Update(ctx, f.ws, id, f.owner, "owner", service.ProjectInput{SetLead: true, Lead: &service.ProjectLead{Type: "bad"}})
	_, add := s.AddResource(ctx, f.ws, id, f.owner, service.AddProjectResourceInput{Kind: "repository"})
	_, kind := s.UpdateResource(ctx, f.ws, id, uuid.New(), service.UpdateProjectResourceInput{Kind: new("other")})
	_, patch := s.UpdateResource(ctx, f.ws, id, uuid.New(), service.UpdateProjectResourceInput{Position: new(int32(-1))})
	_, ref := s.UpdateResource(ctx, f.ws, id, uuid.New(), service.UpdateProjectResourceInput{
		Ref: service.ResourceRefInput{GitRef: new("-b")},
	})
	for _, tc := range []struct {
		field string
		err   error
	}{{"name", create}, {"status", update}, {"target_date", dates}, {"lead", lead}, {"url", add}, {"kind", kind}, {"position", patch}, {"git_ref", ref}} {
		var validation service.ErrValidation
		if !errors.As(tc.err, &validation) || validation.Field != tc.field {
			t.Errorf("validation on %s before transaction: %v", tc.field, tc.err)
		}
	}
}
