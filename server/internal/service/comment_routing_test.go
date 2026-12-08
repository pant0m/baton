package service_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"baton/server/internal/service"
	"baton/server/pkg/db/pgconv"
	"baton/server/pkg/protocol"
)

func mentionRunTarget(kind string, id uuid.UUID) string {
	return fmt.Sprintf("[@Target](mention://%s/%s)", kind, id)
}

func TestCommentRoutingBusyActionsReplayAndFrozenInputs(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := t.Context()
	comments := service.NewCommentService(f.pool, f.q, statusClock, service.CommentHooks{})
	comments.Runs = f.runs
	issue := f.createRunIssue(t, "todo")
	mention := mentionRunTarget("agent", f.agent)
	post := func(body, op, action string, target *uuid.UUID) (service.CreateCommentResult, error) {
		var actions map[uuid.UUID]service.BusyRunAction
		if action != "" {
			actions = map[uuid.UUID]service.BusyRunAction{f.agent: {Action: action, TargetRunID: target}}
		}
		return comments.CreateWithRouting(ctx, f.ws, issue.Identifier, f.actor, service.CreateCommentInput{Body: body, ClientOpID: op, BusyActions: actions})
	}
	first, err := post(mention+" first", "first", "", nil)
	if err != nil || len(first.TriggeredRuns) != 1 || len(first.RunInputs) != 1 || first.RunInputs[0].Kind != "initial_comment" {
		t.Fatalf("first = %+v, %v", first, err)
	}
	run := first.TriggeredRuns[0].ID
	second, err := post(mention+" second", "second", "", nil)
	if err != nil || second.TriggeredRuns[0].ID != run || second.RunInputs[0].Kind != "coalesced_comment" {
		t.Fatalf("second = %+v, %v", second, err)
	}
	if replay, err := post(mention+" second", "second", "", nil); err != nil || !replay.Replayed || replay.Comment.ID != second.Comment.ID || replay.RunInputs[0].ID != second.RunInputs[0].ID {
		t.Fatalf("replay = %+v, %v", replay, err)
	}
	if _, err := post(mention+" changed", "second", "", nil); !errors.Is(err, service.ErrClientOpConflict) {
		t.Fatal(err)
	}
	f.runs.MaxClaimBundleBytes = 1
	if bundle, err := f.runs.Claim(ctx, f.ws, f.owner, f.claim); err == nil || bundle != nil {
		t.Fatalf("oversized bundle = %v, %v", bundle, err)
	}
	f.runs.MaxClaimBundleBytes = protocol.MaxClaimBundleBytes
	bundle := f.claimCollaborationRun(t)
	if bundle.Run.ID != run || len(bundle.Inputs) != 2 || bundle.Inputs[0].ID != first.RunInputs[0].ID || bundle.Inputs[1].ID != second.RunInputs[0].ID {
		t.Fatalf("bundle = %+v", bundle)
	}
	if _, err := post(mention+" queue", "resubmit", "", nil); !errors.Is(err, service.ErrBusyRunsRequireAction) {
		t.Fatal(err)
	}
	if _, err := post(mention+" claimed", "claimed", "steer", &run); !errors.Is(err, service.ErrRunNotSteerable) {
		t.Fatal(err)
	}
	f.startSteerable(t, run)
	ignored, err := post(mention+" ignore", "ignore", "ignore", nil)
	if err != nil || len(ignored.RunInputs) != 0 {
		t.Fatalf("ignore = %+v, %v", ignored, err)
	}
	steered, err := post(mention+" live", "live", "steer", &run)
	if err != nil || len(steered.RunInputs) != 1 || steered.RunInputs[0].Kind != "steer_comment" {
		t.Fatalf("steer = %+v, %v", steered, err)
	}
	heartbeat, err := f.runs.HeartbeatRun(ctx, f.ws, f.owner, run, protocol.RunHeartbeatRequest{RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation})
	if err != nil || len(heartbeat.PendingInputs) != 1 || heartbeat.PendingInputs[0].ID != steered.RunInputs[0].ID {
		t.Fatalf("heartbeat = %+v, %v", heartbeat, err)
	}
	followup, err := post(mention+" queue", "resubmit", "queue", nil)
	if err != nil || len(followup.RunInputs) != 1 || followup.RunInputs[0].Kind != "followup_comment" {
		t.Fatalf("followup = %+v, %v", followup, err)
	}
	queued := followup.TriggeredRuns[0].ID
	next, err := post(mention+" next", "next", "queue", nil)
	if err != nil || next.TriggeredRuns[0].ID != queued {
		t.Fatalf("next = %+v, %v", next, err)
	}
	restarted, err := post(mention+" restart", "restart", "restart", &run)
	if err != nil || restarted.TriggeredRuns[0].ID != queued || restarted.TriggeredRuns[0].TriggerKind != "restart" {
		t.Fatalf("restart = %+v, %v", restarted, err)
	}
	old, err := f.runs.ListInputs(ctx, f.ws, run)
	if err != nil || old[len(old)-1].Status != "superseded" {
		t.Fatalf("old inputs = %+v, %v", old, err)
	}
	if _, err := post(mention+" stale", "stale", "restart", &run); !errors.Is(err, service.ErrBusyRunStateChanged) {
		t.Fatal(err)
	}
	claimed := f.claimCollaborationRun(t)
	want := []uuid.UUID{followup.RunInputs[0].ID, next.RunInputs[0].ID, restarted.RunInputs[0].ID}
	got := make([]uuid.UUID, 0, len(claimed.Inputs))
	for _, input := range claimed.Inputs {
		got = append(got, input.ID)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("restart bundle inputs = %v, want %v", got, want)
	}
}

