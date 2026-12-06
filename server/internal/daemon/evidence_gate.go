package daemon

import (
	"context"
	"fmt"
	"strings"

	"baton/server/pkg/agent"
	"baton/server/pkg/protocol"
)

const FailureCodeVerificationMissing = "verification_missing"

const missingCheckCommandOutput = "No command is configured for this check. Add a verification command to the project resource so Baton can run it on this change."

type requiredEvidenceCheck struct {
	PluginName string
	Name       string
}

// enforceRequiredEvidence fails a completed, code-changing run when a bound
// plugin requires evidence and no command check passed. Runs that changed no
// code are not affected.
func (d *daemon) enforceRequiredEvidence(ctx context.Context, work *workspace, outcome *runExecutionOutcome, hooks extractedPluginHooks) {
	if len(hooks.RequiredEvidence) == 0 || outcome == nil || outcome.Outcome != "completed" || ctx.Err() != nil {
		return
	}
	if hasPassedCommandCheck(outcome.Verification) {
		return
	}
	if !hasWorktreeCodeChanges(ctx, WorkspaceConfig{AllowFileGitURLs: d.cfg.AllowFileGitURLs}, work) {
		return
	}
	attempt := 1
	for _, r := range outcome.Verification {
		attempt = max(attempt, r.Attempt)
	}
	names := make([]string, 0, len(hooks.RequiredEvidence))
	for _, req := range hooks.RequiredEvidence {
		names = append(names, req.Name)
		outcome.Verification = append(outcome.Verification, protocol.VerificationCheckResult{
			Name: req.Name, Passed: false, ExitCode: -1, Attempt: attempt, OutputSnippet: missingCheckCommandOutput,
		})
	}
	if len(outcome.Verification) > maxVerificationResults {
		outcome.Verification = outcome.Verification[len(outcome.Verification)-maxVerificationResults:]
	}
	outcome.Outcome = "failed"
	outcome.FailureKind = agent.FailurePermanent
	outcome.FailureCode = FailureCodeVerificationMissing
	outcome.FailureMessage = fmt.Sprintf("no project verification command checked this code change: %s", strings.Join(names, ", "))
	outcome.FinalText = ""
}

// hasPassedCommandCheck reports whether any check passed on its latest attempt.
func hasPassedCommandCheck(results []protocol.VerificationCheckResult) bool {
	latest := make(map[string]protocol.VerificationCheckResult, len(results))
	for _, r := range results {
		if prev, ok := latest[r.Name]; !ok || r.Attempt >= prev.Attempt {
			latest[r.Name] = r
		}
	}
	for _, r := range latest {
		if r.Passed {
			return true
		}
	}
	return false
}
