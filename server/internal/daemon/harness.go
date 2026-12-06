package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"baton/server/pkg/agent"
	"baton/server/pkg/agent/warmpool"
	"baton/server/pkg/protocol"
	"github.com/google/uuid"
)

const (
	FailureCodeVerificationFailed = "verification_failed"

	maxVerificationRepairAttempts = 2
	defaultVerificationTimeout    = 120 * time.Second
	maxVerificationOutputBytes    = 4096
	maxVerificationResults        = 50
	verificationRepairTurnTimeout = 5 * time.Minute
)

// hasWorktreeCodeChanges reports whether the workspace has any committed or
// uncommitted changes compared to its baseline commit. When no git repository
// or baseline commit is present, it conservatively returns true so checks run.
func hasWorktreeCodeChanges(ctx context.Context, cfg WorkspaceConfig, work *workspace) bool {
	if work == nil {
		return true
	}
	baseCommit := work.initialCommit
	if work.localWorktree != nil && work.localWorktree.baseCommit != "" {
		baseCommit = work.localWorktree.baseCommit
	}
	dir := work.Name()
	if baseCommit == "" || dir == "" || !isGitRepository(ctx, dir) {
		return true
	}
	runner := localGit(cfg)
	if _, err := runner.Combined(ctx, dir, "diff", "--quiet", baseCommit); err != nil {
		return true
	}
	status, err := runner.Output(ctx, dir, "status", "--porcelain")
	if err != nil || status != "" {
		return true
	}
	return false
}

// buildVerificationRepairPrompt builds a focused repair prompt containing ONLY
// the failing checks, their exit codes, and redacted tail output snippets.
func buildVerificationRepairPrompt(failing []protocol.VerificationCheckResult, attempt, maxRepairs int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Pre-completion verification failed (repair attempt %d of %d). Fix ONLY the failing verification checks below, do not break passing checks, and avoid posting comments or changing issue status.\n", attempt, maxRepairs)
	for _, check := range failing {
		fmt.Fprintf(&b, "\n### Failing check: %s\n", check.Name)
		fmt.Fprintf(&b, "- Exit code: %d\n", check.ExitCode)
		if snippet := strings.TrimSpace(check.OutputSnippet); snippet != "" {
			b.WriteString("- Output (tail):\n```\n")
			b.WriteString(snippet)
			b.WriteString("\n```\n")
		}
	}
	b.WriteString("\nFix the underlying cause, verify locally, and reply concisely once ready for re-verification.\n")
	return b.String()
}

