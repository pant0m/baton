package service_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"baton/server/internal/service"
	"baton/server/pkg/db/pgconv"
)

func createWaitingIssue(t *testing.T, f runFixture, blockers ...string) service.Issue {
	t.Helper()
	issue, err := f.issues.Create(t.Context(), f.ws, f.actor, service.IssueInput{
		Title: new("Dependent"), SetAssignee: true, Assignee: &service.Actor{Type: "agent", ID: f.agent}, DependsOn: blockers,
	})
	if err != nil {
		t.Fatal(err)
	}
	return issue
}

func dependencyRunCount(t *testing.T, f runFixture, issue service.Issue) (int, int) {
	t.Helper()
	var total, released int
	err := f.pool.QueryRow(t.Context(), "SELECT count(*), count(*) FILTER (WHERE trigger_kind='dependency') FROM runs WHERE workspace_id=$1 AND issue_id=$2", f.ws, issue.ID).Scan(&total, &released)
	if err != nil {
		t.Fatal(err)
	}
	return total, released
}

func requireDependencyRuns(t *testing.T, f runFixture, issue service.Issue, n int) {
	t.Helper()
	if total, released := dependencyRunCount(t, f, issue); total != n || released != n {
		t.Fatalf("runs total=%d dependency=%d, want %d of each", total, released, n)
	}
}

