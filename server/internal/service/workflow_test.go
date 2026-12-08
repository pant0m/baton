package service_test

import (
	"context"
	"errors"
	"io/fs"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"baton/server/internal/migrations"
	"baton/server/internal/service"
	"baton/server/internal/testutil"
	schema "baton/server/migrations"
	db "baton/server/pkg/db/generated"
)

type workflowFixture struct {
	*service.WorkflowService
	statuses  *service.StatusService
	pool      *pgxpool.Pool
	ws, owner uuid.UUID
}

func newWorkflowFixture(t *testing.T) workflowFixture {
	t.Helper()
	pool := testutil.NewDB(t)
	q := db.New(pool)
	owner := createWorkspaceUser(t, q, "workflow-owner@example.com")
	workspace, err := service.NewWorkspaceService(pool, q, statusClock).Create(t.Context(), owner, service.CreateWorkspaceInput{Name: "Workflow Test", Slug: "workflow-test"})
	if err != nil {
		t.Fatal(err)
	}
	statuses := service.NewStatusService(pool, q, statusClock, service.StatusUsage{})
	return workflowFixture{service.NewWorkflowService(pool, q, statusClock, statuses, service.WorkflowUsage{}), statuses, pool, workspace.ID, owner}
}

func workflowInput(name string, middle ...string) service.WorkflowInput {
	keys := append([]string{"cancelled", "todo", "done"}, middle...)
	return service.WorkflowInput{Name: name, Steps: workflowSteps(keys...)}
}

