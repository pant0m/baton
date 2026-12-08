package service_test

import (
	"errors"
	"strings"
	"testing"

	"baton/server/internal/service"
	"baton/server/pkg/db/pgconv"
)

func TestStateConflictMessagesIncludeStateIDsAndNextStep(t *testing.T) {
	t.Parallel()
	t.Run("run not retryable when running", func(t *testing.T) {
		f := newRunFixture(t)
		issue := f.createRunIssue(t, "todo")
		runID := f.seedRun(t, issue.ID)
		if _, err := f.pool.Exec(t.Context(), "UPDATE runs SET status = 'running' WHERE id = $1", runID); err != nil {
			t.Fatal(err)
		}
		_, err := f.runs.RetryRun(t.Context(), f.ws, f.actor, runID)
		if !errors.Is(err, service.ErrRunNotRetryable) {
			t.Fatalf("err = %v, want ErrRunNotRetryable", err)
		}
		for _, want := range []string{runID.String(), "running", "baton run cancel " + runID.String()} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("err = %q, missing %q", err.Error(), want)
			}
		}
	})

	t.Run("run already retried names retry run ID", func(t *testing.T) {
		f := newRunFixture(t)
		issue := f.createRunIssue(t, "todo")
		original := f.seedRun(t, issue.ID)
		if _, err := f.pool.Exec(t.Context(), "UPDATE runs SET status = 'failed' WHERE id = $1", original); err != nil {
			t.Fatal(err)
		}
		retry, err := f.runs.RetryRun(t.Context(), f.ws, f.actor, original)
		if err != nil {
			t.Fatal(err)
		}
		_, err = f.runs.RetryRun(t.Context(), f.ws, f.actor, original)
		if !errors.Is(err, service.ErrRunAlreadyRetried) {
			t.Fatalf("err = %v, want ErrRunAlreadyRetried", err)
		}
		for _, want := range []string{original.String(), retry.ID.String(), "baton run show " + retry.ID.String()} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("err = %q, missing %q", err.Error(), want)
			}
		}
	})

	t.Run("issue already has an unfinished run names active run ID", func(t *testing.T) {
		f := newRunFixture(t)
		issue := f.createRunIssue(t, "todo")
		failedRun := f.seedRun(t, issue.ID)
		if _, err := f.pool.Exec(t.Context(), "UPDATE runs SET status = 'failed' WHERE id = $1", failedRun); err != nil {
			t.Fatal(err)
		}
		activeRun := f.seedRun(t, issue.ID)
		_, err := f.runs.RetryRun(t.Context(), f.ws, f.actor, failedRun)
		if !errors.Is(err, service.ErrIssueRunAlreadyActive) {
			t.Fatalf("err = %v, want ErrIssueRunAlreadyActive", err)
		}
		for _, want := range []string{activeRun.String(), "queued", "baton run cancel " + activeRun.String()} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("err = %q, missing %q", err.Error(), want)
			}
		}
	})

	t.Run("wakeup no longer pending names wakeup ID and status", func(t *testing.T) {
		f := newRunFixture(t)
		ctx := service.WithMemberActor(t.Context(), f.owner)
		issue := f.createRunIssue(t, "todo")
		wakeups := service.NewWakeupService(f.pool, f.q, f.runs, statusClock, nil)
		delay := 15
		w, err := wakeups.CreateForIssue(ctx, f.ws, issue.Identifier, f.actor, service.CreateIssueWakeupInput{
			DelayMinutes: &delay,
			Prompt:       "Check later",
			AgentID:      &f.agent,
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := wakeups.Update(ctx, f.ws, w.ID, f.actor, service.UpdateWakeupInput{Status: new("cancelled")}); err != nil {
			t.Fatal(err)
		}
		_, err = wakeups.Update(ctx, f.ws, w.ID, f.actor, service.UpdateWakeupInput{Prompt: new("Too late")})
		if !errors.Is(err, service.ErrWakeupNotPending) {
			t.Fatalf("err = %v, want ErrWakeupNotPending", err)
		}
		for _, want := range []string{w.ID.String(), "cancelled"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("err = %q, missing %q", err.Error(), want)
			}
		}
	})

	t.Run("peer ask no longer pending names ask ID and status", func(t *testing.T) {
		f := newSquadChildrenFixture(t)
		ctx := service.WithMemberActor(t.Context(), f.owner)
		targetAgent, err := f.agents.Create(ctx, f.ws, f.owner, service.AgentInput{
			Name:      new("BoundPeer"),
			RuntimeID: new(pgconv.UUID(f.claim.RuntimeID)),
		})
		if err != nil {
			t.Fatal(err)
		}
		peerAsks := service.NewPeerAskService(f.pool, f.q, f.runs, statusClock)
		created, err := peerAsks.Ask(f.leaderCtx, f.ws, f.parent.Identifier, service.CreatePeerAskInput{
			TargetAgentID: targetAgent.ID,
			Body:          "Can you check schema?",
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := peerAsks.Cancel(ctx, f.ws, f.parent.Identifier, created.PeerAsk.ID, f.actor); err != nil {
			t.Fatal(err)
		}
		_, err = peerAsks.Cancel(ctx, f.ws, f.parent.Identifier, created.PeerAsk.ID, f.actor)
		if !errors.Is(err, service.ErrPeerAskNotPending) {
			t.Fatalf("err = %v, want ErrPeerAskNotPending", err)
		}
		for _, want := range []string{created.PeerAsk.ID.String(), "cancelled", "re-read"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("err = %q, missing %q", err.Error(), want)
			}
		}
	})

	t.Run("dependency cycle names both issues and next step", func(t *testing.T) {
		f := newRunFixture(t)
		ctx := service.WithMemberActor(t.Context(), f.owner)
		first, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("First")})
		if err != nil {
			t.Fatal(err)
		}
		second, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Second")})
		if err != nil {
			t.Fatal(err)
		}
		if err := f.issues.AddDependency(ctx, f.ws, first.Identifier, second.Identifier); err != nil {
			t.Fatal(err)
		}
		err = f.issues.AddDependency(ctx, f.ws, second.Identifier, first.Identifier)
		if !errors.Is(err, service.ErrDependencyCycle) {
			t.Fatalf("err = %v, want ErrDependencyCycle", err)
		}
		for _, want := range []string{first.Identifier, second.Identifier, "baton issue dependency list"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("err = %q, missing %q", err.Error(), want)
			}
		}
	})

	t.Run("workflow step moved instructs agent to re-read issue", func(t *testing.T) {
		f := newSquadChildrenFixture(t)
		ctx := service.WithMemberActor(t.Context(), f.owner)
		if _, err := f.pool.Exec(ctx, "UPDATE runs SET workflow_step = 'in_progress' WHERE workspace_id = $1 AND issue_id = $2 AND agent_id = $3", f.ws, f.parent.ID, f.agent); err != nil {
			t.Fatal(err)
		}
		if _, err := f.pool.Exec(ctx, "UPDATE issues SET status_key = 'todo' WHERE workspace_id = $1 AND id = $2", f.ws, f.parent.ID); err != nil {
			t.Fatal(err)
		}
		// Reassigning child triggers issue_handoff.go parent workflow_step check; also check sentinel text.
		_, err := f.issues.Update(f.leaderCtx, f.ws, f.child.Identifier, service.IssueInput{
			SetAssignee: true,
			Assignee:    &service.Actor{Type: "agent", ID: f.frontend.ID},
		})
		if !errors.Is(err, service.ErrWorkflowStepMoved) {
			t.Fatalf("err = %v, want ErrWorkflowStepMoved", err)
		}
		for _, want := range []string{"in_progress", "todo", "re-read", "baton issue get"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("err = %q, missing %q", err.Error(), want)
			}
		}
	})

	t.Run("archived project names project and restore command", func(t *testing.T) {
		f := newRunFixture(t)
		ctx := service.WithMemberActor(t.Context(), f.owner)
		projects := service.NewProjectService(f.pool, f.q, statusClock, nil)
		proj, err := projects.Create(ctx, f.ws, f.owner, service.ProjectInput{Name: new("Legacy Migration")})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := projects.Archive(ctx, f.ws, proj.ID, f.owner, service.RoleOwner); err != nil {
			t.Fatal(err)
		}
		_, err = f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
			Title:     new("New work"),
			ProjectID: new(pgconv.UUID(proj.ID)),
		})
		if !errors.Is(err, service.ErrProjectArchived) {
			t.Fatalf("err = %v, want ErrProjectArchived", err)
		}
		for _, want := range []string{"Legacy Migration", proj.ID.String(), "baton project restore " + proj.ID.String()} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("err = %q, missing %q", err.Error(), want)
			}
		}
	})
}
