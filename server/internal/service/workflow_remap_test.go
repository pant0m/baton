package service_test

import (
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"baton/server/internal/service"
	db "baton/server/pkg/db/generated"
)

func TestWorkflowRemapRollsBackLateFailureAndReturnsCommittedIDs(t *testing.T) {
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
	projectID := pgtype.UUID{Bytes: project.ID, Valid: true}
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

	if _, err := f.pool.Exec(ctx, "ALTER TABLE projects ADD CONSTRAINT reject_workflow_switch CHECK (workflow_id IS NULL)"); err != nil {
		t.Fatal(err)
	}
	remap := map[string]string{"in_progress": "todo"}
	switched, err := f.SwitchProjectWorkflow(ctx, f.ws, project.ID, "owner", &target.ID, remap)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23514" || switched.Changed || len(switched.MovedIssueIDs) != 0 {
		t.Fatalf("rejected switch result = %+v, %v", switched, err)
	}
	assertUnchanged(switchCard)
	stored, err := projects.Get(ctx, f.ws, project.ID)
	if err != nil || stored.WorkflowID.Valid {
		t.Fatalf("project after failed switch = %+v, %v", stored, err)
	}

	if _, err := f.pool.Exec(ctx, "ALTER TABLE projects DROP CONSTRAINT reject_workflow_switch"); err != nil {
		t.Fatal(err)
	}
	switched, err = f.SwitchProjectWorkflow(ctx, f.ws, project.ID, "owner", &target.ID, remap)
	if err != nil || !switched.Changed || switched.Project.ID != project.ID ||
		switched.Project.EffectiveWorkflowID != target.ID || !slices.Equal(switched.MovedIssueIDs, []uuid.UUID{switchCard.ID}) ||
		!slices.Equal(switched.RebalancedStatusKeys, []string{"todo"}) {
		t.Fatalf("committed switch = %+v, %v", switched, err)
	}

	in := workflowInput(duplicate.Name)
	in.Remap = map[string]string{"in_review": "done"}
	updated, err := f.UpdateWithRemap(ctx, f.ws, target.ID, in)
	requireStatusValidation(t, err, "name")
	if len(updated.MovedIssueIDs) != 0 {
		t.Fatalf("rolled back update returned moved IDs: %+v", updated)
	}
	assertUnchanged(editCard)
	storedWorkflow, err := f.Get(ctx, f.ws, target.ID)
	if err != nil || !slices.Equal(stepKeys(storedWorkflow.Steps), stepKeys(target.Steps)) {
		t.Fatalf("steps after failed update = %+v, %v", storedWorkflow, err)
	}

	in.Name = target.Name
	updated, err = f.UpdateWithRemap(ctx, f.ws, target.ID, in)
	if err != nil || updated.Workflow.ID != target.ID || !slices.Equal(updated.MovedIssueIDs, []uuid.UUID{editCard.ID}) ||
		!slices.Equal(updated.RebalancedStatusKeys, []string{"done"}) {
		t.Fatalf("committed workflow update = %+v, %v", updated, err)
	}
}
