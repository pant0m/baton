package service_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"baton/server/internal/service"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/protocol"
)

func (f runFixture) startEvidenceRun(t *testing.T, strategy string) uuid.UUID {
	t.Helper()
	ctx := service.WithMemberActor(t.Context(), f.owner)
	runID := f.seedRun(t, f.createRunIssue(t, "todo").ID)
	f.mustClaim(t, runID)
	if _, err := f.runs.StartRun(ctx, f.ws, f.owner, runID, protocol.StartRunRequest{
		RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation,
		ContextAck: &protocol.RunContextAck{WorkspaceStrategy: strategy},
	}); err != nil {
		t.Fatalf("start run: %v", err)
	}
	return runID
}

func (f runFixture) finishEvidenceRun(t *testing.T, runID uuid.UUID, req protocol.FinishRunRequest) db.Run {
	t.Helper()
	ctx := service.WithMemberActor(t.Context(), f.owner)
	req.RuntimeID, req.Generation = f.claim.RuntimeID, f.claim.Generation
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, runID, req); err != nil {
		t.Fatalf("finish run: %v", err)
	}
	row, err := f.q.GetRun(ctx, db.GetRunParams{WorkspaceID: f.ws, ID: runID})
	if err != nil {
		t.Fatal(err)
	}
	return row
}

func TestFinishRunStoresEvidenceLevel(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)

	t.Run("passed checks", func(t *testing.T) {
		runID := f.startEvidenceRun(t, "repo_worktree")
		if _, err := f.pool.Exec(t.Context(), `INSERT INTO run_diffs (run_id, workspace_id, files_json, total_additions) VALUES ($1, $2, '[{"path":"a.go"}]', 3)`, runID, f.ws); err != nil {
			t.Fatal(err)
		}
		row := f.finishEvidenceRun(t, runID, protocol.FinishRunRequest{Outcome: "completed", Verification: []protocol.VerificationCheckResult{
			{Name: "unit", Passed: false, ExitCode: 1, Attempt: 1},
			{Name: "unit", Passed: true, Attempt: 2},
			{Name: "lint", Passed: true, Attempt: 2},
		}})
		if row.Evidence != service.RunEvidenceChecked || row.EvidenceChecks != 2 {
			t.Fatalf("evidence = %q (%d), want checked (2)", row.Evidence, row.EvidenceChecks)
		}
	})

	t.Run("nothing produced in an isolated worktree", func(t *testing.T) {
		row := f.finishEvidenceRun(t, f.startEvidenceRun(t, "local_worktree"), protocol.FinishRunRequest{Outcome: "completed"})
		if row.Evidence != service.RunEvidenceNoChange {
			t.Fatalf("evidence = %q, want no_change", row.Evidence)
		}
	})

	t.Run("a comment from the run is output", func(t *testing.T) {
		runID := f.startEvidenceRun(t, "repo_worktree")
		run, err := f.q.GetRun(t.Context(), db.GetRunParams{WorkspaceID: f.ws, ID: runID})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.pool.Exec(t.Context(), `
			INSERT INTO comments (workspace_id, issue_id, author_type, author_id, body, mentions, issue_seq, created_at, updated_at, source_run_id)
			VALUES ($1, $2, 'agent', $3, 'report', '[]', 1000, now(), now(), $4)`, f.ws, run.IssueID, f.agent, runID); err != nil {
			t.Fatal(err)
		}
		row := f.finishEvidenceRun(t, runID, protocol.FinishRunRequest{Outcome: "completed"})
		if row.Evidence != service.RunEvidenceSelfReported {
			t.Fatalf("evidence = %q, want self_reported", row.Evidence)
		}
	})

	t.Run("scratch workspace without checks", func(t *testing.T) {
		row := f.finishEvidenceRun(t, f.startEvidenceRun(t, "scratch"), protocol.FinishRunRequest{Outcome: "completed"})
		if row.Evidence != service.RunEvidenceSelfReported {
			t.Fatalf("evidence = %q, want self_reported", row.Evidence)
		}
	})

	t.Run("blocking check failure keeps the changed files", func(t *testing.T) {
		row := f.finishEvidenceRun(t, f.startEvidenceRun(t, "repo_worktree"), protocol.FinishRunRequest{
			Outcome: "failed", FailureKind: "permanent", FailureCode: "verification_failed",
			Verification: []protocol.VerificationCheckResult{{Name: "unit", ExitCode: 1, Attempt: 1, OutputSnippet: "FAIL"}},
			ChangedFiles: []string{"parse.go", "parse_test.go"},
		})
		var files []string
		if err := json.Unmarshal(row.FailedChangedFiles, &files); err != nil {
			t.Fatal(err)
		}
		if row.Evidence != service.RunEvidenceCheckFailed || len(files) != 2 || files[0] != "parse.go" {
			t.Fatalf("evidence = %q, files = %v", row.Evidence, files)
		}
	})

	t.Run("missing required evidence is permanent", func(t *testing.T) {
		row := f.finishEvidenceRun(t, f.startEvidenceRun(t, "repo_worktree"), protocol.FinishRunRequest{
			Outcome: "failed", FailureKind: "permanent", FailureCode: "verification_missing",
			Verification: []protocol.VerificationCheckResult{{Name: "plugin:tdd-verification-gate:tests", ExitCode: -1, Attempt: 1, OutputSnippet: "No command is configured"}},
		})
		if row.Status != "failed" || row.Evidence != "" || !strings.Contains(row.FailureMessage, "check command (the project's or the issue's)") {
			t.Fatalf("run = %s %q %q", row.Status, row.Evidence, row.FailureMessage)
		}
		var retries int
		if err := f.pool.QueryRow(t.Context(), `SELECT count(*) FROM runs WHERE workspace_id = $1 AND retry_of_run_id = $2`, f.ws, row.ID).Scan(&retries); err != nil || retries != 0 {
			t.Fatalf("retries = %d, err = %v; want none", retries, err)
		}
	})

	t.Run("other failures have no level", func(t *testing.T) {
		row := f.finishEvidenceRun(t, f.startEvidenceRun(t, "repo_worktree"), protocol.FinishRunRequest{
			Outcome: "failed", FailureKind: "permanent", FailureCode: "run_budget_exceeded", ChangedFiles: []string{"a.go"},
		})
		if row.Evidence != "" || string(row.FailedChangedFiles) != "[]" {
			t.Fatalf("evidence = %q, files = %s", row.Evidence, row.FailedChangedFiles)
		}
	})
}