func TestCommentRoutingReadsBacklogAfterIssueLock(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	issue := f.createRunIssue(t, "todo")
	comments := service.NewCommentService(f.pool, f.q, statusClock, service.CommentHooks{})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	tx, pid := f.lockRunTestRow(t, ctx, "SELECT pg_backend_pid() FROM issues WHERE workspace_id=$1 AND id=$2 FOR UPDATE", issue.ID)
	type result struct {
		out service.CreateCommentResult
		err error
	}
	done := make(chan result, 1)
	go func() {
		out, err := comments.CreateWithRouting(ctx, f.ws, issue.Identifier, f.actor, service.CreateCommentInput{Body: mentionRunTarget("agent", f.agent)})
		done <- result{out, err}
	}()
	f.waitRunLock(t, ctx, pid, 1)
	if _, err := tx.Exec(ctx, "UPDATE issues SET status_key='backlog' WHERE workspace_id=$1 AND id=$2", f.ws, issue.ID); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	got := <-done
	if got.err != nil || len(got.out.TriggeredRuns) != 0 {
		t.Fatalf("backlog result = %+v", got)
	}
}

func TestCommentAndClaimSerializeOnAgent(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	issue := f.createRunIssue(t, "todo")
	comments := service.NewCommentService(f.pool, f.q, statusClock, service.CommentHooks{})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	body := mentionRunTarget("agent", f.agent)
	if _, err := comments.Create(ctx, f.ws, issue.Identifier, f.actor, service.CreateCommentInput{Body: body + " one"}); err != nil {
		t.Fatal(err)
	}
	tx, pid := f.lockRunTestRow(t, ctx, "SELECT pg_backend_pid() FROM agents WHERE workspace_id=$1 AND id=$2 FOR UPDATE", f.agent)
	posted := make(chan error, 1)
	go func() {
		_, err := comments.Create(ctx, f.ws, issue.Identifier, f.actor, service.CreateCommentInput{Body: body + " two"})
		posted <- err
	}()
	f.waitRunLock(t, ctx, pid, 1)
	claiming := f.claimAsync(ctx)
	f.waitRunLock(t, ctx, pid, 2)
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-posted; err != nil {
		t.Fatal(err)
	}
	got := <-claiming
	if got.err != nil || got.bundle == nil || len(got.bundle.Inputs) != 2 || got.bundle.Inputs[1].Body != body+" two" {
		t.Fatalf("claim = %+v, %v", got.bundle, got.err)
	}
}