func (f workflowFixture) create(t *testing.T, in service.WorkflowInput) service.Workflow {
	t.Helper()
	got, err := f.Create(t.Context(), f.ws, f.owner, in)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func (f workflowFixture) defaultWorkflow(t *testing.T) service.Workflow {
	t.Helper()
	id, err := f.DefaultID(t.Context(), f.ws)
	if err != nil {
		t.Fatal(err)
	}
	got, err := f.Get(t.Context(), f.ws, id)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func (f workflowFixture) addDefaultStep(t *testing.T, key string) {
	t.Helper()
	workflow := f.defaultWorkflow(t)
	if _, err := f.Update(t.Context(), f.ws, workflow.ID, service.WorkflowInput{
		Name: workflow.Name, Description: workflow.Description,
		Steps: append(workflow.Steps, service.Step{StatusKey: key, Handler: service.StepHandler{Type: "none"}}),
	}); err != nil {
		t.Fatal(err)
	}
}

func assertDefaultSteps(t *testing.T, workflow service.Workflow, statuses []service.Status) {
	t.Helper()
	if workflow.Name != "Default" || !workflow.IsDefault || len(workflow.Steps) != len(statuses) {
		t.Fatalf("default workflow = %+v, want %d steps", workflow, len(statuses))
	}
	for i, step := range workflow.Steps {
		if step.StatusKey != statuses[i].Key || int(step.Position) != i || step.Handler.Type != "none" || step.Handler.ID != nil {
			t.Errorf("default step %d = %+v, want %s with no handoff", i, step, statuses[i].Key)
		}
	}
}

func TestNewWorkspaceHasDefaultWithAllStatuses(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	workflows, err := f.List(t.Context(), f.ws)
	if err != nil || len(workflows) != 1 {
		t.Fatalf("List = %+v, %v, want one Default", workflows, err)
	}
	got := f.defaultWorkflow(t)
	assertDefaultSteps(t, got, listStatuses(t, f.statuses, f.ws))
	if got.ID != workflows[0].ID || got.CreatedBy == nil || *got.CreatedBy != f.owner || !got.CreatedAt.Equal(statusNow) || !got.UpdatedAt.Equal(statusNow) {
		t.Errorf("default metadata = %+v", got)
	}
}

func TestStatusLibraryChangesLeaveDefaultWorkflowIntact(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	ctx := t.Context()
	workflow := f.defaultWorkflow(t)
	agent, err := service.NewAgentService(f.pool, db.New(f.pool), statusClock).Create(ctx, f.ws, f.owner, service.AgentInput{Name: new("Reviewer")})
	if err != nil {
		t.Fatal(err)
	}
	// Seed an edited workflow so this test exercises status writes independently of Workflow.Update.
	if _, err := f.pool.Exec(ctx, `
		UPDATE workflow_steps
		SET position = 5 - position, handler_type = 'agent', handler_id = $3, instructions = 'Verify the change'
		WHERE workspace_id = $1 AND workflow_id = $2 AND status_key IN ('in_progress', 'in_review')`, f.ws, workflow.ID, agent.ID); err != nil {
		t.Fatal(err)
	}
	before := f.defaultWorkflow(t)
	assertUnchanged := func(operation string) {
		t.Helper()
		if got := f.defaultWorkflow(t); !reflect.DeepEqual(got, before) {
			t.Errorf("%s changed the default workflow: step order = %v, want %v", operation, stepKeys(got.Steps), stepKeys(before.Steps))
		}
	}

	status := createStatus(t, f.statuses, f.ws, "QA")
	assertUnchanged("create status")
	if err := f.statuses.Reorder(ctx, f.ws, "started", []string{status.Key, "blocked", "in_progress", "in_review"}); err != nil {
		t.Fatal(err)
	}
	assertUnchanged("reorder statuses")
	if err := f.statuses.Archive(ctx, f.ws, status.Key); err != nil {
		t.Fatal(err)
	}
	assertUnchanged("archive status")
}

func TestUpdateDefaultWorkflowWithHandoffAndRemap(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	workflow := f.defaultWorkflow(t)
	q := db.New(f.pool)
	agent, err := service.NewAgentService(f.pool, q, statusClock).Create(ctx, f.ws, f.owner, service.AgentInput{Name: new("Reviewer")})
	if err != nil {
		t.Fatal(err)
	}
	issues := service.NewIssueService(f.pool, q, statusClock, f.statuses, nil)
	issue, err := issues.Create(ctx, f.ws, service.Actor{Type: service.ActorMember, ID: f.owner}, service.IssueInput{
		Title: new("Review needed"), StatusKey: new("in_review"),
	})
	if err != nil {
		t.Fatal(err)
	}

	in := service.WorkflowInput{Name: "Delivery", Steps: workflowSteps("backlog", "todo", "in_progress", "blocked", "done", "cancelled")}
	in.Steps[2].Handler = service.StepHandler{Type: "agent", ID: &agent.ID}
	in.Steps[2].Instructions = "Verify the change"
	_, err = f.Update(ctx, f.ws, workflow.ID, in)
	var inUse service.ErrStepsInUse
	if !errors.As(err, &inUse) || !slices.Equal(inUse.Statuses, []service.StepUsage{{StatusKey: "in_review", IssueCount: 1}}) {
		t.Errorf("update without remap = %v, want one issue on in_review", err)
	}
	in.Remap = map[string]string{"in_review": "in_progress"}
	updated, err := f.Update(ctx, f.ws, workflow.ID, in)
	if err != nil {
		t.Fatalf("update with remap: %v", err)
	}
	stored := f.defaultWorkflow(t)
	if !reflect.DeepEqual(stored, updated) || stored.ID != workflow.ID || !stored.IsDefault || stored.Name != in.Name ||
		!slices.Equal(stepKeys(stored.Steps), stepKeys(in.Steps)) ||
		!reflect.DeepEqual(stored.Steps[2].Handler, in.Steps[2].Handler) || stored.Steps[2].Instructions != in.Steps[2].Instructions {
		t.Fatalf("stored default = %+v, want %+v with the updated name and steps", stored, updated)
	}
	if got, err := issues.Get(ctx, f.ws, issue.Identifier); err != nil || got.StatusKey != "in_progress" {
		t.Fatalf("remapped issue status = %q, err = %v, want in_progress", got.StatusKey, err)
	}
}

func TestDefaultWorkflowStatusCannotBeArchived(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	ctx := t.Context()
	workflow := f.defaultWorkflow(t)
	q := db.New(f.pool)
	status := createStatus(t, f.statuses, f.ws, "QA")
	// Store the same reference whether status creation seeded a step or left the workflow alone.
	if err := q.DeleteWorkflowSteps(ctx, db.DeleteWorkflowStepsParams{WorkspaceID: f.ws, WorkflowID: workflow.ID}); err != nil {
		t.Fatal(err)
	}
	for i, key := range []string{"todo", status.Key, "done", "cancelled"} {
		if err := q.CreateWorkflowStep(ctx, db.CreateWorkflowStepParams{
			WorkspaceID: f.ws, WorkflowID: workflow.ID, StatusKey: key, Position: int32(i), HandlerType: "none",
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.statuses.Archive(ctx, f.ws, status.Key); !errors.Is(err, service.ErrStatusInUse) {
		t.Fatalf("archive status used by Default = %v, want ErrStatusInUse", err)
	}
}

func TestWorkflowDeletionFollowsDefaultFlag(t *testing.T) {
	f := newWorkflowFixture(t)
	ctx := t.Context()
	original := f.defaultWorkflow(t)
	custom := f.create(t, workflowInput("Delivery"))
	if err := f.Delete(ctx, f.ws, original.ID); !errors.Is(err, service.ErrDefaultWorkflow) {
		t.Fatalf("delete seeded default = %v, want ErrDefaultWorkflow", err)
	}
	if _, err := f.SetDefault(ctx, f.ws, custom.ID); err != nil {
		t.Fatal(err)
	}
	workflows, err := f.List(ctx, f.ws)
	if err != nil {
		t.Fatal(err)
	}
	var defaults []uuid.UUID
	for _, workflow := range workflows {
		if workflow.IsDefault {
			defaults = append(defaults, workflow.ID)
		}
	}
	if !slices.Equal(defaults, []uuid.UUID{custom.ID}) {
		t.Fatalf("default workflows after switch = %v, want only %s", defaults, custom.ID)
	}
	if err := f.Delete(ctx, f.ws, custom.ID); !errors.Is(err, service.ErrDefaultWorkflow) {
		t.Fatalf("delete promoted default = %v, want ErrDefaultWorkflow", err)
	}
	if err := f.Delete(ctx, f.ws, original.ID); err != nil {
		t.Fatalf("delete workflow named Default after demotion: %v", err)
	}
}

func TestWorkflowNameDefaultIsNotReserved(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	ctx := t.Context()
	original := f.defaultWorkflow(t)
	if _, err := db.New(f.pool).UpdateWorkflow(ctx, db.UpdateWorkflowParams{
		WorkspaceID: f.ws, ID: original.ID, Name: "Delivery", UpdatedAt: statusClock(),
	}); err != nil {
		t.Fatal(err)
	}
	workflow := f.create(t, workflowInput("dEfAuLt"))
	if workflow.IsDefault || workflow.Name != "dEfAuLt" {
		t.Fatalf("created workflow = %+v, want a non-default named dEfAuLt", workflow)
	}
	_, err := f.Create(ctx, f.ws, f.owner, workflowInput("Default"))
	requireStatusValidation(t, err, "name")
}

func TestCreateWorkflowWithMemberHandoff(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	q := db.New(f.pool)
	member := createWorkspaceUser(t, q, "workflow-member@example.com")
	testutil.AddWorkspaceMember(t, f.pool, f.ws, member, "member")
	in := workflowInput("Delivery", "in_review", "blocked", "in_progress")
	in.Description = "Description"
	in.Steps[1].Handler = service.StepHandler{Type: "member", ID: &member}
	in.Steps[1].Instructions = "Verify the change"
	next, back := "in_progress", "todo"
	in.Steps[1].NextStatusKey = &next
	in.Steps[3].BackStatusKey = &back
	workflow := f.create(t, in)
	got, err := f.StepsFor(t.Context(), f.ws, workflow.ID)
	if err != nil || !slices.Equal(stepKeys(got), []string{"todo", "in_review", "in_progress", "blocked", "done", "cancelled"}) {
		t.Fatalf("StepsFor = %+v, %v", got, err)
	}
	for i, step := range got {
		if int(step.Position) != i {
			t.Errorf("position of %s = %d, want %d", step.StatusKey, step.Position, i)
		}
	}
	first := got[0]
	if first.Handler.Type != "member" || first.Handler.ID == nil || *first.Handler.ID != member ||
		first.Instructions != in.Steps[1].Instructions || first.EffectiveNextStatusKey == nil || *first.EffectiveNextStatusKey != next ||
		got[1].BackStatusKey == nil || *got[1].BackStatusKey != back {
		t.Errorf("stored steps = %+v", got)
	}
}

func TestHandoffToNonMemberIsRejected(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	outsider := createWorkspaceUser(t, db.New(f.pool), "workflow-outsider@example.com")
	in := workflowInput("QA")
	for _, target := range []*uuid.UUID{nil, &outsider} {
		in.Steps[1].Handler = service.StepHandler{Type: "member", ID: target}
		_, err := f.Create(t.Context(), f.ws, f.owner, in)
		requireStatusValidation(t, err, "steps[1].handler_id")
	}
}

func TestAgentHandlerValidationPreservesUnchangedArchivedHandler(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	ctx := t.Context()
	agents := service.NewAgentService(f.pool, db.New(f.pool), statusClock)
	agent, err := agents.Create(ctx, f.ws, f.owner, service.AgentInput{Name: new("Reviewer")})
	if err != nil {
		t.Fatal(err)
	}
	in := workflowInput("QA", "in_review")
	in.Steps[1].Handler = service.StepHandler{Type: "agent", ID: &agent.ID}
	workflow := f.create(t, in)
	if _, err := agents.Archive(ctx, f.ws, agent.ID); err != nil {
		t.Fatal(err)
	}
	in.Name = "QA Revised"
	in.Steps[1].Instructions = "Updated instructions"
	if _, err := f.Update(ctx, f.ws, workflow.ID, in); err != nil {
		t.Fatalf("edit with unchanged archived handler: %v", err)
	}
	in.Steps[3].Handler = in.Steps[1].Handler
	_, err = f.Update(ctx, f.ws, workflow.ID, in)
	requireStatusValidation(t, err, "steps[3].handler_id")
}

func TestWorkflowSquadHandlers(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	q := db.New(f.pool)
	agents := service.NewAgentService(f.pool, q, statusClock)
	squads := service.NewSquadService(f.pool, q, statusClock)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	agent := createSquadAgent(t, agents, f.ws, f.owner, "Reviewer")
	archivedLeader := createSquadAgent(t, agents, f.ws, f.owner, "Former reviewer")
	squad := createTestSquad(t, squads, f.ws, f.owner, agent.ID, "Review team", nil)
	archived := createTestSquad(t, squads, f.ws, f.owner, agent.ID, "Disbanded team", nil)
	withoutLeader := createTestSquad(t, squads, f.ws, f.owner, archivedLeader.ID, "Leader archived", nil)
	if _, err := squads.Archive(ctx, f.ws, archived.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := agents.Archive(ctx, f.ws, archivedLeader.ID); err != nil {
		t.Fatal(err)
	}
	in := workflowInput("Squad review", "in_review")
	in.Steps[1].Handler = service.StepHandler{Type: "agent", ID: &agent.ID}
	in.Steps[3].Handler = service.StepHandler{Type: "squad", ID: &squad.ID}
	created := f.create(t, in)
	assertSquadReviewHandler(t, created, "squad", &squad.ID)

	updated := f.create(t, workflowInput("Replace review handler", "in_review"))
	in.Name = updated.Name
	updated, err := f.Update(ctx, f.ws, updated.ID, in)
	if err != nil {
		t.Fatal(err)
	}
	assertSquadReviewHandler(t, updated, "squad", &squad.ID)
	for _, tc := range []struct {
		name string
		id   uuid.UUID
	}{{"archived squad", archived.ID}, {"archived leader", withoutLeader.ID}, {"missing squad", uuid.New()}} {
		t.Run(tc.name, func(t *testing.T) {
			in.Steps[3].Handler.ID = &tc.id
			_, err := f.Update(ctx, f.ws, updated.ID, in)
			requireStatusValidation(t, err, "steps[3].handler_id")
			in.Name = "Invalid review handler"
			_, err = f.Create(ctx, f.ws, f.owner, in)
			requireStatusValidation(t, err, "steps[3].handler_id")
		})
	}
	stored, err := f.Get(ctx, f.ws, updated.ID)
	if err != nil {
		t.Fatal(err)
	}
	assertSquadReviewHandler(t, stored, "squad", &squad.ID)
}

func TestUnknownOrArchivedStatusKeyIsRejected(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	archived := createStatus(t, f.statuses, f.ws, "Old")
	if err := f.statuses.Archive(t.Context(), f.ws, archived.Key); err != nil {
		t.Fatal(err)
	}
	workflow := f.create(t, workflowInput("Delivery"))
	for _, key := range []string{"unknown", archived.Key} {
		in := workflowInput("QA", key)
		_, err := f.Create(t.Context(), f.ws, f.owner, in)
		requireStatusValidation(t, err, "steps[3].status_key")
		_, err = f.Update(t.Context(), f.ws, workflow.ID, in)
		requireStatusValidation(t, err, "steps[3].status_key")
	}
}

func TestDuplicateWorkflowNameIsRejected(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	start := make(chan struct{})
	results := make(chan error, 2)
	for _, name := range []string{"Delivery", "DELIVERY"} {
		go func() {
			<-start
			_, err := f.Create(t.Context(), f.ws, f.owner, workflowInput(name))
			results <- err
		}()
	}
	close(start)
	successes := 0
	for range 2 {
		if err := <-results; err == nil {
			successes++
		} else {
			requireStatusValidation(t, err, "name")
		}
	}
	rows, err := f.List(t.Context(), f.ws)
	if successes != 1 || err != nil || len(rows) != 2 {
		t.Fatalf("concurrent create = %d successes, %d workflows including Default, err = %v", successes, len(rows), err)
	}
}

func TestStatusUsedByAWorkflowCannotBeArchived(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	status := createStatus(t, f.statuses, f.ws, "QA")
	workflow := f.create(t, workflowInput("Delivery", status.Key))
	if err := f.statuses.Archive(t.Context(), f.ws, status.Key); !errors.Is(err, service.ErrStatusInUse) {
		t.Fatalf("archive in use = %v", err)
	}
	if err := f.Delete(t.Context(), f.ws, workflow.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.statuses.Archive(t.Context(), f.ws, status.Key); err != nil {
		t.Fatal(err)
	}
}

func TestWorkflowsAreWorkspaceScoped(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	q := db.New(f.pool)
	other := statusWorkspace(t, service.NewWorkspaceService(f.pool, q, statusClock), q, "other-workflow")
	foreignStatus := createStatus(t, f.statuses, f.ws, "QA")
	workflow := f.create(t, workflowInput("Delivery", foreignStatus.Key))
	ctx := t.Context()
	workflows, err := f.List(ctx, other.ID)
	if err != nil || len(workflows) != 1 || !workflows[0].IsDefault {
		t.Fatalf("foreign workspace list = %+v, %v", workflows, err)
	}
	_, getErr := f.Get(ctx, other.ID, workflow.ID)
	_, stepErr := f.StepsFor(ctx, other.ID, workflow.ID)
	_, updateErr := f.Update(ctx, other.ID, workflow.ID, workflowInput("Foreign"))
	for _, err := range []error{getErr, stepErr, updateErr, f.Delete(ctx, other.ID, workflow.ID)} {
		if !errors.Is(err, service.ErrWorkflowNotFound) {
			t.Errorf("cross-workspace access = %v", err)
		}
	}
	_, err = f.Create(ctx, other.ID, f.owner, workflowInput("Foreign", foreignStatus.Key))
	requireStatusValidation(t, err, "steps[3].status_key")
}

func TestWorkflowTextLimits(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	for _, field := range []string{"name", "description", "instructions"} {
		t.Run(field, func(t *testing.T) {
			in := workflowInput("QA")
			switch field {
			case "name":
				in.Name = strings.Repeat("字", 65)
			case "description":
				in.Description = strings.Repeat("字", 257)
			case "instructions":
				in.Steps[0].Instructions = strings.Repeat("字", 8001)
				field = "steps[0].instructions"
			}
			_, err := f.Create(t.Context(), f.ws, f.owner, in)
			requireStatusValidation(t, err, field)
		})
	}
}

func TestMigrationBackfillsDefaultWorkflows(t *testing.T) {
	t.Parallel()
	pool := testutil.NewEmptyDB(t)
	ctx := t.Context()
	legacy := fstest.MapFS{}
	names, err := fs.Glob(schema.FS, "00[1-8]_*.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		data, err := schema.FS.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		legacy[name] = &fstest.MapFile{Data: data}
	}
	q := db.New(pool)
	statusMigration := legacy["008_issue_statuses.up.sql"]
	delete(legacy, "008_issue_statuses.up.sql")
	if _, err := migrations.Up(ctx, pool, legacy); err != nil {
		t.Fatal(err)
	}
	a := insertLegacyWorkspace(t, pool, "Legacy", "legacy")
	var owner uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO users (email, name) VALUES ($1, $2) RETURNING id`, "legacy-owner@example.com", "legacy-owner").Scan(&owner); err != nil {
		t.Fatal(err)
	}
	testutil.AddWorkspaceMember(t, pool, a.ID, owner, "owner")
	legacy["008_issue_statuses.up.sql"] = statusMigration
	if _, err := migrations.Up(ctx, pool, legacy); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"qa", "old"} {
		if _, err := q.CreateIssueStatus(ctx, db.CreateIssueStatusParams{WorkspaceID: a.ID, Key: key, Name: key, Category: "started", Color: "#2563EB", Position: 3, CreatedAt: a.CreatedAt}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(ctx, "UPDATE issue_statuses SET archived_at = created_at WHERE workspace_id = $1 AND key = 'old'", a.ID); err != nil {
		t.Fatal(err)
	}
	applied, err := migrations.Up(ctx, pool, schema.FS)
	if err != nil || !slices.Contains(applied, "009_workflows") {
		t.Fatalf("applied = %v, err = %v, want 009", applied, err)
	}
	statuses := service.NewStatusService(pool, q, statusClock, service.StatusUsage{})
	f := workflowFixture{service.NewWorkflowService(pool, q, statusClock, statuses, service.WorkflowUsage{}), statuses, pool, a.ID, owner}
	got := f.defaultWorkflow(t)
	assertDefaultSteps(t, got, listStatuses(t, statuses, a.ID))
	if got.CreatedBy == nil || *got.CreatedBy != owner || !got.CreatedAt.Equal(a.CreatedAt) || len(got.Steps) != 8 {
		t.Errorf("backfilled workflow = %+v", got)
	}
}

func TestWorkflowSaveLocksStatusesInAscendingKeyOrder(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	in := workflowInput("Ordered", "in_review", "in_progress")
	workflow := f.create(t, in)
	keys := []string{"todo", "in_review", "in_progress", "done", "cancelled"}
	in.Steps = workflowSteps(keys...)

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	holder, err := f.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Rollback(context.Background())
	const lockStatus = `SELECT key FROM issue_statuses WHERE workspace_id = $1 AND key = $2 FOR UPDATE`
	if err := holder.QueryRow(ctx, lockStatus, f.ws, keys[0]).Scan(new(string)); err != nil {
		t.Fatalf("lock last status: %v", err)
	}

	result := make(chan error, 1)
	go func() {
		_, err := f.Update(ctx, f.ws, workflow.ID, in)
		result <- err
	}()
	waitForStatusRowLock(t, ctx, f.pool, result)

	for _, key := range keys[1:] {
		err := f.pool.QueryRow(ctx, lockStatus+" NOWAIT", f.ws, key).Scan(new(string))
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "55P03" {
			t.Errorf("status %q was not locked by the save before %q: %v", key, keys[0], err)
		}
	}
	if err := holder.Commit(ctx); err != nil {
		t.Fatalf("release last status: %v", err)
	}
	if err := <-result; err != nil {
		t.Fatalf("save workflow after releasing lock: %v", err)
	}
}

func TestWorkflowStepWritesWaitForWorkspaceLock(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	workflow := f.create(t, workflowInput("Existing"))
	holder, err := f.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Rollback(t.Context())
	if err := holder.QueryRow(t.Context(), "SELECT id FROM workspaces WHERE id=$1 FOR UPDATE", f.ws).Scan(new(uuid.UUID)); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name string
		run  func(context.Context) error
	}{
		{"create", func(ctx context.Context) error {
			_, err := f.Create(ctx, f.ws, f.owner, workflowInput("New"))
			return err
		}},
		{"delete", func(ctx context.Context) error {
			return f.Delete(ctx, f.ws, workflow.ID)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
			defer cancel()
			if err := tc.run(ctx); !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("workflow %s while workspace is locked = %v, want deadline exceeded", tc.name, err)
			}
		})
	}
}