func TestNextRunCarriesThePreviousCheckFailure(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)

	t.Run("member retry after a check failure", func(t *testing.T) {
		failed := f.startEvidenceRun(t, "repo_worktree")
		f.finishEvidenceRun(t, failed, protocol.FinishRunRequest{
			Outcome: "failed", FailureKind: "permanent", FailureCode: "verification_repeated",
			Verification: []protocol.VerificationCheckResult{
				{Name: "unit", ExitCode: 1, Attempt: 1, OutputSnippet: "want 3, got 2"},
				{Name: "lint", Passed: true, Attempt: 1},
				{Name: "unit", ExitCode: 2, Attempt: 2, OutputSnippet: "want 3, got 2 (again)"},
				{Name: "lint", Passed: true, Attempt: 2},
			},
			ChangedFiles: []string{"parse.go"},
		})
		retry, err := f.runs.RetryRun(ctx, f.ws, f.actor, failed)
		if err != nil {
			t.Fatal(err)
		}
		bundle := f.mustClaim(t, retry.ID)
		prev := bundle.PreviousFailure
		if prev == nil || prev.RunID != failed || !prev.Repeated {
			t.Fatalf("previous failure = %+v, want the repeated failure of %s", prev, failed)
		}
		if len(prev.Checks) != 1 || prev.Checks[0].Name != "unit" || prev.Checks[0].ExitCode != 2 || prev.Checks[0].OutputSnippet != "want 3, got 2 (again)" {
			t.Fatalf("previous checks = %+v, want only the last failing attempt", prev.Checks)
		}
		if len(prev.ChangedFiles) != 1 || prev.ChangedFiles[0] != "parse.go" {
			t.Fatalf("previous changed files = %v", prev.ChangedFiles)
		}
	})

	t.Run("re-assignment after a check failure", func(t *testing.T) {
		failed := f.startEvidenceRun(t, "repo_worktree")
		run := f.finishEvidenceRun(t, failed, protocol.FinishRunRequest{
			Outcome: "failed", FailureKind: "permanent", FailureCode: "verification_failed",
			Verification: []protocol.VerificationCheckResult{{Name: "unit", ExitCode: 1, Attempt: 1, OutputSnippet: "boom"}},
		})
		next := f.seedRun(t, run.IssueID.Bytes)
		bundle := f.mustClaim(t, next)
		if bundle.PreviousFailure == nil || bundle.PreviousFailure.Repeated || bundle.PreviousFailure.Checks[0].Name != "unit" {
			t.Fatalf("previous failure = %+v", bundle.PreviousFailure)
		}
	})

	t.Run("other failures are not carried", func(t *testing.T) {
		failed := f.startEvidenceRun(t, "repo_worktree")
		run := f.finishEvidenceRun(t, failed, protocol.FinishRunRequest{Outcome: "failed", FailureKind: "permanent", FailureCode: "run_budget_exceeded"})
		bundle := f.mustClaim(t, f.seedRun(t, run.IssueID.Bytes))
		if bundle.PreviousFailure != nil {
			t.Fatalf("previous failure = %+v, want none", bundle.PreviousFailure)
		}
	})
}