func TestCommentGuestSquadDedupAndSameLeaderIsolation(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := t.Context()
	issue, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
		Title:       new("Owned run issue"),
		StatusKey:   new("todo"),
		SetAssignee: true,
		Assignee:    &f.actor,
	})
	if err != nil {
		t.Fatal(err)
	}
	squads := service.NewSquadService(f.pool, f.q, statusClock)
	alpha := createTestSquad(t, squads, f.ws, f.owner, f.agent, "Alpha", nil)
	beta := createTestSquad(t, squads, f.ws, f.owner, f.agent, "Beta", nil)
	comments := service.NewCommentService(f.pool, f.q, statusClock, service.CommentHooks{})
	post := func(body string) service.CreateCommentResult {
		t.Helper()
		out, err := comments.CreateWithRouting(ctx, f.ws, issue.Identifier, f.actor, service.CreateCommentInput{Body: body})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if note := post("/note " + mentionRunTarget("squad", alpha.ID)); len(note.TriggeredRuns) != 0 {
		t.Fatal(note)
	}
	if human := post(mentionRunTarget("member", f.owner)); len(human.TriggeredRuns) != 0 {
		t.Fatal(human)
	}
	a := post(mentionRunTarget("agent", f.agent) + " " + mentionRunTarget("squad", alpha.ID) + " " + mentionRunTarget("squad", beta.ID))
	if len(a.TriggeredRuns) != 1 || a.TriggeredRuns[0].SquadID.Bytes != alpha.ID || !a.TriggeredRuns[0].IsGuest || a.RunInputs[0].SquadRole != "leader" {
		t.Fatal(a)
	}
	b := post(mentionRunTarget("squad", beta.ID))
	if len(b.TriggeredRuns) != 1 || b.TriggeredRuns[0].ID == a.TriggeredRuns[0].ID || b.TriggeredRuns[0].SquadID.Bytes != beta.ID {
		t.Fatal(b)
	}
	reply, err := comments.CreateWithRouting(ctx, f.ws, issue.Identifier, f.actor, service.CreateCommentInput{Body: "human-only thread", ReplyToID: &a.Comment.ID})
	if err != nil || len(reply.TriggeredRuns) != 0 {
		t.Fatalf("human-only reply = %+v, %v", reply, err)
	}
	bundle := f.claimCollaborationRun(t)
	token, err := f.runs.AuthenticateRunToken(ctx, bundle.RunToken)
	if err != nil || !token.IsGuest || bundle.Squad == nil || !bundle.Squad.IsGuest {
		t.Fatalf("guest = %+v, %+v, %v", token, bundle.Squad, err)
	}
	if _, err := f.issues.Move(service.WithRunPrincipal(ctx, token, bundle.RunToken), f.ws, issue.Identifier, service.IssueMoveInput{StatusKey: "in_progress"}); !errors.Is(err, service.ErrRunForbidden) {
		t.Fatal(err)
	}
}

func TestReverseMentionOrderAcrossIssuesDoesNotDeadlock(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	first := f.createRunIssue(t, "todo")
	second := f.createRunIssue(t, "todo")
	other := createSquadAgent(t, f.agents, f.ws, f.owner, "Other recipient")
	comments := service.NewCommentService(f.pool, f.q, statusClock, service.CommentHooks{})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	a, b := mentionRunTarget("agent", f.agent), mentionRunTarget("agent", other.ID)
	tx, pid := f.lockRunTestRow(t, ctx, "SELECT pg_backend_pid() FROM agents WHERE workspace_id=$1 AND id=$2 FOR UPDATE", f.agent)
	done := make(chan error, 2)
	for _, in := range []struct{ ref, body string }{{first.Identifier, a + " " + b}, {second.Identifier, b + " " + a}} {
		go func() {
			out, err := comments.CreateWithRouting(ctx, f.ws, in.ref, f.actor, service.CreateCommentInput{Body: in.body})
			if err == nil && len(out.RunInputs) != 2 {
				err = fmt.Errorf("only %d inputs routed", len(out.RunInputs))
			}
			done <- err
		}()
	}
	f.waitRunLock(t, ctx, pid, 2)
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
}

