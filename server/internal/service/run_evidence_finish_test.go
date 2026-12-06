package service_test

import (
	"encoding/json"
	"strings"
	"testing"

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
		if row.Status != "failed" || row.Evidence != "" || !strings.Contains(row.FailureMessage, "no project verification command") {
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