func TestRepeatedCheckFailureNotifiesWithExpectedAndActual(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	f.runs.Inbox = service.NewInboxService(f.pool, f.q, statusClock)
	runID := f.startEvidenceRun(t, "repo_worktree")
	f.finishEvidenceRun(t, runID, protocol.FinishRunRequest{
		Outcome: "failed", FailureKind: "permanent", FailureCode: "verification_repeated",
		Verification: []protocol.VerificationCheckResult{
			{Name: "unit", ExitCode: 1, Attempt: 1, OutputSnippet: "want 3, got 2"},
			{Name: "unit", ExitCode: 1, Attempt: 2, OutputSnippet: "want 3, got 2"},
		},
	})
	inbox, err := f.runs.Inbox.List(ctx, f.ws, f.owner, "inbox", 20)
	if err != nil || len(inbox.Items) != 1 || inbox.Items[0].Kind != "run_failed" {
		t.Fatalf("inbox = %+v, %v", inbox, err)
	}
	item := inbox.Items[0]
	for _, want := range []string{"同样的检查失败连续出现了两次", "unit", "期望", "退出码 0", "实际", "退出码 1", "want 3, got 2"} {
		if !strings.Contains(item.Body, want) {
			t.Fatalf("body %q lacks %q", item.Body, want)
		}
	}
	if !strings.Contains(string(item.Details), `"repeated_failure"`) {
		t.Fatalf("details = %s", item.Details)
	}
}

