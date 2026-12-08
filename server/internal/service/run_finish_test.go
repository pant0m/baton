package service_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"baton/server/internal/service"
	"baton/server/pkg/agent"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
	"baton/server/pkg/protocol"
)

func (f runFixture) mustClaim(t *testing.T, id uuid.UUID) *protocol.RunExecutionBundle {
	t.Helper()
	bundle, err := f.runs.Claim(t.Context(), f.ws, f.owner, f.claim)
	if err != nil || bundle == nil || bundle.Run.ID != id {
		t.Fatalf("claim %s = bundle present %t, %v", id, bundle != nil, err)
	}
	return bundle
}

func (f runFixture) finishRequest(outcome, failure string) protocol.FinishRunRequest {
	return protocol.FinishRunRequest{RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation, Outcome: outcome, FailureKind: failure}
}

func (f runFixture) listIssueRuns(t *testing.T, issueID uuid.UUID) []db.Run {
	t.Helper()
	rows, _, err := f.runs.List(t.Context(), f.ws, service.RunListInput{IssueRef: issueID.String()})
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func TestIssueRunEnqueueTransitions(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	assignee := &service.Actor{Type: "agent", ID: f.agent}
	notified := 0
	f.issues.Runs = f.runs
	f.runs.OnRunQueued = func(ws, runtime uuid.UUID) {
		if ws != f.ws || runtime != f.claim.RuntimeID {
			t.Errorf("notification = %s/%s", ws, runtime)
		}
		notified++
	}
	create := func(status string, actor service.Actor, assignee *service.Actor) service.Issue {
		t.Helper()
		row, err := f.issues.Create(ctx, f.ws, actor, service.IssueInput{
			Title: new("Issue"), StatusKey: &status, SetAssignee: assignee != nil, Assignee: assignee,
		})
		if err != nil {
			t.Fatal(err)
		}
		return row
	}
	assertCount := func(issue service.Issue, want int) {
		t.Helper()
		rows := f.listIssueRuns(t, issue.ID)
		if len(rows) != want {
			t.Fatalf("run count for %s = %d, want %d", issue.Identifier, len(rows), want)
		}
		if want > 0 && (rows[0].TriggeredByID != f.owner || rows[0].TriggerKind != "assign" ||
			rows[0].AgentID != f.agent || rows[0].RuntimeID.Bytes != f.claim.RuntimeID) {
			t.Fatal("queue entry has incorrect assignment metadata")
		}
	}
	active := create("todo", f.actor, assignee)
	assertCount(active, 1)
	backlog := create("backlog", f.actor, assignee)
	assertCount(backlog, 0)
	if _, err := f.issues.Move(ctx, f.ws, backlog.Identifier, service.IssueMoveInput{StatusKey: "todo"}); err != nil {
		t.Fatal(err)
	}
	assertCount(backlog, 1)
	byPatch := create("backlog", f.actor, assignee)
	if _, err := f.issues.Update(ctx, f.ws, byPatch.Identifier, service.IssueInput{StatusKey: new("todo")}); err != nil {
		t.Fatal(err)
	}
	assertCount(byPatch, 1)
	newAssignment := create("todo", f.actor, nil)
	for range 2 {
		if _, err := f.issues.Update(ctx, f.ws, newAssignment.Identifier, service.IssueInput{SetAssignee: true, Assignee: assignee}); err != nil {
			t.Fatal(err)
		}
	}
	assertCount(newAssignment, 1)
	fromAgent := create("todo", *assignee, assignee)
	assertCount(fromAgent, 0)
	archived := create("backlog", f.actor, assignee)
	if _, err := f.agents.Archive(ctx, f.ws, f.agent); err != nil {
		t.Fatal(err)
	}
	if _, err := f.issues.Move(ctx, f.ws, archived.Identifier, service.IssueMoveInput{StatusKey: "todo"}); err != nil {
		t.Fatal(err)
	}
	assertCount(archived, 0)
	if notified != 4 {
		t.Fatalf("queue notifications = %d, want 4", notified)
	}
}

type finishResult struct {
	out protocol.FinishRunResponse
	err error
}

func (f runFixture) finishAsync(ctx context.Context, id uuid.UUID, req protocol.FinishRunRequest) <-chan finishResult {
	done := make(chan finishResult, 1)
	go func() {
		out, err := f.runs.FinishRun(ctx, f.ws, f.owner, id, req)
		done <- finishResult{out, err}
	}()
	return done
}

func TestConcurrentOrphanAndFinishCreateOneRetry(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	now := statusClock()
	f.runs = service.NewRunService(f.pool, f.q, func() time.Time { return now })
	issue := f.createRunIssue(t, "in_progress")
	id := f.seedRun(t, issue.ID)
	bundle := f.mustClaim(t, id)
	if out, err := f.runs.RecoverOrphanRun(t.Context(), f.ws, id, f.claim.Generation, 3*time.Minute); err != nil || out.Status != "claimed" {
		t.Fatalf("orphaned run check with live lease = %+v, %v", out, err)
	}
	now = now.Add(4 * time.Minute)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	tx, pid := f.lockRunTestRow(t, ctx, "SELECT pg_backend_pid() FROM workspaces WHERE id=$1 AND id=$2 FOR UPDATE", f.ws)
	orphaned := make(chan finishResult, 1)
	go func() {
		out, err := f.runs.RecoverOrphanRun(ctx, f.ws, id, f.claim.Generation, 3*time.Minute)
		orphaned <- finishResult{out, err}
	}()
	f.waitRunLock(t, ctx, pid, 1)
	finish := f.finishAsync(ctx, id, f.finishRequest("failed", "transient"))
	f.waitRunLock(t, ctx, pid, 2)
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	a, b := <-orphaned, <-finish
	if a.err != nil || b.err != nil || a.out.Status != "failed" || b.out.Status != "failed" ||
		a.out.RetryRunID == nil || b.out.RetryRunID == nil || *a.out.RetryRunID != *b.out.RetryRunID {
		t.Fatalf("concurrent terminal results = %+v, %+v", a, b)
	}
	rows := f.listIssueRuns(t, issue.ID)
	if len(rows) != 2 || rows[0].Attempt != 2 || rows[0].Status != "queued" || rows[0].RetryOfRunID.Bytes != id {
		t.Fatalf("incorrect retry rows: count=%d", len(rows))
	}
	if _, err := f.runs.AuthenticateRunToken(ctx, bundle.RunToken); !errors.Is(err, service.ErrInvalidRunToken) {
		t.Fatalf("failed run token = %v", err)
	}
	retry := f.mustClaim(t, *a.out.RetryRunID)
	todo := f.createRunIssue(t, "todo")
	if _, err := f.pool.Exec(ctx, "UPDATE issues SET position=-1e100 WHERE workspace_id=$1 AND id=$2", f.ws, todo.ID); err != nil {
		t.Fatal(err)
	}
	out, err := f.runs.FinishRun(ctx, f.ws, f.owner, retry.Run.ID, f.finishRequest("failed", "transient"))
	if err != nil || out.Status != "failed" || out.RetryRunID != nil {
		t.Fatalf("second failure = %+v, %v", out, err)
	}
	got, err := f.issues.Get(ctx, f.ws, issue.Identifier)
	if err != nil || got.StatusKey != "todo" || got.Position != 0 {
		t.Fatalf("rollback after retry = %+v, %v", got, err)
	}
	todo, err = f.issues.Get(ctx, f.ws, todo.Identifier)
	if err != nil || todo.Position != 1024 {
		t.Fatalf("existing todo after rebalance = %+v, %v", todo, err)
	}
	activities, _, err := f.issues.Activities(ctx, f.ws, issue.Identifier)
	if err != nil || len(activities) != 2 || activities[1].ActorType != "agent" || activities[1].ActorID != f.agent ||
		!strings.Contains(string(activities[1].Details), `"run_failed"`) {
		t.Fatalf("rollback activity missing: %v", err)
	}
}

func TestRunFailureWaitsForConcurrentIssueReassignment(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	issue := f.createRunIssue(t, "in_progress")
	id := f.seedRun(t, issue.ID)
	f.mustClaim(t, id)
	agent, err := f.agents.Create(t.Context(), f.ws, f.owner, service.AgentInput{Name: new("New assignee")})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(service.WithMemberActor(t.Context(), f.owner), 5*time.Second)
	defer cancel()
	tx, pid := f.lockRunTestRow(t, ctx, "SELECT pg_backend_pid() FROM issues WHERE workspace_id=$1 AND id=$2 FOR UPDATE", issue.ID)
	assigned := make(chan error, 1)
	go func() {
		_, err := f.issues.Update(ctx, f.ws, issue.ID.String(), service.IssueInput{
			SetAssignee: true, Assignee: &service.Actor{Type: "agent", ID: agent.ID},
		})
		assigned <- err
	}()
	f.waitRunLock(t, ctx, pid, 1)
	finish := f.finishAsync(ctx, id, f.finishRequest("failed", "permanent"))
	f.waitRunLock(t, ctx, pid, 2)
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-assigned; err != nil {
		t.Fatal(err)
	}
	if got := <-finish; got.err != nil || got.out.Status != "failed" || got.out.RetryRunID != nil {
		t.Fatalf("finish = %+v", got)
	}
	current, err := f.issues.Get(ctx, f.ws, issue.Identifier)
	if err != nil || current.StatusKey != "in_progress" || current.AssigneeID.Bytes != agent.ID {
		t.Fatalf("finish rolled back a reassigned issue with a queued run: %+v, %v", current, err)
	}
	rows := f.listIssueRuns(t, issue.ID)
	if len(rows) != 2 {
		t.Fatalf("runs after reassignment = %d", len(rows))
	}
	var queued bool
	for _, row := range rows {
		queued = queued || row.AgentID == agent.ID && row.Status == "queued"
	}
	if !queued {
		t.Fatal("no queued run for new assignee")
	}
}

func TestCancellationWinsAgainstLateCompletion(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	id := f.seedRun(t, f.createRunIssue(t, "todo").ID)
	bundle := f.mustClaim(t, id)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	tx, pid := f.lockRunTestRow(t, ctx, "SELECT pg_backend_pid() FROM runs WHERE workspace_id=$1 AND id=$2 FOR UPDATE", id)
	cancelled := make(chan error, 1)
	go func() {
		_, err := f.runs.CancelRun(ctx, f.ws, id)
		cancelled <- err
	}()
	f.waitRunLock(t, ctx, pid, 1)
	finish := f.finishAsync(ctx, id, f.finishRequest("completed", ""))
	f.waitRunLock(t, ctx, pid, 2)
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-cancelled; err != nil {
		t.Fatal(err)
	}
	if got := <-finish; got.err != nil || got.out.Status != "cancelled" || got.out.RetryRunID != nil {
		t.Fatalf("late finish = %+v", got)
	}
	if _, err := f.runs.AuthenticateRunToken(ctx, bundle.RunToken); !errors.Is(err, service.ErrInvalidRunToken) {
		t.Fatalf("cancelled token = %v", err)
	}
}

func TestArchiveCancelsClaimThatWonRace(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	id := f.seedRun(t, f.createRunIssue(t, "todo").ID)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	tx, pid := f.lockRunTestRow(t, ctx, "SELECT pg_backend_pid() FROM agents WHERE workspace_id=$1 AND id=$2 FOR UPDATE", f.agent)
	claim := f.claimAsync(ctx)
	f.waitRunLock(t, ctx, pid, 1)
	archived := make(chan error, 1)
	f.agents.Runs = f.runs
	notified := make(chan uuid.UUID, 1)
	f.runs.OnRunCancelled = func(_, _, runID uuid.UUID) { notified <- runID }
	go func() { _, err := f.agents.Archive(ctx, f.ws, f.agent); archived <- err }()
	f.waitRunLock(t, ctx, pid, 2)
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	got := <-claim
	if err := <-archived; err != nil {
		t.Fatal(err)
	}
	if got.err != nil {
		t.Fatal(got.err)
	}
	row, err := f.runs.Get(ctx, f.ws, id)
	if err != nil || row.Status != "cancelled" || !row.ClaimedAt.Valid {
		t.Fatalf("archive did not cancel committed claim: %s, %v", row.Status, err)
	}
	select {
	case sent := <-notified:
		if sent != id {
			t.Fatalf("cancel notification = %s", sent)
		}
	default:
		t.Fatal("missing post-commit archive notification")
	}
	if got.bundle != nil {
		if _, err := f.runs.AuthenticateRunToken(ctx, got.bundle.RunToken); !errors.Is(err, service.ErrInvalidRunToken) {
			t.Fatalf("archived run token = %v", err)
		}
	}
}

func TestRunSessionResumesOnlyOnSameRuntime(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := t.Context()
	issue := f.createRunIssue(t, "todo")
	first := f.mustClaim(t, f.seedRun(t, issue.ID))
	req := f.finishRequest("completed", "")
	req.SessionID = "session-1"
	if out, err := f.runs.FinishRun(ctx, f.ws, f.owner, first.Run.ID, req); err != nil || out.Status != "completed" {
		t.Fatalf("finish with session = %+v, %v", out, err)
	}
	second := f.mustClaim(t, f.seedRun(t, issue.ID))
	if second.Run.SessionID != "session-1" {
		t.Fatalf("session on same runtime = %q", second.Run.SessionID)
	}
	if _, err := f.runs.CancelRun(ctx, f.ws, second.Run.ID); err != nil {
		t.Fatal(err)
	}
	input := runtimeInput()
	input.MachineID = "laptop:two"
	runtimes, err := service.NewRuntimeService(f.pool, f.q, statusClock).Register(ctx, f.ws, f.owner, input)
	if err != nil {
		t.Fatal(err)
	}
	runtime := runtimes.Runtimes[0]
	if _, err := f.agents.Update(ctx, f.ws, f.agent, service.AgentInput{RuntimeID: new(pgconv.UUID(runtime.ID))}); err != nil {
		t.Fatal(err)
	}
	f.claim = protocol.ClaimRequest{RuntimeID: runtime.ID, Generation: runtime.Generation}
	if third := f.mustClaim(t, f.seedRun(t, issue.ID)); third.Run.SessionID != "" {
		t.Fatal("previous runtime session leaked to a different runtime")
	}
}

func TestDeleteIssueCancelsRunsBetweenAttachmentsAndPins(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := t.Context()
	issue := f.createRunIssue(t, "todo")
	id := f.seedRun(t, issue.ID)
	bundle := f.mustClaim(t, id)
	comments := service.NewCommentService(f.pool, f.q, statusClock, service.CommentHooks{})
	_, err := comments.Create(ctx, f.ws, issue.ID.String(), f.actor, service.CreateCommentInput{Body: "Comment"})
	if err != nil {
		t.Fatal(err)
	}
	pinFailure := errors.New("pin cleanup failed")
	fail := true
	f.issues = service.NewIssueService(f.pool, f.q, statusClock, f.statuses, &service.IssueDeleteHooks{
		RunService: f.runs,
		Attachments: func(ctx context.Context, tx pgx.Tx, ws, issueID uuid.UUID) error {
			var count int
			if err := tx.QueryRow(ctx, "SELECT count(*) FROM comments WHERE workspace_id=$1 AND issue_id=$2", ws, issueID).Scan(&count); err != nil {
				return err
			}
			row, err := f.q.WithTx(tx).GetRun(ctx, db.GetRunParams{WorkspaceID: ws, ID: id})
			if err != nil || count != 0 || row.Status != "claimed" {
				t.Errorf("attachment phase: comments=%d, run=%s, err=%v", count, row.Status, err)
			}
			return err
		},
		Pins: func(ctx context.Context, tx pgx.Tx, ws, _ uuid.UUID) error {
			row, err := f.q.WithTx(tx).GetRun(ctx, db.GetRunParams{WorkspaceID: ws, ID: id})
			if err != nil || row.Status != "cancelled" {
				t.Errorf("pin phase run=%s, err=%v", row.Status, err)
			}
			if fail {
				return pinFailure
			}
			return err
		},
	})
	notifications := 0
	f.runs.OnRunCancelled = func(_, _, _ uuid.UUID) { notifications++ }
	if err := f.issues.Delete(ctx, f.ws, issue.Identifier, f.actor, "owner"); !errors.Is(err, pinFailure) {
		t.Fatalf("delete rollback = %v", err)
	}
	if _, err := f.runs.AuthenticateRunToken(ctx, bundle.RunToken); err != nil || notifications != 0 {
		t.Fatalf("failed delete revoked token or notified daemon: %v, notifications=%d", err, notifications)
	}
	fail = false
	if err := f.issues.Delete(ctx, f.ws, issue.Identifier, f.actor, "owner"); err != nil {
		t.Fatal(err)
	}
	row, err := f.runs.Get(ctx, f.ws, id)
	if err != nil || row.Status != "cancelled" || notifications != 1 {
		t.Fatalf("deleted issue run = %s, %v, notifications=%d", row.Status, err, notifications)
	}
	if _, err := f.runs.AuthenticateRunToken(ctx, bundle.RunToken); !errors.Is(err, service.ErrInvalidRunToken) {
		t.Fatalf("deleted issue token = %v", err)
	}
}
func TestFinishOutstandingSourcesRecordedOnce(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	issue := f.createRunIssue(t, "todo")
	run := f.mustClaim(t, f.seedRun(t, issue.ID))
	req := f.finishRequest("completed", "")
	req.UnmergedSources = []string{"BAT-8", "BAT-9"}
	for range 2 {
		if _, err := f.runs.FinishRun(t.Context(), f.ws, f.owner, run.Run.ID, req); err != nil {
			t.Fatal(err)
		}
	}
	var matches int
	if err := f.pool.QueryRow(t.Context(), `SELECT count(*) FROM issue_activities WHERE workspace_id=$1 AND issue_id=$2 AND action='sources_pending' AND details->>'run_id'=$3 AND details->'identifiers'='["BAT-8","BAT-9"]'::jsonb`, f.ws, issue.ID, run.Run.ID.String()).Scan(&matches); err != nil || matches != 1 {
		t.Fatalf("activities: %d, %v", matches, err)
	}
}

func TestRateLimitedRetryWaitsBeforeClaim(t *testing.T) {
	t.Parallel()
	for _, route := range []string{"retry", "failover"} {
		t.Run(route, func(t *testing.T) { testRateLimitedRetry(t, route) })
	}
}

func testRateLimitedRetry(t *testing.T, route string) {
	f := newRunFixture(t)
	if route == "failover" {
		routes := []service.FallbackRoute{{RuntimeID: f.claim.RuntimeID, Model: "secondary", OnErrors: []string{"transient"}}}
		if _, err := f.agents.Update(service.WithMemberActor(t.Context(), f.owner), f.ws, f.agent, service.AgentInput{FallbackRoutes: &routes}); err != nil {
			t.Fatal(err)
		}
	}
	now := statusClock()
	f.runs = service.NewRunService(f.pool, f.q, func() time.Time { return now })
	issue := f.createRunIssue(t, "todo")
	id := f.seedRun(t, issue.ID)
	f.mustClaim(t, id)
	// A 1.2 daemon reports the HTTP status as an authentication error.
	req := f.finishRequest("failed", "permanent")
	req.FailureCode = "auth_failed"
	req.FailureMessage = "HTTP 403 Forbidden: You've reached your concurrent request limit"
	result, err := f.runs.FinishRun(t.Context(), f.ws, f.owner, id, req)
	if err != nil || result.RetryRunID == nil {
		t.Fatalf("retry: %+v %v", result, err)
	}
	if b, err := f.runs.Claim(t.Context(), f.ws, f.owner, f.claim); b != nil || err != nil {
		t.Fatalf("immediate claim: %v, %v", b != nil, err)
	}
	now = now.Add(time.Minute)
	bundle := f.mustClaim(t, *result.RetryRunID)
	if bundle.Run.TriggerKind != route {
		t.Fatalf("trigger = %s, want %s", bundle.Run.TriggerKind, route)
	}
	result, err = f.runs.FinishRun(t.Context(), f.ws, f.owner, *result.RetryRunID, req)
	if err != nil || result.RetryRunID != nil {
		t.Fatalf("exhausted retry: %+v %v", result, err)
	}
}

func TestProviderFailureRetryDecision(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		msg   string
		retry bool
	}{
		{"HTTP 403: concurrency limit reached", true},
		{"HTTP 429: quota window is temporarily full", true},
		{"HTTP 403: invalid authentication; too many requests", false},
		{"Error 429:稍后再试", true},
	} {
		t.Run(tc.msg, func(t *testing.T) {
			f := newRunFixture(t)
			issue := f.createRunIssue(t, "todo")
			id := f.seedRun(t, issue.ID)
			f.mustClaim(t, id)
			req := f.finishRequest("failed", agent.ClassifyFailure(tc.msg))
			req.FailureCode = agent.ClassifyFailureCode(tc.msg)
			req.FailureMessage = tc.msg
			res, err := f.runs.FinishRun(t.Context(), f.ws, f.owner, id, req)
			if err != nil || (res.RetryRunID != nil) != tc.retry {
				t.Fatalf("retry=%v want=%v err=%v", res.RetryRunID != nil, tc.retry, err)
			}
			if tc.retry {
				if b, err := f.runs.Claim(t.Context(), f.ws, f.owner, f.claim); err != nil || b != nil {
					t.Fatal("rate-limited retry was not delayed")
				}
			}
		})
	}
}

