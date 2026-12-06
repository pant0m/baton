package service

import (
	"baton/server/pkg/protocol"
)

const (
	RunEvidenceChecked      = "checked"
	RunEvidenceSelfReported = "self_reported"
	RunEvidenceNoChange     = "no_change"
	RunEvidenceCheckFailed  = "check_failed"
)

// isolatedWorkspaceStrategies are the executor workspaces created for one run,
// where an empty diff reliably means the run changed nothing.
var isolatedWorkspaceStrategies = map[string]bool{
	"repo_worktree":   true,
	"local_worktree":  true,
	"docker_worktree": true,
}

type RunEvidenceInput struct {
	Chat           bool
	Status         string
	FailureMessage string
	Verification   []protocol.VerificationCheckResult
	// IsolatedWorkdir reports that the run worked in its own worktree.
	IsolatedWorkdir bool
	// Produced reports a code change, a comment or a deliverable from the run.
	Produced bool
}

// RunEvidenceLevel reports what backs a finished issue run and how many
// distinct command checks passed on their latest attempt. It never changes the
// run's outcome.
func RunEvidenceLevel(in RunEvidenceInput) (string, int) {
	if in.Chat {
		return "", 0
	}
	switch in.Status {
	case "failed":
		if isCheckFailureMessage(in.FailureMessage) {
			return RunEvidenceCheckFailed, 0
		}
		return "", 0
	case "completed":
	default:
		return "", 0
	}
	if in.IsolatedWorkdir && !in.Produced {
		return RunEvidenceNoChange, 0
	}
	if passed := passedCheckCount(in.Verification); passed > 0 {
		return RunEvidenceChecked, passed
	}
	return RunEvidenceSelfReported, 0
}

func isCheckFailureMessage(message string) bool {
	return message == runVerificationFailed || message == runVerificationRepeated
}

func passedCheckCount(results []protocol.VerificationCheckResult) int {
	latest := make(map[string]protocol.VerificationCheckResult, len(results))
	for _, r := range results {
		if prev, ok := latest[r.Name]; !ok || r.Attempt >= prev.Attempt {
			latest[r.Name] = r
		}
	}
	count := 0
	for _, r := range latest {
		if r.Passed {
			count++
		}
	}
	return count
}