func TestRunTokenIssueDependencyRelease(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	dependent, blocker := f.createRunIssue(t, "todo"), f.createRunIssue(t, "todo")
	bundle := f.mustClaim(t, f.seedRun(t, dependent.ID))
	principal, err := f.runs.AuthenticateRunToken(ctx, bundle.RunToken)
	if err != nil {
		t.Fatal(err)
	}
	runCtx := service.WithRunPrincipal(ctx, principal, bundle.RunToken)
	if err := f.issues.AddDependency(runCtx, f.ws, dependent.Identifier, blocker.Identifier); err != nil {
		t.Fatal(err)
	}
	if _, err := f.issues.Create(runCtx, f.ws, service.Actor{Type: "agent", ID: f.agent}, service.IssueInput{
		Title: new("Non-leader child"), ParentID: new(pgconv.UUID(dependent.ID)), DependsOn: []string{blocker.Identifier},
	}); !errors.Is(err, service.ErrRunForbidden) {
		t.Fatalf("non-leader creating a child with a dependency = %v, want forbidden", err)
	}
	if _, err := f.runs.CancelRun(ctx, f.ws, bundle.Run.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.issues.RemoveDependency(runCtx, f.ws, dependent.Identifier, blocker.ID); !errors.Is(err, service.ErrRunTokenRevoked) {
		t.Fatalf("revoked run removing a dependency = %v, want revoked token", err)
	}
	if _, err := f.issues.Update(ctx, f.ws, dependent.Identifier, service.IssueInput{
		SetAssignee: true, Assignee: &service.Actor{Type: "agent", ID: f.agent},
	}); err != nil {
		t.Fatal(err)
	}
	if total, released := dependencyRunCount(t, f, dependent); total != 1 || released != 0 {
		t.Fatalf("runs total=%d dependency=%d, want only the cancelled source run", total, released)
	}
	if _, err := f.issues.Move(ctx, f.ws, blocker.Identifier, service.IssueMoveInput{StatusKey: "done"}); err != nil {
		t.Fatal(err)
	}
	released := f.claimCollaborationRun(t).Run
	if released.IssueID != dependent.ID || released.TriggerKind != "dependency" {
		t.Fatalf("claimed issue %s with trigger %q, want %s with dependency trigger", released.IssueID, released.TriggerKind, dependent.ID)
	}
}

func TestSquadLeaderCanSetChildDependencies(t *testing.T) {
	t.Parallel()
	f := newSquadChildrenFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	blocker := f.createRunIssue(t, "todo")
	if err := f.issues.AddDependency(f.leaderCtx, f.ws, f.child.Identifier, blocker.Identifier); err != nil {
		t.Fatal(err)
	}
	if err := f.issues.RemoveDependency(f.leaderCtx, f.ws, f.child.Identifier, blocker.ID); err != nil {
		t.Fatal(err)
	}
	child, err := f.issues.Create(f.leaderCtx, f.ws, f.leader, service.IssueInput{
		Title: new("Dependent child"), ParentID: new(pgconv.UUID(f.parent.ID)), DependsOn: []string{blocker.Identifier},
		SetAssignee: true, Assignee: &service.Actor{Type: "agent", ID: f.frontend.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	requireDependencyRuns(t, f.runFixture, child, 0)
	if _, err := f.issues.Move(ctx, f.ws, blocker.Identifier, service.IssueMoveInput{StatusKey: "done"}); err != nil {
		t.Fatal(err)
	}
	requireDependencyRuns(t, f.runFixture, child, 1)
}

func TestChiefOfStaffRunIssueDependencyScope(t *testing.T) {
	t.Parallel()
	f := newMultiAgentSquadFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	chief, err := f.agents.EnsureChiefOfStaff(ctx, f.ws, f.owner)
	if err != nil {
		t.Fatal(err)
	}
	bundle := claimAssignedIssue(t, f, chief.ID)
	principal, err := f.runs.AuthenticateRunToken(ctx, bundle.RunToken)
	if err != nil {
		t.Fatal(err)
	}
	runCtx := service.WithRunPrincipal(ctx, principal, bundle.RunToken)
	target, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Another issue")})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.issues.AddDependency(runCtx, f.ws, target.Identifier, bundle.Issue.Identifier); err != nil {
		t.Fatal(err)
	}
	blockerID := bundle.Run.IssueID
	chats := service.NewChatService(f.pool, f.q, statusClock, f.runs)
	chat, err := chats.Create(ctx, f.ws, f.owner, service.CreateChatInput{AgentID: chief.ID})
	if err != nil {
		t.Fatal(err)
	}
	sent, err := chats.SendMessage(ctx, f.ws, f.owner, chat.ID, service.SendChatMessageInput{Body: "Hello"})
	if err != nil {
		t.Fatal(err)
	}
	bundle = f.claimByRunID(t, sent.Run.ID)
	principal, err = f.runs.AuthenticateRunToken(ctx, bundle.RunToken)
	if err != nil {
		t.Fatal(err)
	}
	chatCtx := service.WithRunPrincipal(ctx, principal, bundle.RunToken)
	if err := f.issues.RemoveDependency(chatCtx, f.ws, target.Identifier, blockerID); !errors.Is(err, service.ErrRunForbidden) {
		t.Fatalf("chief of staff chat run removing a dependency = %v, want forbidden", err)
	}
}

func TestIssueDependencyRelease(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	b, c := f.createRunIssue(t, "todo"), f.createRunIssue(t, "todo")
	d := createWaitingIssue(t, f, b.Identifier, c.ID.String())
	if d.WaitingCount != 2 {
		t.Fatalf("create waiting count = %d", d.WaitingCount)
	}
	requireDependencyRuns(t, f, d, 0)
	setStatus := func(ref, status string) error {
		_, err := f.issues.Update(ctx, f.ws, ref, service.IssueInput{StatusKey: &status})
		return err
	}
	if err := setStatus(b.Identifier, "done"); err != nil {
		t.Fatal(err)
	}
	after, err := f.issues.Get(ctx, f.ws, d.Identifier)
	if err != nil || after.WaitingCount != 1 {
		t.Fatalf("after one completion: waiting=%d, err=%v", after.WaitingCount, err)
	}
	requireDependencyRuns(t, f, d, 0)
	if err := setStatus(b.Identifier, "todo"); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for _, ref := range []string{b.Identifier, c.Identifier} {
		wg.Go(func() {
			if err := setStatus(ref, "done"); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	requireDependencyRuns(t, f, d, 1)
	if _, err := f.pool.Exec(ctx, "UPDATE runs SET status='completed' WHERE workspace_id=$1 AND issue_id=$2", f.ws, d.ID); err != nil {
		t.Fatal(err)
	}
	for _, status := range []string{"todo", "done"} {
		if err := setStatus(c.Identifier, status); err != nil {
			t.Fatal(err)
		}
	}
	requireDependencyRuns(t, f, d, 1)
}

func TestIssueDependencyConcurrentCycle(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	a, b := f.createRunIssue(t, "todo"), f.createRunIssue(t, "todo")
	workspace, err := service.NewWorkspaceService(f.pool, f.q, statusClock).Create(ctx, f.owner,
		service.CreateWorkspaceInput{Name: "Second Workspace", Slug: "second-workspace"})
	if err != nil {
		t.Fatal(err)
	}
	external, err := f.issues.Create(ctx, workspace.ID, f.actor, service.IssueInput{Title: new("External issue")})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.issues.AddDependency(ctx, f.ws, a.Identifier, external.ID.String()); err == nil {
		t.Fatal("accepted a dependency outside this workspace")
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	tx, pid := f.lockRunTestRow(t, ctx, "SELECT pg_backend_pid() FROM workspaces WHERE id=$1 AND id=$2 FOR UPDATE", f.ws)
	start := make(chan struct{})
	results := make(chan error, 2)
	for _, pair := range [][2]string{{a.Identifier, b.Identifier}, {b.Identifier, a.Identifier}} {
		go func() {
			<-start
			results <- f.issues.AddDependency(ctx, f.ws, pair[0], pair[1])
		}()
	}
	close(start)
	f.waitRunLock(t, ctx, pid, 2)
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	first, second := <-results, <-results
	if !(first == nil && errors.Is(second, service.ErrDependencyCycle) || second == nil && errors.Is(first, service.ErrDependencyCycle)) {
		t.Fatalf("concurrent adds = %v, %v", first, second)
	}
}

func TestIssueDependencyCancelledThenRemoved(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	blocker := f.createRunIssue(t, "todo")
	d := createWaitingIssue(t, f, blocker.Identifier)
	if _, err := f.issues.Move(ctx, f.ws, blocker.Identifier, service.IssueMoveInput{StatusKey: "cancelled"}); err != nil {
		t.Fatal(err)
	}
	after, err := f.issues.Get(ctx, f.ws, d.Identifier)
	if err != nil || after.WaitingCount != 1 || !after.HasCancelledBlocker {
		t.Fatalf("after cancellation: %+v, %v", after, err)
	}
	requireDependencyRuns(t, f, d, 0)
	if err := f.issues.RemoveDependency(ctx, f.ws, d.Identifier, blocker.ID); err != nil {
		t.Fatal(err)
	}
	requireDependencyRuns(t, f, d, 1)
}

func TestIssueDependencySweeperCatchUp(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	blocker := f.createRunIssue(t, "todo")
	d := createWaitingIssue(t, f, blocker.Identifier)
	// Simulate exiting after changing the blocker and before checking dependents.
	if _, err := f.pool.Exec(t.Context(), "UPDATE issues SET status_key='done' WHERE workspace_id=$1 AND id=$2", f.ws, blocker.ID); err != nil {
		t.Fatal(err)
	}
	sweeper := service.NewRunSweeper(f.runs, service.NewRuntimeService(f.pool, f.q, statusClock), nil, 5*time.Millisecond, time.Minute)
	done := sweeper.Start(t.Context())
	t.Cleanup(func() { <-done })
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if total, _ := dependencyRunCount(t, f, d); total != 0 {
			requireDependencyRuns(t, f, d, 1)
			if f.listIssueRuns(t, d.ID)[0].AppUserID.Valid {
				t.Fatal("dependency sweep used the issue creator's personal app identity")
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("sweeper did not release the held issue")
}

func TestIssueDependencyDeleteBlocker(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	blocker := f.createRunIssue(t, "cancelled")
	d := createWaitingIssue(t, f, blocker.Identifier)
	requireDependencyRuns(t, f, d, 0)
	if err := f.issues.Delete(ctx, f.ws, blocker.Identifier, f.actor, "owner"); err != nil {
		t.Fatal(err)
	}
	links, err := f.issues.Dependencies(ctx, f.ws, d.Identifier)
	if err != nil || len(links.WaitingOn) != 0 {
		t.Fatalf("dependencies after delete = %+v, %v", links, err)
	}
	requireDependencyRuns(t, f, d, 1)
}

func TestIssueDependencyHeldWorkflowKeepsStepInstructions(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	flow := workflowInput("Dependency workflow", "in_progress")
	for i := range flow.Steps {
		if flow.Steps[i].StatusKey == "in_progress" {
			flow.Steps[i].Handler = service.StepHandler{Type: "agent", ID: &f.agent}
			flow.Steps[i].Instructions = "Verify the release"
		}
	}
	wf := f.create(t, flow)
	project, err := service.NewProjectService(f.pool, f.q, statusClock, nil).Create(ctx, f.ws, f.owner, service.ProjectInput{Name: new("Release")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.SwitchProjectWorkflow(ctx, f.ws, project.ID, "owner", &wf.ID, nil); err != nil {
		t.Fatal(err)
	}
	blocker := f.createRunIssue(t, "todo")
	dependent, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
		Title: new("Workflow dependent"), ProjectID: new(pgconv.UUID(project.ID)),
		DependsOn: []string{blocker.Identifier},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.issues.Move(ctx, f.ws, dependent.Identifier, service.IssueMoveInput{StatusKey: "in_progress"}); err != nil {
		t.Fatal(err)
	}
	requireDependencyRuns(t, f, dependent, 0)
	if _, err := f.issues.Move(ctx, f.ws, blocker.Identifier, service.IssueMoveInput{StatusKey: "done"}); err != nil {
		t.Fatal(err)
	}
	requireDependencyRuns(t, f, dependent, 1)
	var step, instructions string
	err = f.pool.QueryRow(ctx, "SELECT workflow_step, trigger_context->>'step_instructions' FROM runs WHERE workspace_id=$1 AND issue_id=$2", f.ws, dependent.ID).Scan(&step, &instructions)
	if err != nil || step != "in_progress" || instructions != "Verify the release" {
		t.Fatalf("released workflow step=%q instructions=%q error=%v", step, instructions, err)
	}
}

func TestIssueDependenciesReportHeldStart(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	blocker := f.createRunIssue(t, "todo")
	held := createWaitingIssue(t, f, blocker.Identifier)
	deps, err := f.issues.Dependencies(ctx, f.ws, held.Identifier)
	if err != nil || !deps.StartHeld {
		t.Fatalf("agent assignee waiting on a blocker: start_held=%v, err=%v", deps.StartHeld, err)
	}
	unassigned, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("No assignee"), DependsOn: []string{blocker.Identifier}})
	if err != nil {
		t.Fatal(err)
	}
	deps, err = f.issues.Dependencies(ctx, f.ws, unassigned.Identifier)
	if err != nil || deps.StartHeld {
		t.Fatalf("unassigned issue: start_held=%v, err=%v", deps.StartHeld, err)
	}
	backlog := "backlog"
	if _, err := f.issues.Update(ctx, f.ws, held.Identifier, service.IssueInput{StatusKey: &backlog}); err != nil {
		t.Fatal(err)
	}
	deps, err = f.issues.Dependencies(ctx, f.ws, held.Identifier)
	if err != nil || deps.StartHeld {
		t.Fatalf("held issue moved to backlog: start_held=%v, err=%v", deps.StartHeld, err)
	}
}