func TestBaselinePassedDoneCheckDoesNotEarnCheckedAcrossRunsOrCompletionGate(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	f.issues.Runs = f.runs
	f.issues.Inbox = service.NewInboxService(f.pool, f.q, statusClock)
	f.runs.Inbox = f.issues.Inbox
	f.runs.Issues = f.issues
	ctx := service.WithMemberActor(t.Context(), f.owner)
	if _, err := f.pool.Exec(ctx, `UPDATE workspaces SET agent_issue_completion = 'checked' WHERE id = $1`, f.ws); err != nil {
		t.Fatal(err)
	}

	checks := []protocol.VerificationCheck{{Name: "readme", Command: "test -f README.md", TimeoutSeconds: 10}}
	agentActor := service.Actor{Type: service.ActorAgent, ID: f.agent}
	issue, err := f.issues.Create(ctx, f.ws, agentActor, service.IssueInput{
		Title:      new("Baseline-only done check"),
		StatusKey:  new("in_progress"),
		DoneChecks: &checks,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.issues.Update(ctx, f.ws, issue.Identifier, service.IssueInput{Assignee: &agentActor, SetAssignee: true}); err != nil {
		t.Fatal(err)
	}

	// First run: baseline passes, agent only comments, pre-completion rerun passes -> self_reported.
	bundle1 := f.claimCollaborationRun(t)
	run1ID := bundle1.Run.ID
	if !bundle1.DoneCheckBaseline || len(bundle1.DoneChecks) != 1 || bundle1.DoneChecks[0].PassedAtBaseline {
		t.Fatalf("first bundle done checks = %+v (baseline=%v)", bundle1.DoneChecks, bundle1.DoneCheckBaseline)
	}
	if _, err := f.runs.StartRun(ctx, f.ws, f.owner, run1ID, protocol.StartRunRequest{
		RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation,
		ContextAck: &protocol.RunContextAck{WorkspaceStrategy: "repo_worktree"},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `
		INSERT INTO comments (workspace_id, issue_id, author_type, author_id, body, mentions, issue_seq, created_at, updated_at, source_run_id)
		VALUES ($1, $2, 'agent', $3, 'checked readme', '[]', 1001, now(), now(), $4)`, f.ws, issue.ID, f.agent, run1ID); err != nil {
		t.Fatal(err)
	}
	saved1 := f.finishEvidenceRun(t, run1ID, protocol.FinishRunRequest{
		Outcome: "completed",
		Verification: []protocol.VerificationCheckResult{
			{Name: "readme", Passed: true, Baseline: true, Source: protocol.VerificationSourceIssue, Attempt: 0},
			{Name: "readme", Passed: true, Source: protocol.VerificationSourceIssue, Attempt: 1},
		},
	})
	if saved1.Evidence != service.RunEvidenceSelfReported || saved1.EvidenceChecks != 0 {
		t.Fatalf("first run evidence = %q (%d), want self_reported (0)", saved1.Evidence, saved1.EvidenceChecks)
	}

	// Second run: definition unchanged -> bundle marks PassedAtBaseline, run requests done, settles to in_review instead of self-completing.
	run2ID := f.seedRun(t, issue.ID)
	bundle2 := f.mustClaim(t, run2ID)
	if bundle2.DoneCheckBaseline || len(bundle2.DoneChecks) != 1 || !bundle2.DoneChecks[0].PassedAtBaseline {
		t.Fatalf("second bundle done checks = %+v (baseline=%v), want PassedAtBaseline=true", bundle2.DoneChecks, bundle2.DoneCheckBaseline)
	}
	if _, err := f.runs.StartRun(ctx, f.ws, f.owner, run2ID, protocol.StartRunRequest{
		RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation,
		ContextAck: &protocol.RunContextAck{WorkspaceStrategy: "repo_worktree"},
	}); err != nil {
		t.Fatal(err)
	}
	principal, err := f.runs.AuthenticateRunToken(ctx, bundle2.RunToken)
	if err != nil {
		t.Fatal(err)
	}
	runCtx := service.WithRunPrincipal(ctx, principal, bundle2.RunToken)
	moved, err := f.issues.Move(runCtx, f.ws, issue.Identifier, service.IssueMoveInput{StatusKey: "done"})
	if err != nil {
		t.Fatal(err)
	}
	if moved.CompletionReview == nil || !moved.CompletionReview.Pending {
		t.Fatalf("move completion review = %+v, want pending", moved.CompletionReview)
	}
	if _, err := f.pool.Exec(ctx, `
		INSERT INTO comments (workspace_id, issue_id, author_type, author_id, body, mentions, issue_seq, created_at, updated_at, source_run_id)
		VALUES ($1, $2, 'agent', $3, 'delivery report', '[]', 1002, now(), now(), $4)`, f.ws, issue.ID, f.agent, run2ID); err != nil {
		t.Fatal(err)
	}
	saved2 := f.finishEvidenceRun(t, run2ID, protocol.FinishRunRequest{
		Outcome: "completed",
		Verification: []protocol.VerificationCheckResult{
			{Name: "readme", Passed: true, Source: protocol.VerificationSourceIssue, Attempt: 1},
		},
	})
	if saved2.Evidence != service.RunEvidenceSelfReported || saved2.EvidenceChecks != 0 {
		t.Fatalf("second run evidence = %q (%d), want self_reported (0)", saved2.Evidence, saved2.EvidenceChecks)
	}
	afterRun2, err := f.issues.Get(ctx, f.ws, issue.Identifier)
	if err != nil {
		t.Fatal(err)
	}
	if afterRun2.StatusKey != "in_review" || afterRun2.SelfCompleted {
		t.Fatalf("issue after run 2 = status %q self_completed %v, want in_review and false", afterRun2.StatusKey, afterRun2.SelfCompleted)
	}

	// Third run: member updates the done check command -> no longer marked baseline-passed -> counts as checked (1).
	later := service.NewIssueService(f.pool, f.q, func() time.Time { return statusNow.Add(time.Hour) }, f.statuses, nil)
	newChecks := []protocol.VerificationCheck{{Name: "readme", Command: "test -f CHANGELOG.md", TimeoutSeconds: 10}}
	if _, err := later.Update(ctx, f.ws, issue.Identifier, service.IssueInput{DoneChecks: &newChecks}); err != nil {
		t.Fatal(err)
	}
	run3ID := f.seedRun(t, issue.ID)
	bundle3 := f.mustClaim(t, run3ID)
	if len(bundle3.DoneChecks) != 1 || bundle3.DoneChecks[0].PassedAtBaseline {
		t.Fatalf("third bundle after command edit = %+v, want PassedAtBaseline=false", bundle3.DoneChecks)
	}
	if _, err := f.runs.StartRun(ctx, f.ws, f.owner, run3ID, protocol.StartRunRequest{
		RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation,
		ContextAck: &protocol.RunContextAck{WorkspaceStrategy: "repo_worktree"},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `INSERT INTO run_diffs (run_id, workspace_id, files_json, total_additions) VALUES ($1, $2, '[{"path":"CHANGELOG.md"}]', 1)`, run3ID, f.ws); err != nil {
		t.Fatal(err)
	}
	saved3 := f.finishEvidenceRun(t, run3ID, protocol.FinishRunRequest{
		Outcome: "completed",
		Verification: []protocol.VerificationCheckResult{
			{Name: "readme", Passed: true, Source: protocol.VerificationSourceIssue, Attempt: 1},
		},
	})
	if saved3.Evidence != service.RunEvidenceChecked || saved3.EvidenceChecks != 1 {
		t.Fatalf("third run evidence = %q (%d), want checked (1)", saved3.Evidence, saved3.EvidenceChecks)
	}
}
