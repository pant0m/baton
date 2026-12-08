package service_test

import (
	"errors"
	"strings"
	"testing"

	"baton/server/internal/service"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

func TestStatusNotInWorkflowListsWorkflowStatusKeys(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	q := db.New(f.pool)
	issues := service.NewIssueService(f.pool, q, statusClock, f.statuses, nil)
	actor := service.Actor{Type: service.ActorMember, ID: f.owner}
	projectWorkflow := f.create(t, workflowInput("Project workflow"))
	projects := service.NewProjectService(f.pool, q, statusClock, nil)
	project, err := projects.Create(ctx, f.ws, f.owner, service.ProjectInput{
		Name:       new("Scoped Project"),
		WorkflowID: &projectWorkflow.ID,
	})
	if err != nil {
		t.Fatal(err)
	}

	issue, err := issues.Create(ctx, f.ws, actor, service.IssueInput{
		Title:     new("Workflow check"),
		ProjectID: new(pgconv.UUID(project.ID)),
	})
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name string
		call func() error
	}{
		{
			name: "create with status outside workflow",
			call: func() error {
				_, err := issues.Create(ctx, f.ws, actor, service.IssueInput{
					Title:     new("Bad initial status"),
					ProjectID: new(pgconv.UUID(project.ID)),
					StatusKey: new("in_progress"),
				})
				return err
			},
		},
		{
			name: "update to status outside workflow",
			call: func() error {
				_, err := issues.Update(ctx, f.ws, issue.Identifier, service.IssueInput{
					StatusKey: new("in_progress"),
				})
				return err
			},
		},
		{
			name: "move to status outside workflow",
			call: func() error {
				_, err := issues.Move(ctx, f.ws, issue.Identifier, service.IssueMoveInput{
					StatusKey: "in_progress",
				})
				return err
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.call()
			if !errors.Is(err, service.ErrStatusNotInWorkflow) {
				t.Fatalf("err = %v, want errors.Is(_, ErrStatusNotInWorkflow)", err)
			}
			msg := err.Error()
			for _, want := range []string{"in_progress", "todo", "done"} {
				if !strings.Contains(msg, want) {
					t.Errorf("err = %q, missing %q", msg, want)
				}
			}
		})
	}
}