func TestIssueWorkflowRunSnapshotsAndMoveFences(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	reviewer, err := f.agents.Create(ctx, f.ws, f.owner, service.AgentInput{Name: new("Reviewer"), RuntimeID: new(pgconv.UUID(f.claim.RuntimeID))})
	if err != nil {
		t.Fatal(err)
	}
	in := workflowInput("Auto handoff", "backlog", "in_progress", "in_review", "blocked")
	for i := range in.Steps {
		step := &in.Steps[i]
		switch step.StatusKey {
		case "todo":
			step.Handler = service.StepHandler{Type: "agent", ID: &f.agent}
		case "in_progress", "in_review":
			step.Handler = service.StepHandler{Type: "agent", ID: &reviewer.ID}
			step.Instructions = "Review before advancing"
		}
	}
	wf := f.create(t, in)
	projects := service.NewProjectService(f.pool, f.q, statusClock, nil)
	project, err := projects.Create(ctx, f.ws, f.owner, service.ProjectInput{Name: new("Workflow project")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.SwitchProjectWorkflow(ctx, f.ws, project.ID, "owner", &wf.ID, nil); err != nil {
		t.Fatal(err)
	}
	projectID := pgconv.UUID(project.ID)
	issue, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Workflow issue"), StatusKey: new("backlog"), ProjectID: &projectID})
	if err != nil {
		t.Fatal(err)
	}
	for _, status := range []string{"done", "cancelled", "todo"} {
		if _, err := f.issues.Move(ctx, f.ws, issue.Identifier, service.IssueMoveInput{StatusKey: status}); err != nil {
			t.Fatal(err)
		}
		rows, _, err := f.runs.List(ctx, f.ws, service.RunListInput{})
		if err != nil {
			t.Fatal(err)
		}
		if status == "todo" {
			if len(rows) != 1 {
				t.Fatalf("todo runs = %v", rows)
			}
			break
		}
		if len(rows) != 0 {
			t.Fatalf("%s runs = %v", status, rows)
		}
		if _, err := f.issues.Move(ctx, f.ws, issue.Identifier, service.IssueMoveInput{StatusKey: "backlog"}); err != nil {
			t.Fatal(err)
		}
	}
	first := f.claimCollaborationRun(t)
	if first.WorkflowStep == nil || first.WorkflowStep.WorkflowID != wf.ID || first.WorkflowStep.StatusKey != "todo" {
		t.Fatalf("workflow snapshot = %+v", first.WorkflowStep)
	}
	token, err := f.runs.AuthenticateRunToken(ctx, first.RunToken)
	if err != nil {
		t.Fatal(err)
	}
	runCtx := service.WithRunPrincipal(ctx, token, first.RunToken)
	moved, err := f.issues.Move(runCtx, f.ws, issue.Identifier, service.IssueMoveInput{StatusKey: "in_progress"})
	if err != nil || moved.Issue.AssigneeID.Bytes != reviewer.ID {
		t.Fatalf("autonomous handoff = %+v, %v", moved, err)
	}
	if _, err := f.issues.Move(runCtx, f.ws, issue.Identifier, service.IssueMoveInput{StatusKey: "blocked"}); !errors.Is(err, service.ErrWorkflowStepMoved) {
		t.Fatal(err)
	}
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, first.Run.ID, f.finishRequest("completed", "")); err != nil {
		t.Fatal(err)
	}
	next := f.claimCollaborationRun(t)
	if next.Run.AgentID != reviewer.ID || next.WorkflowStep == nil || next.WorkflowStep.Instructions != "Review before advancing" {
		t.Fatalf("next = %+v", next)
	}
	nextToken, err := f.runs.AuthenticateRunToken(ctx, next.RunToken)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.issues.Move(service.WithRunPrincipal(ctx, nextToken, next.RunToken), f.ws, issue.Identifier, service.IssueMoveInput{StatusKey: "in_review"}); err != nil {
		t.Fatal(err)
	}
	rows, _, err := f.runs.List(ctx, f.ws, service.RunListInput{})
	if err != nil || len(rows) != 2 {
		t.Fatalf("self start produced another run: %v, %v", rows, err)
	}
	defaultReview := f.createRunIssue(t, "in_review")
	if rows := f.listIssueRuns(t, defaultReview.ID); len(rows) != 0 {
		t.Fatalf("default review queued %+v", rows)
	}
	customReview, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Custom review"), StatusKey: new("in_review"), ProjectID: &projectID})
	if err != nil {
		t.Fatal(err)
	}
	if rows := f.listIssueRuns(t, customReview.ID); len(rows) != 1 || rows[0].AgentID != reviewer.ID {
		t.Fatalf("custom review queued %+v", rows)
	}

}

func TestMoveAndWorkflowSwitchSerializeAtStepEntry(t *testing.T) {
	t.Parallel()
	for _, switchFirst := range []bool{false, true} {
		t.Run(map[bool]string{false: "move first", true: "switch first"}[switchFirst], func(t *testing.T) {
			f := newRunFixture(t)
			setup := service.WithMemberActor(t.Context(), f.owner)
			replacement := createSquadAgent(t, f.agents, f.ws, f.owner, "New workflow handler")
			createWorkflow := func(name string, agent uuid.UUID) service.Workflow {
				input := workflowInput(name, "in_progress")
				for i := range input.Steps {
					if input.Steps[i].StatusKey == "in_progress" {
						input.Steps[i].Handler = service.StepHandler{Type: "agent", ID: &agent}
					}
				}
				return f.create(t, input)
			}
			old, newWF := createWorkflow("Original", f.agent), createWorkflow("Replacement", replacement.ID)
			projects := service.NewProjectService(f.pool, f.q, statusClock, nil)
			project, err := projects.Create(setup, f.ws, f.owner, service.ProjectInput{Name: new("Project")})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := f.SwitchProjectWorkflow(setup, f.ws, project.ID, "owner", &old.ID, nil); err != nil {
				t.Fatal(err)
			}
			issue, err := f.issues.Create(setup, f.ws, f.actor, service.IssueInput{Title: new("Card"), ProjectID: new(pgconv.UUID(project.ID))})
			if err != nil {
				t.Fatal(err)
			}
			// Only the serialization below is timed, so fixture setup under
			// parallel database load cannot eat into the lock waits.
			ctx, cancel := context.WithTimeout(setup, 10*time.Second)
			defer cancel()
			tx, err := f.pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback(context.Background())
			var pid int
			if err := tx.QueryRow(ctx, "SELECT pg_backend_pid() FROM workspaces WHERE id=$1 FOR UPDATE", f.ws).Scan(&pid); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 2)
			move := func() {
				_, err := f.issues.Move(ctx, f.ws, issue.Identifier, service.IssueMoveInput{StatusKey: "in_progress"})
				done <- err
			}
			change := func() { _, err := f.SwitchProjectWorkflow(ctx, f.ws, project.ID, "owner", &newWF.ID, nil); done <- err }
			want, wf := f.agent, old.ID
			if switchFirst {
				move, change = change, move
				want, wf = replacement.ID, newWF.ID
			}
			go move()
			f.waitRunLock(t, ctx, pid, 1)
			go change()
			f.waitRunLock(t, ctx, pid, 2)
			if err := tx.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if err := <-done; err != nil {
					t.Fatal(err)
				}
			}
			rows := f.listIssueRuns(t, issue.ID)
			if len(rows) != 1 || rows[0].AgentID != want || !strings.Contains(string(rows[0].TriggerContext), wf.String()) {
				t.Fatalf("step entry = %+v", rows)
			}
		})
	}
}

