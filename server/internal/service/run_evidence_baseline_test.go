package service

import (
	"testing"

	"baton/server/pkg/protocol"
)

func TestBaselineResultsAreNotEvidence(t *testing.T) {
	t.Parallel()
	baseline := protocol.VerificationCheckResult{Name: "tests", Passed: true, Baseline: true, Source: "issue"}
	rerun := protocol.VerificationCheckResult{Name: "tests", Passed: true, Source: "issue", Attempt: 1}
	if level, n := RunEvidenceLevel(RunEvidenceInput{Status: "completed", Verification: []protocol.VerificationCheckResult{baseline}}); level != RunEvidenceSelfReported || n != 0 {
		t.Fatalf("a check that only passed before the work started gave %q with %d checks", level, n)
	}
	if level, n := RunEvidenceLevel(RunEvidenceInput{
		Status: "completed", IsolatedWorkdir: true, Produced: true,
		Verification: []protocol.VerificationCheckResult{baseline, rerun},
	}); level != RunEvidenceSelfReported || n != 0 {
		t.Fatalf("rerunning a baseline-passed issue check gave %q with %d checks, want self_reported (0)", level, n)
	}
	if level, n := RunEvidenceLevel(RunEvidenceInput{
		Status: "completed", IsolatedWorkdir: true, Produced: false,
		Verification: []protocol.VerificationCheckResult{baseline, rerun},
	}); level != RunEvidenceNoChange || n != 0 {
		t.Fatalf("untouched worktree with baseline-passed issue check gave %q with %d checks, want no_change (0)", level, n)
	}
	failedBefore := protocol.VerificationCheckResult{Name: "status-fixed", ExitCode: 1, Baseline: true, Source: "issue", Attempt: 0}
	passedAfter := protocol.VerificationCheckResult{Name: "status-fixed", Passed: true, Source: "issue", Attempt: 2}
	if level, n := RunEvidenceLevel(RunEvidenceInput{
		Status: "completed", Produced: true,
		Verification: []protocol.VerificationCheckResult{baseline, failedBefore, rerun, passedAfter},
	}); level != RunEvidenceChecked || n != 1 {
		t.Fatalf("one baseline-passed and one newly-passing check gave %q (%d), want checked (1)", level, n)
	}
	projectSameName := protocol.VerificationCheckResult{Name: "tests", Passed: true, Attempt: 1}
	if level, n := RunEvidenceLevel(RunEvidenceInput{
		Status: "completed", Produced: true,
		Verification: []protocol.VerificationCheckResult{baseline, rerun, projectSameName},
	}); level != RunEvidenceChecked || n != 1 {
		t.Fatalf("project check sharing name with baseline-passed issue check gave %q (%d), want checked (1)", level, n)
	}
	failedAttempt3 := protocol.VerificationCheckResult{Name: "tests", ExitCode: 1, Baseline: true, Source: "issue", Attempt: 3}
	passedAttempt1 := protocol.VerificationCheckResult{Name: "tests", Passed: true, Source: "issue", Attempt: 1}
	if got := lastFailingChecks([]protocol.VerificationCheckResult{failedAttempt3, passedAttempt1}); len(got) != 0 {
		t.Fatalf("a baseline failure was carried as the run failure: %+v", got)
	}
}