func TestLFSUploadFailureIsVisibleOnRun(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	issue := f.createRunIssue(t, "todo")
	id := f.seedRun(t, issue.ID)
	f.mustClaim(t, id)
	req := f.finishRequest("failed", "permanent")
	req.FailureCode = "ship_lfs_upload_failed"
	if _, err := f.runs.FinishRun(t.Context(), f.ws, f.owner, id, req); err != nil {
		t.Fatal(err)
	}
	r, err := f.q.GetRunInternal(t.Context(), db.GetRunInternalParams{WorkspaceID: f.ws, ID: id})
	if err != nil {
		t.Fatal(err)
	}
	if got := service.PublicRunFailureMessage(r.Status, r.FailureKind, r.FailureMessage); !strings.Contains(got, "LFS objects were not uploaded") {
		t.Fatalf("public run result: %s", got)
	}
}

func TestCodexUsageLimitExceededFinishesAsPermanentQuotaExceeded(t *testing.T) {
	t.Parallel()
	msg := `{"code":"usageLimitExceeded","message":"You’ve hit your usage limit. Visit https://chatgpt.com/settings/usage to purchase more credits or try again at Dec 9th, 2026 1:41 PM."}: ` +
		"\x1b[2m2026-12-02T17:41:00Z\x1b[0m \x1b[31mERROR\x1b[0m rmcp::transport::worker: worker quit with fatal: Transport channel closed, when Client(HttpRequest(mcp))"

	for _, tc := range []struct {
		name string
		kind string
		code string
	}{
		{name: "classified_by_daemon", kind: agent.ClassifyFailure(msg), code: agent.ClassifyFailureCode(msg)},
		{name: "unclassified_caller_fallback", kind: agent.FailureTransient, code: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newRunFixture(t)
			issue := f.createRunIssue(t, "todo")
			id := f.seedRun(t, issue.ID)
			f.mustClaim(t, id)

			req := f.finishRequest("failed", tc.kind)
			req.FailureCode = tc.code
			req.FailureMessage = msg
			res, err := f.runs.FinishRun(t.Context(), f.ws, f.owner, id, req)
			if err != nil {
				t.Fatal(err)
			}
			if res.RetryRunID != nil {
				t.Fatalf("expected no retry for quota exhaustion, got RetryRunID=%v", *res.RetryRunID)
			}
			r, err := f.q.GetRunInternal(t.Context(), db.GetRunInternalParams{WorkspaceID: f.ws, ID: id})
			if err != nil {
				t.Fatal(err)
			}
			if r.FailureKind != agent.FailurePermanent {
				t.Fatalf("FailureKind = %q, want %q", r.FailureKind, agent.FailurePermanent)
			}
			wantPublic := "run failed (upstream model quota or billing limit reached)"
			if r.FailureMessage != wantPublic {
				t.Fatalf("stored FailureMessage = %q, want %q", r.FailureMessage, wantPublic)
			}
			if got := service.PublicRunFailureMessage(r.Status, r.FailureKind, r.FailureMessage); got != wantPublic {
				t.Fatalf("PublicRunFailureMessage = %q, want %q", got, wantPublic)
			}
		})
	}
}

func TestPublicRunDepartureReasons(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ status, stored, want string }{
		{"cancelled", "runtime_owner_removed", "runtime_owner_removed"},
		{"cancelled", "trigger_member_removed", "trigger_member_removed"},
		{"cancelled", "agent_archived", "agent_archived"},
		{"failed", "agent_access_revoked", "agent_access_revoked"},
		{"cancelled", "internal detail", ""},
		{"cancelled", "agent_access_revoked", ""},
		{"completed", "runtime_owner_removed", ""},
	} {
		if got := service.PublicRunFailureMessage(tt.status, "", tt.stored); got != tt.want {
			t.Errorf("%s/%s: got %q, want %q", tt.status, tt.stored, got, tt.want)
		}
	}
}
