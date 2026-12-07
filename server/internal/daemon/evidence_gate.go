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

const missingCheckCommandOutput = "No command is configured for this check. Add a check command to the project resource or the issue's done checks so Baton can run it on this change."

type requiredEvidenceCheck struct {
	PluginName string
	Name       string
}

// enforceRequiredEvidence fails a completed, code-changing run when a bound
// plugin requires evidence and no command check passed. Runs that changed no
// code are not affected.
func (d *daemon) enforceRequiredEvidence(
	ctx context.Context,
	work *workspace,
	outcome *runExecutionOutcome,
	hooks extractedPluginHooks,
	baseline []protocol.VerificationCheckResult,
	doneChecks []protocol.VerificationCheck,
) {
	if len(hooks.RequiredEvidence) == 0 || outcome == nil || outcome.Outcome != "completed" || ctx.Err() != nil {
		return
	}
	if hasPassedCommandCheck(outcome.Verification, baseline, doneChecks) {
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
	outcome.FailureMessage = fmt.Sprintf("no check command (the project's or the issue's) checked this code change: %s", strings.Join(names, ", "))
	outcome.FinalText = ""
}

type verificationCheckKey struct {
	source string
	name   string
}

// hasPassedCommandCheck reports whether any check passed on its latest attempt,
// excluding issue done checks that already passed at their baseline.
func hasPassedCommandCheck(
	results []protocol.VerificationCheckResult,
	baseline []protocol.VerificationCheckResult,
	doneChecks []protocol.VerificationCheck,
) bool {
	var baselinePassed map[verificationCheckKey]bool
	markBaselinePassed := func(key verificationCheckKey) {
		if baselinePassed == nil {
			baselinePassed = make(map[verificationCheckKey]bool)
		}
		baselinePassed[key] = true
	}
	for _, r := range baseline {
		if r.Baseline && r.Passed {
			markBaselinePassed(verificationCheckKey{source: r.Source, name: r.Name})
		}
	}
	for _, check := range doneChecks {
		if check.PassedAtBaseline {
			markBaselinePassed(verificationCheckKey{source: protocol.VerificationSourceIssue, name: check.Name})
		}
	}
	latest := make(map[verificationCheckKey]protocol.VerificationCheckResult, len(results))
	for _, r := range results {
		key := verificationCheckKey{source: r.Source, name: r.Name}
		if r.Baseline {
			if r.Passed {
				markBaselinePassed(key)
			}
			continue
		}
		if prev, ok := latest[key]; !ok || r.Attempt >= prev.Attempt {
			latest[key] = r
		}
	}
	for key, r := range latest {
		if r.Passed && !baselinePassed[key] {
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

// writePreviousRunFailure tells the next run on the issue which checks the
// previous run failed, with their output tail and the files it had changed.
func writePreviousRunFailure(prompt *strings.Builder, failure *protocol.PreviousRunFailure) {
	if failure == nil || len(failure.Checks) == 0 {
		return
	}
	prompt.WriteString("\n## Previous Run Failed a Check\n")
	if failure.Repeated {
		fmt.Fprintf(prompt, "The previous run on this issue (run %s) failed the checks below the same way twice, so repairing again within that run was stopped.\n", failure.RunID)
	} else {
		fmt.Fprintf(prompt, "The previous run on this issue (run %s) ended because the checks below failed.\n", failure.RunID)
	}
	for _, check := range failure.Checks {
		fmt.Fprintf(prompt, "\n### Failing check: %s\n- Exit code: %d\n", check.Name, check.ExitCode)
		if snippet := strings.TrimSpace(check.OutputSnippet); snippet != "" {
			prompt.WriteString("- Output (tail):\n```\n")
			prompt.WriteString(strings.ReplaceAll(snippet, "```", "'''"))
			prompt.WriteString("\n```\n")
		}
	}
	if len(failure.ChangedFiles) > 0 {
		fmt.Fprintf(prompt, "\nFiles changed by that run: %s\n", strings.Join(failure.ChangedFiles, ", "))
	}
	prompt.WriteString("Start from this failure: find its cause before changing anything else. Baton runs the same checks again before this run completes.\n")
}
