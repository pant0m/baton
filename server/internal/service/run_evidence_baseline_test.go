package service

import (
	"testing"

	"baton/server/pkg/protocol"
)

func TestBaselineResultsAreNotEvidence(t *testing.T) {
	baseline := protocol.VerificationCheckResult{Name: "tests", Passed: true, Baseline: true, Source: "issue"}
	if level, n := RunEvidenceLevel(RunEvidenceInput{Status: "completed", Verification: []protocol.VerificationCheckResult{baseline}}); level != RunEvidenceSelfReported || n != 0 {
		t.Fatalf("a check that only passed before the work started gave %q with %d checks", level, n)
	}
	failedBefore := protocol.VerificationCheckResult{Name: "tests", ExitCode: 1, Baseline: true, Source: "issue", Attempt: 3}
	passedAfter := protocol.VerificationCheckResult{Name: "tests", Passed: true, Source: "issue", Attempt: 1}
	if got := lastFailingChecks([]protocol.VerificationCheckResult{failedBefore, passedAfter}); len(got) != 0 {
		t.Fatalf("a baseline failure was carried as the run failure: %+v", got)
	}
}
