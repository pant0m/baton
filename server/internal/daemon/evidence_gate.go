package daemon

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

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

const (
	FailureCodeVerificationRepeated = "verification_repeated"

	maxReportedChangedFiles = 100
)

// repeatedFailure reports whether the failing checks of this verification pass
// fail the same way as the previous pass, and returns this pass's fingerprint.
func repeatedFailure(failing []protocol.VerificationCheckResult, previous string) (bool, string) {
	fingerprint := protocol.FailureFingerprint(failing, "")
	return fingerprint != "" && fingerprint == previous, fingerprint
}

// worktreeChangedFiles lists the files a run changed against its baseline, so
// the next run on the issue knows where the failed attempt left off.
func worktreeChangedFiles(ctx context.Context, cfg WorkspaceConfig, work *workspace) []string {
	if work == nil {
		return nil
	}
	baseCommit := work.initialCommit
	if work.localWorktree != nil && work.localWorktree.baseCommit != "" {
		baseCommit = work.localWorktree.baseCommit
	}
	dir := work.Name()
	if baseCommit == "" || dir == "" || !isGitRepository(ctx, dir) {
		return nil
	}
	runner := localGit(cfg)
	tracked, err := runner.Output(ctx, dir, "diff", "--name-only", "-z", baseCommit)
	if err != nil {
		return nil
	}
	untracked, err := runner.Output(ctx, dir, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return nil
	}
	seen := make(map[string]bool)
	var files []string
	for _, name := range strings.Split(tracked+"\x00"+untracked, "\x00") {
		if name == "" || seen[name] || !utf8.ValidString(name) || strings.ContainsFunc(name, unicode.IsControl) || len(name) > 1024 {
			continue
		}
		seen[name] = true
		files = append(files, name)
	}
	slices.Sort(files)
	if len(files) > maxReportedChangedFiles {
		files = files[:maxReportedChangedFiles]
	}
	return files
}