func TestCommentThreadPrefersParentThenMostRecentAgent(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := t.Context()
	issue := f.createRunIssue(t, "todo")
	other := createSquadAgent(t, f.agents, f.ws, f.owner, "Other agent")
	comments := service.NewCommentService(f.pool, f.q, statusClock, service.CommentHooks{})
	post := func(actor service.Actor, body string, parent *uuid.UUID) service.CreateCommentResult {
		t.Helper()
		out, err := comments.CreateWithRouting(ctx, f.ws, issue.Identifier, actor, service.CreateCommentInput{Body: body, ReplyToID: parent})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	root := post(f.actor, "Topic", nil)
	first := post(service.Actor{Type: "agent", ID: f.agent}, "First agent", &root.Comment.ID)
	second := post(service.Actor{Type: "agent", ID: other.ID}, "Second agent", &root.Comment.ID)
	// Both agent replies have the same clock value. UUID order is the tie-break.
	expected := first
	if slices.Compare(first.Comment.ID[:], second.Comment.ID[:]) < 0 {
		expected = second
	}
	author := expected.Comment.AuthorID
	direct := post(f.actor, "Reply to first agent", &first.Comment.ID)
	if len(direct.TriggeredRuns) != 1 || direct.TriggeredRuns[0].AgentID != f.agent {
		t.Fatalf("parent route = %+v", direct)
	}
	fallback := post(f.actor, "Reply to human root", &root.Comment.ID)
	if len(fallback.TriggeredRuns) != 1 || fallback.TriggeredRuns[0].AgentID != author {
		t.Fatalf("thread route = %+v", fallback)
	}
	if _, err := f.agents.Archive(ctx, f.ws, author); err != nil {
		t.Fatal(err)
	}
	archived := post(f.actor, "Reply to archived agent", &expected.Comment.ID)
	if len(archived.RunInputs) != 0 {
		t.Fatalf("archived parent route = %+v", archived)
	}
}

func TestIssueSteerFallbackReplaysWithoutDuplicatingWork(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	issue := f.createRunIssue(t, "todo")
	comments := service.NewCommentService(f.pool, f.q, statusClock, service.CommentHooks{})
	runID := f.seedRun(t, issue.ID)
	f.mustClaim(t, runID)
	f.startSteerable(t, runID)
	in := service.CreateCommentInput{Body: mentionRunTarget("agent", f.agent) + " update", ClientOpID: "undelivered",
		BusyActions: map[uuid.UUID]service.BusyRunAction{f.agent: {Action: "steer", TargetRunID: &runID}}}
	sent, err := comments.CreateWithRouting(ctx, f.ws, issue.Identifier, f.actor, in)
	if err != nil || len(sent.RunInputs) != 1 {
		t.Fatalf("send = %+v, %v", sent, err)
	}
	inputID := sent.RunInputs[0].ID
	failed, err := f.runs.AckRunInput(ctx, f.ws, f.owner, runID, inputID, protocol.AckRunInputRequest{RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation, Status: "failed"})
	if err != nil || failed.Status != "failed" || failed.FallbackRunID != nil {
		t.Fatalf("failed ack = %+v, %v", failed, err)
	}
	copied, err := f.runs.FallbackFailedInput(ctx, f.ws, runID, inputID)
	if err != nil || copied.Input.Status != "fallback_queued" || copied.Input.FallbackRunID.Bytes != copied.Run.ID {
		t.Fatalf("fallback = %+v, %v", copied, err)
	}
	same, err := f.runs.FallbackFailedInput(ctx, f.ws, runID, inputID)
	if err != nil || same.Run.ID != copied.Run.ID {
		t.Fatalf("fallback replay = %+v, %v", same, err)
	}
	replay, err := comments.CreateWithRouting(ctx, f.ws, issue.Identifier, f.actor, in)
	if err != nil || !replay.Replayed || len(replay.TriggeredRuns) != 1 || replay.TriggeredRuns[0].ID != runID {
		t.Fatalf("comment replay = %+v, %v", replay, err)
	}
	inputs, err := f.runs.ListInputs(ctx, f.ws, copied.Run.ID)
	if err != nil || len(inputs) != 1 || inputs[0].SourceCommentID.Bytes != sent.Comment.ID || inputs[0].Kind != "followup_comment" {
		t.Fatalf("copied input = %+v, %v", inputs, err)
	}
}

func TestCommentReplayPreservesInputFirstCoalescedOntoRetry(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := t.Context()
	issue := f.createRunIssue(t, "todo")
	comments := service.NewCommentService(f.pool, f.q, statusClock, service.CommentHooks{})
	comments.Runs = f.runs
	post := func(id string) service.CreateCommentResult {
		t.Helper()
		out, err := comments.CreateWithRouting(ctx, f.ws, issue.Identifier, f.actor, service.CreateCommentInput{
			Body: mentionRunTarget("agent", f.agent) + " " + id, ClientOpID: id,
		})
		if err != nil || len(out.TriggeredRuns) != 1 || len(out.RunInputs) != 1 {
			t.Fatalf("post %s = %+v, %v", id, out, err)
		}
		return out
	}
	first := post("original")
	run := f.claimCollaborationRun(t).Run.ID
	finished, err := f.runs.FinishRun(ctx, f.ws, f.owner, run, f.finishRequest("failed", "transient"))
	if err != nil || finished.RetryRunID == nil {
		t.Fatalf("finish = %+v, %v", finished, err)
	}
	second := post("coalesced")
	if second.TriggeredRuns[0].ID != *finished.RetryRunID || second.RunInputs[0].Kind != "coalesced_comment" {
		t.Fatalf("coalesced = %+v", second)
	}
	for _, original := range []service.CreateCommentResult{first, second} {
		replay := post(original.Comment.ClientOpID.String)
		if !replay.Replayed || replay.TriggeredRuns[0].ID != original.TriggeredRuns[0].ID || replay.RunInputs[0].ID != original.RunInputs[0].ID {
			t.Fatalf("replay = %+v, want original run and input from %+v", replay, original)
		}
	}
}

func TestCommentReplyUsesAuthoringGuestSquadWithNoRecipients(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := t.Context()
	issue, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
		Title:       new("Owned run issue"),
		StatusKey:   new("todo"),
		SetAssignee: true,
		Assignee:    &f.actor,
	})
	if err != nil {
		t.Fatal(err)
	}
	squads := service.NewSquadService(f.pool, f.q, statusClock)
	alpha := createTestSquad(t, squads, f.ws, f.owner, f.agent, "Alpha", nil)
	beta := createTestSquad(t, squads, f.ws, f.owner, f.agent, "Beta", nil)
	comments := service.NewCommentService(f.pool, f.q, statusClock, service.CommentHooks{})
	comments.Runs = f.runs
	post := func(ctx context.Context, actor service.Actor, in service.CreateCommentInput) service.CreateCommentResult {
		t.Helper()
		out, err := comments.CreateWithRouting(ctx, f.ws, issue.Identifier, actor, in)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	var roots []uuid.UUID
	for _, squad := range []uuid.UUID{alpha.ID, beta.ID} {
		trigger := post(ctx, f.actor, service.CreateCommentInput{Body: mentionRunTarget("squad", squad)})
		bundle := f.claimCollaborationRun(t)
		if bundle.Run.ID != trigger.TriggeredRuns[0].ID {
			t.Fatalf("claim = %+v", bundle.Run)
		}
		token, err := f.runs.AuthenticateRunToken(ctx, bundle.RunToken)
		if err != nil {
			t.Fatal(err)
		}
		author := post(service.WithRunPrincipal(ctx, token, bundle.RunToken), service.Actor{Type: "agent", ID: f.agent},
			service.CreateCommentInput{Body: "Guest leader update"})
		if len(author.TriggeredRuns) != 0 || len(author.RunInputs) != 0 {
			t.Fatalf("leader comment = %+v", author)
		}
		roots = append(roots, author.Comment.ID)
		if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, bundle.Run.ID, f.finishRequest("completed", "")); err != nil {
			t.Fatal(err)
		}
	}
	plain := post(ctx, f.actor, service.CreateCommentInput{Body: mentionRunTarget("agent", f.agent)})
	seen := map[uuid.UUID]bool{plain.TriggeredRuns[0].ID: true}
	for i, squad := range []uuid.UUID{alpha.ID, beta.ID} {
		reply := post(ctx, f.actor, service.CreateCommentInput{Body: "Please continue", ReplyToID: &roots[i]})
		if len(reply.TriggeredRuns) != 1 || len(reply.RunInputs) != 1 {
			t.Fatalf("reply = %+v", reply)
		}
		run, input := reply.TriggeredRuns[0], reply.RunInputs[0]
		if seen[run.ID] || run.SquadID.Bytes != squad || !run.IsGuest || input.SquadID.Bytes != squad || !input.IsGuest {
			t.Fatalf("reply to guest squad %s = %+v, %+v", squad, run, input)
		}
		seen[run.ID] = true
	}
}