// runPreCompleteVerification executes deterministic verification checks (from
// project verification policy and bridged plugin PreComplete/Stop command hooks)
// inside work.Name() (or inside options.Container when docker_worktree is active),
// emits canonical tool_start/tool_end events, optionally runs bounded repair turns,
// and updates outcome.Verification and failure state when any blocking check fails.
// It returns true if at least one repair turn ran.
func (d *daemon) runPreCompleteVerification(
	parent, ctx context.Context,
	runID uuid.UUID,
	work *workspace,
	bundle *protocol.RunExecutionBundle,
	policy *effectiveVerificationPolicy,
	options agent.RunOptions,
	outcome *runExecutionOutcome,
	runRedactor *agent.Redactor,
	eventSeq *atomic.Int64,
) (ranRepair bool) {
	if bundle == nil || work == nil || outcome == nil {
		return false
	}
	if policy == nil {
		policy = mergeVerificationPolicy(bundle.Verification, extractedPluginHooks{})
	}
	if policy == nil || len(policy.Checks) == 0 {
		return false
	}
	if outcome.Outcome != "completed" || ctx.Err() != nil {
		return false
	}
	if bundle.Run.Scope == "chat" {
		return false
	}

	maxRepairs := policy.MaxRepairAttempts
	if maxRepairs < 0 {
		maxRepairs = 0
	}
	if maxRepairs > maxVerificationRepairAttempts {
		maxRepairs = maxVerificationRepairAttempts
	}

	var allResults []protocol.VerificationCheckResult
	var lastRepairableFailing []protocol.VerificationCheckResult
	var lastBlockingFailing []protocol.VerificationCheckResult
	var previousFingerprint string
	repeated := false

	for attempt := 1; attempt <= maxRepairs+1; attempt++ {
		if ctx.Err() != nil {
			outcome.Outcome = "cancelled"
			outcome.FinalText = ""
			return ranRepair
		}
		codeChanged := hasWorktreeCodeChanges(ctx, WorkspaceConfig{AllowFileGitURLs: d.cfg.AllowFileGitURLs}, work)
		lastRepairableFailing = nil
		lastBlockingFailing = nil

		for idx, ec := range policy.Checks {
			check := ec.Check
			if ctx.Err() != nil {
				outcome.Outcome = "cancelled"
				outcome.FinalText = ""
				return ranRepair
			}
			if strings.EqualFold(strings.TrimSpace(check.When), "on_code_change") && !codeChanged {
				continue
			}

			timeout := defaultVerificationTimeout
			if check.TimeoutSeconds > 0 {
				timeout = time.Duration(check.TimeoutSeconds) * time.Second
			}

			callID := fmt.Sprintf("baton-verify-%d-%d", attempt, idx+1)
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

			cmdEnv := bundle.Agent.EnvVars
			if len(ec.ExtraEnv) > 0 {
				cmdEnv = make(map[string]string, len(bundle.Agent.EnvVars)+len(ec.ExtraEnv))
				maps.Copy(cmdEnv, bundle.Agent.EnvVars)
				maps.Copy(cmdEnv, ec.ExtraEnv)
			}

			cmdRes, runErr := agent.RunVerificationCommand(ctx, agent.CommandSpec{
				Command:     check.Command,
				Dir:         work.Name(),
				EnvVars:     cmdEnv,
				Timeout:     timeout,
				OutputLimit: maxVerificationOutputBytes,
				Redactor:    runRedactor,
				Container:   container,
			})
			if ctx.Err() != nil {
				outcome.Outcome = "cancelled"
				outcome.FinalText = ""
				return ranRepair
			}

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

			res := protocol.VerificationCheckResult{
				Name:          check.Name,
				Passed:        passed,
				ExitCode:      cmdRes.ExitCode,
				DurationMS:    cmdRes.DurationMS,
				Attempt:       attempt,
				OutputSnippet: snippet,
				Source:        ec.Source,
			}
			allResults = append(allResults, res)
			if !passed {
				if ec.TriggerRepair {
					lastRepairableFailing = append(lastRepairableFailing, res)
				}
				if ec.BlockOnFailure {
					lastBlockingFailing = append(lastBlockingFailing, res)
				}
			}
		}

		if repeated, previousFingerprint = repeatedFailure(lastRepairableFailing, previousFingerprint); repeated {
			break
		}
		if len(lastRepairableFailing) == 0 || attempt > maxRepairs {
			break
		}
		ranRepair = true
		d.runVerificationRepairTurn(parent, ctx, runID, options, outcome, lastRepairableFailing, attempt, maxRepairs, runRedactor, eventSeq)
	}

	if len(allResults) > maxVerificationResults {
		allResults = allResults[len(allResults)-maxVerificationResults:]
	}
	outcome.Verification = allResults

	if len(lastBlockingFailing) > 0 {
		names := make([]string, 0, len(lastBlockingFailing))
		for _, f := range lastBlockingFailing {
			names = append(names, f.Name)
		}
		outcome.Outcome = "failed"
		outcome.FailureKind = agent.FailurePermanent
		outcome.FailureCode = FailureCodeVerificationFailed
		outcome.FailureMessage = sanitizeRunText(fmt.Sprintf("verification failed: %s", strings.Join(names, ", ")), runRedactor)
		outcome.FinalText = ""
		if repeated {
			outcome.FailureCode = FailureCodeVerificationRepeated
		}
		outcome.ChangedFiles = worktreeChangedFiles(ctx, WorkspaceConfig{AllowFileGitURLs: d.cfg.AllowFileGitURLs}, work)
	}
	return ranRepair
}

func (d *daemon) emitSyntheticEvent(
	parent context.Context,
	runID uuid.UUID,
	redactor *agent.Redactor,
	eventSeq *atomic.Int64,
	kind string,
	payload any,
) {
	if d.client == nil || eventSeq == nil {
		return
	}
	if redactor == nil {
		redactor = d.client.redactor
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return
	}
	redacted, err := redactor.RedactRunEvent(kind, raw)
	if err != nil {
		return
	}
	seq := eventSeq.Add(1)
	item := protocol.RunEventItem{
		Seq:       seq,
		Kind:      kind,
		Payload:   redacted,
		CreatedAt: time.Now().UTC(),
	}
	deliveryCtx, cancel := context.WithTimeout(parent, 10*time.Second)
	defer cancel()
	if err := retryRunDelivery(deliveryCtx, func(reqCtx context.Context) error {
		ack, err := d.client.PostEvents(reqCtx, runID, protocol.EventsBatchRequest{
			RuntimeID:  d.runtime.ID,
			Generation: d.runtime.Generation,
			Events:     []protocol.RunEventItem{item},
		})
		if err == nil && ack.AckedSeq != seq {
			return fmt.Errorf("daemon API acknowledged seq %d, want %d", ack.AckedSeq, seq)
		}
		return err
	}); err != nil {
		d.log(fmt.Errorf("post verification event %s: %w", kind, err))
	}
}

