package daemon

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"baton/server/pkg/agent"
	"baton/server/pkg/protocol"
	"github.com/google/uuid"
)

// withIssueDoneChecks adds an issue's done checks to the effective policy. They
// block completion and get at least one repair turn. They are kept beside
// project checks of the same name because they are a different check.
func withIssueDoneChecks(policy *effectiveVerificationPolicy, done []protocol.VerificationCheck) *effectiveVerificationPolicy {
	if len(done) == 0 {
		return policy
	}
	out := effectiveVerificationPolicy{}
	if policy != nil {
		out = *policy
		out.Checks = slices.Clone(policy.Checks)
	}
	for _, check := range done {
		out.Checks = append(out.Checks, effectiveVerificationCheck{
			Check:          check,
			BlockOnFailure: true,
			TriggerRepair:  true,
			Source:         protocol.VerificationSourceIssue,
		})
	}
	out.MaxRepairAttempts = max(out.MaxRepairAttempts, 1)
	return &out
}

// withBaselineResults puts baseline results first and keeps the total within
// the limit the server accepts, dropping the oldest other results.
func withBaselineResults(baseline, results []protocol.VerificationCheckResult) []protocol.VerificationCheckResult {
	if len(baseline) == 0 {
		return results
	}
	if room := maxVerificationResults - len(baseline); len(results) > room {
		results = results[len(results)-room:]
	}
	return append(slices.Clone(baseline), results...)
}

// runDoneCheckBaseline runs the issue's done checks once before the agent
// starts, so a check that already passes can be shown as not proving the work.
func (d *daemon) runDoneCheckBaseline(
	parent, ctx context.Context,
	runID uuid.UUID,
	work *workspace,
	bundle *protocol.RunExecutionBundle,
	options agent.RunOptions,
	runRedactor *agent.Redactor,
	eventSeq *atomic.Int64,
) []protocol.VerificationCheckResult {
	if bundle == nil || work == nil || !bundle.DoneCheckBaseline || bundle.Run.Scope == "chat" {
		return nil
	}
	var results []protocol.VerificationCheckResult
	for idx, check := range bundle.DoneChecks {
		if ctx.Err() != nil {
			return results
		}
		res := d.runVerificationCheckOnce(parent, ctx, runID, work, bundle, check, options, fmt.Sprintf("baton-baseline-%d", idx+1), 0, runRedactor, eventSeq)
		res.Source = protocol.VerificationSourceIssue
		res.Baseline = true
		results = append(results, res)
	}
	return results
}

// runVerificationCheckOnce runs one check in the run's working directory with
// the same container and environment rules as pre-completion verification.
func (d *daemon) runVerificationCheckOnce(
	parent, ctx context.Context,
	runID uuid.UUID,
	work *workspace,
	bundle *protocol.RunExecutionBundle,
	check protocol.VerificationCheck,
	options agent.RunOptions,
	callID string,
	attempt int,
	runRedactor *agent.Redactor,
	eventSeq *atomic.Int64,
) protocol.VerificationCheckResult {
	timeout := defaultVerificationTimeout
	if check.TimeoutSeconds > 0 {
		timeout = time.Duration(check.TimeoutSeconds) * time.Second
	}
	toolName := "baton_verify:" + check.Name
	d.emitSyntheticEvent(parent, runID, runRedactor, eventSeq, protocol.EventKindToolStart, protocol.ToolEventPayload{
		CallID: callID,
		Name:   toolName,
		Args:   protocol.RawJSON(map[string]any{"command": check.Command, "attempt": attempt}),
	})
	var container *agent.ContainerSpec
	if work.strategy == "docker_worktree" && options.Container != nil {
		copySpec := *options.Container
		copySpec.Mounts = slices.Clone(options.Container.Mounts)
		container = &copySpec
	}
	cmdRes, runErr := agent.RunVerificationCommand(ctx, agent.CommandSpec{
		Command:     check.Command,
		Dir:         work.Name(),
		EnvVars:     bundle.Agent.EnvVars,
		Timeout:     timeout,
		OutputLimit: maxVerificationOutputBytes,
		Redactor:    runRedactor,
		Container:   container,
	})
	passed := runErr == nil && !cmdRes.TimedOut && cmdRes.ExitCode == 0
	snippet := cmdRes.Output
	if snippet == "" && runErr != nil {
		snippet = runErr.Error()
	}
	snippet = truncateUTF8(sanitizeRunText(snippet, runRedactor), maxVerificationOutputBytes)
	dur := cmdRes.DurationMS
	d.emitSyntheticEvent(parent, runID, runRedactor, eventSeq, protocol.EventKindToolEnd, protocol.ToolEventPayload{
		CallID:     callID,
		Name:       toolName,
		Result:     protocol.RawJSON(map[string]any{"passed": passed, "exit_code": cmdRes.ExitCode, "output": snippet}),
		IsError:    !passed,
		DurationMs: &dur,
	})
	return protocol.VerificationCheckResult{
		Name:          check.Name,
		Passed:        passed,
		ExitCode:      cmdRes.ExitCode,
		DurationMS:    cmdRes.DurationMS,
		Attempt:       attempt,
		OutputSnippet: snippet,
	}
}

func writeDoneChecksPrompt(prompt *strings.Builder, checks []protocol.VerificationCheck) {
	if len(checks) == 0 {
		return
	}
	prompt.WriteString("\nDone checks: Baton runs these commands in the working directory before the run completes, and the run fails if one fails.\n")
	for _, check := range checks {
		fmt.Fprintf(prompt, "- %s: `%s`\n", check.Name, check.Command)
	}
}