func TestLeaderMentionSkipsSquadMemberWithOpenSubIssue(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	backend := createSquadAgent(t, f.agents, f.ws, f.owner, "Backend")
	frontend := createSquadAgent(t, f.agents, f.ws, f.owner, "Frontend")
	reviewer := createSquadAgent(t, f.agents, f.ws, f.owner, "Reviewer")

	customStarted, err := f.statuses.Create(ctx, f.ws, service.CreateStatusInput{Name: "Implementing", Category: "started"})
	if err != nil {
		t.Fatal(err)
	}
	f.addDefaultStep(t, customStarted.Key)

	squads := service.NewSquadService(f.pool, f.q, statusClock)
	mode := "leader_dispatch"
	squad, err := squads.Create(ctx, f.ws, f.owner, service.SquadInput{
		Name:          new("Delivery Squad"),
		Mode:          &mode,
		LeaderAgentID: &f.agent,
		Members: &[]service.SquadMemberInput{
			{MemberType: "agent", MemberID: f.agent},
			{MemberType: "agent", MemberID: backend.ID},
			{MemberType: "agent", MemberID: frontend.ID},
			{MemberType: "agent", MemberID: reviewer.ID},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	parent, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
		Title:       new("Parent feature"),
		StatusKey:   new("in_progress"),
		SetAssignee: true,
		Assignee:    &service.Actor{Type: "squad", ID: squad.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	leaderBundle := f.claimCollaborationRun(t)
	if leaderBundle.Run.IssueID != parent.ID || leaderBundle.Run.AgentID != f.agent {
		t.Fatalf("unexpected leader bundle: %+v", leaderBundle.Run)
	}
	leaderPrincipal, err := f.runs.AuthenticateRunToken(ctx, leaderBundle.RunToken)
	if err != nil {
		t.Fatal(err)
	}
	leaderCtx := service.WithRunPrincipal(ctx, leaderPrincipal, leaderBundle.RunToken)
	leaderActor := service.Actor{Type: "agent", ID: f.agent}

	// Backend has an open sub-issue in todo (unstarted); Frontend has an open sub-issue in a custom started status.
	backendChild, err := f.issues.Create(leaderCtx, f.ws, leaderActor, service.IssueInput{
		Title:       new("Backend child"),
		ParentID:    new(pgconv.UUID(parent.ID)),
		SetAssignee: true,
		Assignee:    &service.Actor{Type: "agent", ID: backend.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	frontendChild, err := f.issues.Create(leaderCtx, f.ws, leaderActor, service.IssueInput{
		Title:       new("Frontend child"),
		StatusKey:   &customStarted.Key,
		ParentID:    new(pgconv.UUID(parent.ID)),
		SetAssignee: true,
		Assignee:    &service.Actor{Type: "agent", ID: frontend.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Reviewer has a finished sub-issue (done) and an open grandchild under backendChild, neither of which suppresses parent dispatch.
	reviewerDoneChild, err := f.issues.Create(leaderCtx, f.ws, leaderActor, service.IssueInput{
		Title:       new("Reviewer finished child"),
		ParentID:    new(pgconv.UUID(parent.ID)),
		SetAssignee: true,
		Assignee:    &service.Actor{Type: "agent", ID: reviewer.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.issues.Move(ctx, f.ws, reviewerDoneChild.Identifier, service.IssueMoveInput{StatusKey: "done"}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
		Title:       new("Open grandchild"),
		ParentID:    new(pgconv.UUID(backendChild.ID)),
		SetAssignee: true,
		Assignee:    &service.Actor{Type: "agent", ID: reviewer.ID},
	}); err != nil {
		t.Fatal(err)
	}
	_ = frontendChild

	comments := service.NewCommentService(f.pool, f.q, statusClock, service.CommentHooks{})
	comments.Runs = f.runs

	body := "Breakdown: " + mentionRunTarget("agent", backend.ID) + " " +
		mentionRunTarget("agent", frontend.ID) + " " +
		mentionRunTarget("agent", reviewer.ID)
	out, err := comments.CreateWithRouting(leaderCtx, f.ws, parent.Identifier, leaderActor, service.CreateCommentInput{Body: body})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.TriggeredRuns) != 1 || out.TriggeredRuns[0].AgentID != reviewer.ID || out.TriggeredRuns[0].IssueID.Bytes != parent.ID {
		t.Fatalf("triggered runs = %+v, want only reviewer on parent", out.TriggeredRuns)
	}
	if len(out.Comment.Mentions) != 3 {
		t.Fatalf("stored mentions = %+v, want all 3 mentions preserved", out.Comment.Mentions)
	}
	listed, _, err := comments.List(ctx, f.ws, parent.Identifier)
	if err != nil || len(listed) != 1 || len(listed[0].Mentions) != 3 {
		t.Fatalf("listed comments = %+v, %v", listed, err)
	}

	// Once Backend's sub-issue is cancelled (category closed), a leader mention on the parent dispatches again.
	if _, err := f.issues.Move(ctx, f.ws, backendChild.Identifier, service.IssueMoveInput{StatusKey: "cancelled"}); err != nil {
		t.Fatal(err)
	}
	afterCancel, err := comments.CreateWithRouting(leaderCtx, f.ws, parent.Identifier, leaderActor, service.CreateCommentInput{
		Body: "Follow-up: " + mentionRunTarget("agent", backend.ID) + " " + mentionRunTarget("agent", frontend.ID),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(afterCancel.TriggeredRuns) != 1 || afterCancel.TriggeredRuns[0].AgentID != backend.ID {
		t.Fatalf("after cancelling backend child, triggered runs = %+v, want backend", afterCancel.TriggeredRuns)
	}

	// A human mention still starts a run even when Frontend's sub-issue is open.
	humanOut, err := comments.CreateWithRouting(ctx, f.ws, parent.Identifier, f.actor, service.CreateCommentInput{
		Body: "Human ping: " + mentionRunTarget("agent", frontend.ID),
	})
	if err != nil || len(humanOut.TriggeredRuns) != 1 || humanOut.TriggeredRuns[0].AgentID != frontend.ID {
		t.Fatalf("human mention = %+v, %v", humanOut, err)
	}
}