func (d *daemon) runVerificationRepairTurn(
	parent, ctx context.Context,
	runID uuid.UUID,
	base agent.RunOptions,
	outcome *runExecutionOutcome,
	failing []protocol.VerificationCheckResult,
	attempt, maxRepairs int,
	runRedactor *agent.Redactor,
	eventSeq *atomic.Int64,
) {
	_ = d.runFollowUpTurn(
		parent, ctx, runID, base, outcome,
		buildVerificationRepairPrompt(failing, attempt, maxRepairs),
		verificationRepairTurnTimeout,
		fmt.Sprintf("verification repair turn %d", attempt),
		runRedactor, eventSeq,
	)
}

func (d *daemon) runFollowUpTurn(
	parent, ctx context.Context,
	runID uuid.UUID,
	base agent.RunOptions,
	outcome *runExecutionOutcome,
	prompt string,
	timeout time.Duration,
	label string,
	runRedactor *agent.Redactor,
	eventSeq *atomic.Int64,
) error {
	if d.adapter == nil || ctx.Err() != nil {
		return ctx.Err()
	}
	if timeout <= 0 {
		timeout = verificationRepairTurnTimeout
	}
	turnCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	turnOpts := base
	turnOpts.Mode = "json"
	turnOpts.Prompt = prompt
	turnOpts.WarmPool = nil
	turnOpts.WarmHold = nil
	if base.WarmHold != nil {
		base.WarmHold.Release(false)
	}

	sid := ""
	if outcome != nil {
		sid = outcome.SessionID
	}
	if validSessionID(sid) && agent.PrepareSessionResume(adapterEngineKind(d.adapter), base.SessionDir, sid, base.WorkDir, base.EphemeralWorkDir, hasLocalSession) {
		turnOpts.FreshPrompt = nil
		turnOpts.SessionID = sid
		if base.WarmPool != nil {
			base.WarmPool.Evict(warmpool.SessionKey(d.adapter.Kind(), sid))
		}
	} else {
		turnOpts.SessionID = ""
	}

	session, err := d.adapter.Start(turnCtx, turnOpts)
	if err != nil {
		d.log(fmt.Errorf("start %s: %w", label, err))
		return err
	}

	var drain sync.WaitGroup
	drain.Add(3)
	go func() {
		defer drain.Done()
		if d.client != nil && eventSeq != nil {
			deliveryCtx, stop := context.WithTimeout(parent, timeout+deliveryWindow)
			defer stop()
			if err := d.sendEventsWithGuardrailsAndSeq(deliveryCtx, turnCtx, runID, session.Events(), runRedactor, nil, eventSeq); err != nil {
				for range session.Events() {
				}
			}
			return
		}
		for range session.Events() {
		}
	}()
	go func() {
		defer drain.Done()
		for snap := range session.Usage() {
			if d.client == nil {
				continue
			}
			if runRedactor != nil {
				snap.Provider = runRedactor.RedactString(snap.Provider)
				snap.Model = runRedactor.RedactString(snap.Model)
			}
			_ = retryRunDelivery(parent, func(reqCtx context.Context) error {
				return d.client.PostUsage(reqCtx, runID, protocol.UsageReportRequest{
					RuntimeID: d.runtime.ID, Generation: d.runtime.Generation, Usage: []protocol.UsageSnapshot{snap},
				})
			})
		}
	}()
	go func() {
		defer drain.Done()
		// Follow-up prompts contain only repair instructions. Only the main turn
		// may publish the session used to continue the issue.
		for range session.SessionID() {
		}
	}()

	res, waitErr := session.Wait()
	drain.Wait()
	if waitErr != nil {
		d.log(fmt.Errorf("%s failed: %w", label, waitErr))
		return waitErr
	}
	if res.Outcome == "cancelled" {
		return context.Canceled
	}
	if res.Outcome != "" && res.Outcome != "completed" {
		msg := strings.TrimSpace(res.FailureMessage)
		if msg == "" {
			msg = fmt.Sprintf("%s ended with outcome %q", label, res.Outcome)
		}
		err := errors.New(msg)
		d.log(fmt.Errorf("%s failed: %w", label, err))
		return err
	}
	return nil
}
