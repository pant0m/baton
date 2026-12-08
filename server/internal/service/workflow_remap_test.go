package service_test

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"baton/server/internal/service"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

func TestProjectWorkflowSwitchToDefaultRequiresRemap(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	q := db.New(f.pool)
	workflow := f.defaultWorkflow(t)
	if _, err := f.pool.Exec(ctx, `
		DELETE FROM workflow_steps WHERE workspace_id = $1 AND workflow_id = $2 AND status_key = 'in_review'`, f.ws, workflow.ID); err != nil {
		t.Fatal(err)
	}
	source := f.create(t, workflowInput("Delivery", "in_review"))
	projects := service.NewProjectService(f.pool, q, statusClock, nil)
	project, err := projects.Create(ctx, f.ws, f.owner, service.ProjectInput{Name: new("Project"), WorkflowID: &source.ID})
	if err != nil {
		t.Fatal(err)
	}
	issues := service.NewIssueService(f.pool, q, statusClock, f.statuses, nil)
	issue, err := issues.Create(ctx, f.ws, service.Actor{Type: service.ActorMember, ID: f.owner}, service.IssueInput{
		Title: new("Review needed"), StatusKey: new("in_review"), ProjectID: new(pgconv.UUID(project.ID)),
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []service.StepUsage{{StatusKey: "in_review", IssueCount: 1}}
	if missing, err := f.PreviewProjectWorkflow(ctx, f.ws, project.ID, &workflow.ID); err != nil || !slices.Equal(missing, want) {
		t.Fatalf("preview switch to Default = %v, %v, want %v", missing, err, want)
	}
	_, err = f.SwitchProjectWorkflow(ctx, f.ws, project.ID, "owner", &workflow.ID, nil)
	var inUse service.ErrStepsInUse
	if !errors.As(err, &inUse) || !slices.Equal(inUse.Statuses, want) {
		t.Fatalf("switch to Default without remap = %v, want ErrStepsInUse for %v", err, want)
	}
	if _, err := f.SwitchProjectWorkflow(ctx, f.ws, project.ID, "owner", &workflow.ID, map[string]string{"in_review": "todo"}); err != nil {
		t.Fatal(err)
	}
	if got, err := issues.Get(ctx, f.ws, issue.Identifier); err != nil || got.StatusKey != "todo" {
		t.Fatalf("remapped issue status = %q, err = %v, want todo", got.StatusKey, err)
	}
}

func TestProjectWorkflowStaysPinnedWhenDefaultChanges(t *testing.T) {
	f := newWorkflowFixture(t)
	q := db.New(f.pool)
	projects := service.NewProjectService(f.pool, q, statusClock, nil)
	a := f.create(t, workflowInput("Workflow A"))
	b := f.create(t, workflowInput("Workflow B"))
	for _, tc := range []struct {
		name      string
		createOn  *uuid.UUID
		switchToA bool
	}{
		{name: "explicit default on create", createOn: &a.ID},
		{name: "switch to current default", createOn: &b.ID, switchToA: true},
		{name: "omitted workflow on create"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := service.WithMemberActor(t.Context(), f.owner)
			if _, err := f.SetDefault(ctx, f.ws, a.ID); err != nil {
				t.Fatal(err)
			}
			project, err := projects.Create(ctx, f.ws, f.owner, service.ProjectInput{Name: &tc.name, WorkflowID: tc.createOn})
			if err != nil {
				t.Fatal(err)
			}
			if tc.switchToA {
				result, err := f.SwitchProjectWorkflow(ctx, f.ws, project.ID, service.RoleOwner, &a.ID, nil)
				if err != nil || !result.Changed {
					t.Fatalf("switch to A: changed=%v err=%v", result.Changed, err)
				}
			}
			var stored uuid.NullUUID
			if err := f.pool.QueryRow(ctx, "SELECT workflow_id FROM projects WHERE workspace_id=$1 AND id=$2", f.ws, project.ID).Scan(&stored); err != nil {
				t.Fatal(err)
			}
			if !stored.Valid || stored.UUID != a.ID {
				t.Errorf("stored workflow before changing default = %v, want A (%s)", stored, a.ID)
			}
			if _, err := f.SetDefault(ctx, f.ws, b.ID); err != nil {
				t.Fatal(err)
			}
			got, err := projects.Get(ctx, f.ws, project.ID)
			if err != nil || got.WorkflowID != a.ID {
				t.Errorf("project workflow after changing default = %s, want A (%s), err=%v", got.WorkflowID, a.ID, err)
			}
			items, _, err := projects.List(ctx, f.ws)
			if err != nil {
				t.Fatal(err)
			}
			index := slices.IndexFunc(items, func(item service.ProjectListItem) bool { return item.ID == project.ID })
			if index < 0 {
				t.Fatal("project missing from list")
			}
			if got := items[index].WorkflowID; got != a.ID {
				t.Errorf("listed workflow after changing default = %s, want A (%s)", got, a.ID)
			}
		})
	}
}

func TestProjectlessIssueStatusUsesWorkspaceDefaultWorkflow(t *testing.T) {
	f := newWorkflowFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	issues := service.NewIssueService(f.pool, db.New(f.pool), statusClock, f.statuses, nil)
	actor := service.Actor{Type: service.ActorMember, ID: f.owner}
	input := service.IssueInput{Title: new("Projectless issue"), StatusKey: new("in_review")}
	for _, tc := range []struct {
		workflow service.Workflow
		wantErr  error
	}{
		{f.create(t, workflowInput("Without review")), service.ErrStatusNotInWorkflow},
		{f.create(t, workflowInput("With review", "in_review")), nil},
	} {
		if _, err := f.SetDefault(ctx, f.ws, tc.workflow.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := issues.Create(ctx, f.ws, actor, input); !errors.Is(err, tc.wantErr) {
			t.Errorf("create issue with default %q: %v, want %v", tc.workflow.Name, err, tc.wantErr)
		}
	}
}

func TestWorkflowRemapRollsBackLateFailureAndCanRetry(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	q := db.New(f.pool)
	projects := service.NewProjectService(f.pool, q, statusClock, nil)
	issues := service.NewIssueService(f.pool, q, statusClock, f.statuses, nil)
	actor := service.Actor{Type: "member", ID: f.owner}
	project, err := projects.Create(ctx, f.ws, f.owner, service.ProjectInput{Name: new("Project")})
	if err != nil {
		t.Fatal(err)
	}
	target := f.create(t, workflowInput("Target", "in_review"))
	duplicate := f.create(t, workflowInput("Taken"))
	projectID := pgconv.UUID(project.ID)
	makeIssue := func(status string) service.Issue {
		t.Helper()
		issue, err := issues.Create(ctx, f.ws, actor, service.IssueInput{
			Title: new("Card"), StatusKey: &status, ProjectID: &projectID,
		})
		if err != nil {
			t.Fatal(err)
		}
		return issue
	}
	switchCard := makeIssue("in_progress")
	editCard := makeIssue("in_review")
	makeIssue("todo")
	makeIssue("done")
	if _, err := f.pool.Exec(ctx, "UPDATE issues SET position = -1e30 WHERE workspace_id = $1 AND status_key IN ('todo', 'done')", f.ws); err != nil {
		t.Fatal(err)
	}
	assertUnchanged := func(before service.Issue) {
		t.Helper()
		row, err := q.GetIssue(ctx, db.GetIssueParams{WorkspaceID: f.ws, ID: before.ID})
		if err != nil || !reflect.DeepEqual(row, before.Issue) {
			t.Fatalf("issue after rollback = %+v, %v", row, err)
		}
		rows, _, err := issues.Activities(ctx, f.ws, before.Identifier)
		if err != nil || len(rows) != 1 || rows[0].Action != "created" {
			t.Fatalf("activities after rollback = %+v, %v", rows, err)
		}
	}

	rejectSwitch := fmt.Sprintf("ALTER TABLE projects ADD CONSTRAINT reject_workflow_switch CHECK (workflow_id <> '%s')", target.ID)
	if _, err := f.pool.Exec(ctx, rejectSwitch); err != nil {
		t.Fatal(err)
	}
	remap := map[string]string{"in_progress": "todo"}
	switched, err := f.SwitchProjectWorkflow(ctx, f.ws, project.ID, "owner", &target.ID, remap)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23514" || switched.Changed {
		t.Fatalf("rejected switch result = %+v, %v", switched, err)
	}
	assertUnchanged(switchCard)
	stored, err := projects.Get(ctx, f.ws, project.ID)
	if err != nil || stored.WorkflowID != project.WorkflowID {
		t.Fatalf("project after failed switch = %+v, %v", stored, err)
	}

	if _, err := f.pool.Exec(ctx, "ALTER TABLE projects DROP CONSTRAINT reject_workflow_switch"); err != nil {
		t.Fatal(err)
	}
	switched, err = f.SwitchProjectWorkflow(ctx, f.ws, project.ID, "owner", &target.ID, remap)
	if err != nil || !switched.Changed || switched.Project.ID != project.ID ||
		switched.Project.WorkflowID != target.ID {
		t.Fatalf("committed switch = %+v, %v", switched, err)
	}

	in := workflowInput(duplicate.Name)
	in.Remap = map[string]string{"in_review": "done"}
	_, err = f.UpdateWithRemap(ctx, f.ws, target.ID, in)
	requireStatusValidation(t, err, "name")
	assertUnchanged(editCard)
	storedWorkflow, err := f.Get(ctx, f.ws, target.ID)
	if err != nil || !slices.Equal(stepKeys(storedWorkflow.Steps), stepKeys(target.Steps)) {
		t.Fatalf("steps after failed update = %+v, %v", storedWorkflow, err)
	}

	in.Name = target.Name
	updated, err := f.UpdateWithRemap(ctx, f.ws, target.ID, in)
	if err != nil || updated.Workflow.ID != target.ID {
		t.Fatalf("committed workflow update = %+v, %v", updated, err)
	}
}
