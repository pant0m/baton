package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"baton/server/pkg/agent"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
	"baton/server/pkg/protocol"
)

const (
	runInvalidPath            = "run failed (local directory is outside the daemon browse root, unavailable, or changed)"
	runMachineMismatch        = "run failed (local directory belongs to another machine)"
	runRepositoryLFSFailed    = "run failed (repository LFS checkout failed)"
	runRepositoryAuthRequired = "run failed (repository access requires a token)"
	runInvalidRepository      = "run failed (repository URL or ref is not allowed)"
	runIncompatibleWorktree   = "run failed (existing issue worktree does not match the selected repository)"
	runInvalidRef             = "run failed (repository ref does not identify a commit)"

	runHeartbeatExpired         = "run failed (runtime heartbeat expired)"
	runGenerationReplaced       = "run failed (runtime generation replaced)"
	runRuntimeOffline           = "run failed (target runtime offline)"
	runWorktreeUnsupported      = "run failed (runtime does not support local worktree mode)"
	runDockerSandboxUnsupported = "run failed (runtime does not support docker worktree sandbox)"
	runWorktreeNotGitRepo       = "run failed (local directory is not a git repository)"
	runWorktreeNoCommits        = "run failed (git repository has no commits)"
	runWorktreeUntrackedLimit   = "run failed (untracked files exceed worktree replay limit)"
	runWorktreeReplayFailed     = "run failed (could not replay uncommitted local changes)"
	runWorktreeBranchCheckedOut = "run failed (the task branch is checked out elsewhere; switch that checkout to another branch and retry)"
	runWorktreeUnresolvedMerge  = "run failed (unresolved merge conflicts remain; worktree preserved on disk)"
	runWorktreeDeliveryRefused  = "run failed (worktree could not be finalized; changes preserved on disk)"
	runBudgetExceeded           = "run failed (single-run budget exceeded)"
	runDoomLoopDetected         = "run failed (doom-loop detected: repeated tool calls)"
	runDiffUploadFailed         = "run failed (Git diff was not delivered)"
	runShipFailed               = "run failed (Git delivery did not complete)"
	runShipLFSUploadFailed      = "run failed (Git LFS objects were not uploaded)"
	runShipSecretDetected       = "run failed (potential secret detected in diff; push blocked)"
	runAuthFailed               = "run failed (CLI authentication failed or expired)"
	runRateLimited              = "run failed (upstream request rate or concurrency limit reached)"
	runQuotaExceeded            = "run failed (upstream model quota or billing limit reached)"
	runVerificationFailed       = "run failed (verification checks failed)"
	runVerificationMissing      = "run failed (code changed but no check command (the project's or the issue's) checked it)"
	runVerificationRepeated     = "run failed (the same verification failure happened twice)"
)

func failureMessageForCode(code string) string {
	switch code {
	case "invalid_path":
		return runInvalidPath
	case "machine_mismatch":
		return runMachineMismatch
	case "repository_lfs_failed":
		return runRepositoryLFSFailed
	case "repository_auth_required":
		return runRepositoryAuthRequired
	case "invalid_repository":
		return runInvalidRepository
	case "incompatible_worktree":
		return runIncompatibleWorktree
	case "invalid_ref":
		return runInvalidRef

	case "worktree_not_git_repo":
		return runWorktreeNotGitRepo
	case "worktree_no_commits":
		return runWorktreeNoCommits
	case "worktree_untracked_limit":
		return runWorktreeUntrackedLimit
	case "worktree_replay_failed":
		return runWorktreeReplayFailed
	case "worktree_branch_checked_out":
		return runWorktreeBranchCheckedOut
	case "worktree_unresolved_conflict":
		return runWorktreeUnresolvedMerge
	case "worktree_delivery_refused":
		return runWorktreeDeliveryRefused
	case "run_budget_exceeded":
		return runBudgetExceeded
	case "run_doom_loop":
		return runDoomLoopDetected
	case "diff_upload_failed":
		return runDiffUploadFailed
	case "ship_failed":
		return runShipFailed
	case "ship_lfs_upload_failed":
		return runShipLFSUploadFailed
	case "ship_secret_detected":
		return runShipSecretDetected
	case "auth_failed":
		return runAuthFailed
	case "rate_limited":
		return runRateLimited
	case "quota_exceeded":
		return runQuotaExceeded
	case "verification_failed":
		return runVerificationFailed
	case "verification_missing":
		return runVerificationMissing
	case "verification_repeated":
		return runVerificationRepeated
	case "runtime_offline":
		return runRuntimeOffline
	case agent.FailureCodeModelUnavailable:
		return runModelUnavailable
	case agent.FailureCodeThinkingLevelUnsupported:
		return runThinkingLevelUnsupported
	case agent.FailureCodeModelUnresponsive:
		return runModelUnresponsive
	case agent.FailureCodeContextExhausted:
		return runContextExhausted
	case agent.FailureCodeContentFiltered:
		return runContentFiltered
	default:
		return ""
	}
}

func PublicRunFailureMessage(status, kind, stored string) string {
	if status == "cancelled" {
		switch stored {
		case runIssueClosed, runIssueReassigned, "runtime_owner_removed", "trigger_member_removed", "agent_archived":
			return stored
		}
	}
	if status != "failed" {
		return ""
	}
	switch stored {
	case runInvalidPath, runMachineMismatch, runInvalidRepository, runRepositoryAuthRequired, runRepositoryLFSFailed, runIncompatibleWorktree, runInvalidRef,
		runHeartbeatExpired, runGenerationReplaced, runRuntimeOffline, runWorktreeUnsupported, runDockerSandboxUnsupported,
		runWorktreeNotGitRepo, runWorktreeNoCommits, runWorktreeUntrackedLimit,
		runWorktreeReplayFailed, runWorktreeUnresolvedMerge, runWorktreeBranchCheckedOut, runWorktreeDeliveryRefused,
		runBudgetExceeded, runDoomLoopDetected, runDiffUploadFailed, runShipSecretDetected, runShipFailed, runShipLFSUploadFailed,
		runAuthFailed, runRateLimited, runQuotaExceeded, runVerificationFailed, runVerificationMissing, runVerificationRepeated, "trigger_member_removed", "agent_access_revoked",
		runModelUnavailable, runThinkingLevelUnsupported, runModelUnresponsive, runContextExhausted, runContentFiltered:
		return stored
	}
	if isDetailedModelFailure(stored) {
		return stored
	}
	switch kind {
	case "transient":
		return "run failed (transient error)"
	case "permanent":
		return "run failed (permanent error)"
	default:
		return "run failed"
	}
}

func validRunGitRef(value string, maxBytes int) bool {
	return len(value) <= maxBytes && utf8.ValidString(value) && !strings.ContainsFunc(value, unicode.IsControl)
}

func (s *RunService) FinishRun(ctx context.Context, wsID, ownerUserID, runID uuid.UUID, req protocol.FinishRunRequest) (protocol.FinishRunResponse, error) {
	if ownerUserID == uuid.Nil {
		return protocol.FinishRunResponse{}, ErrRuntimeForbidden
	}
	if !terminalRun(req.Outcome) {
		return protocol.FinishRunResponse{}, ErrValidation{Field: "outcome", Message: "outcome must be completed, failed or cancelled"}
	}
	if req.FailureKind != "" && req.FailureKind != "transient" && req.FailureKind != "permanent" {
		return protocol.FinishRunResponse{}, ErrValidation{Field: "failure_kind", Message: "failure kind must be transient or permanent"}
	}
	if strings.ContainsRune(req.FailureMessage, 0) {
		return protocol.FinishRunResponse{}, ErrValidation{Field: "failure_message", Message: "failure message must contain no null characters"}
	}
	if strings.ContainsRune(req.SessionID, 0) {
		return protocol.FinishRunResponse{}, ErrValidation{Field: "session_id", Message: "session ID must contain no null characters"}
	}
	if !utf8.ValidString(req.FinalText) || len(req.FinalText) > 256*1024 {
		return protocol.FinishRunResponse{}, ErrValidation{Field: "final_text", Message: "expected at most 256 KiB of UTF-8 text"}
	}
	for _, id := range req.UndeterminedSources {
		if !slices.Contains(req.UnmergedSources, id) {
			return protocol.FinishRunResponse{}, ErrValidation{Field: "undetermined_sources", Message: "expected unmerged issue identifiers"}
		}
	}
	for _, id := range req.UnmergedSources {
		prefix, _, _ := strings.Cut(id, "-")
		if _, ok := parseIssueIdentifier(prefix, id); !ok || !ValidIssuePrefix(prefix) {
			return protocol.FinishRunResponse{}, ErrValidation{Field: "unmerged_sources", Message: "expected issue identifiers"}
		}
	}
	req.BranchName = strings.TrimSpace(req.BranchName)
	if !validRunGitRef(req.BranchName, 256) {
		return protocol.FinishRunResponse{}, ErrValidation{Field: "branch_name", Message: "branch name must be valid UTF-8 of at most 256 bytes without control characters"}
	}
	req.LeftoverRef = strings.TrimSpace(req.LeftoverRef)
	if !validRunGitRef(req.LeftoverRef, 512) {
		return protocol.FinishRunResponse{}, ErrValidation{Field: "leftover_ref", Message: "leftover ref must be valid UTF-8 of at most 512 bytes without control characters"}
	}
	req.PRURL = strings.TrimSpace(req.PRURL)
	if !validRunPRURL(req.PRURL) {
		return protocol.FinishRunResponse{}, ErrValidation{Field: "pr_url", Message: "PR URL must be an HTTP or HTTPS URL of at most 1024 bytes without control characters"}
	}
	if len(req.Verification) > 0 {
		clean, err := sanitizeVerificationResults(req.Verification)
		if err != nil {
			return protocol.FinishRunResponse{}, err
		}
		req.Verification = clean
	}
	if len(req.ChangedFiles) > maxFailedChangedFiles {
		return protocol.FinishRunResponse{}, ErrValidation{Field: "changed_files", Message: "at most 200 changed files are allowed"}
	}
	for _, path := range req.ChangedFiles {
		if path == "" || !validRunGitRef(path, 1024) {
			return protocol.FinishRunResponse{}, ErrValidation{Field: "changed_files", Message: "each changed file must be a path of at most 1024 bytes without control characters"}
		}
	}
	rawFailureMsg := req.FailureMessage
	if req.Outcome == "failed" {
		if (req.FailureCode == "" || req.FailureCode == agent.FailureCodeAuthFailed) && agent.ClassifyFailureCode(rawFailureMsg) == agent.FailureCodeRateLimited {
			req.FailureCode = agent.FailureCodeRateLimited
		}
		// An older executor reports these only in the CLI's words.
		if code := agent.ClassifyFailureCode(rawFailureMsg); req.FailureCode == "" && (code == agent.FailureCodeQuotaExceeded || agent.FailureKindForCode(code) != "") {
			req.FailureCode = code
		}
		if kind := namedFailureKind(req.FailureCode); kind != "" {
			req.FailureKind = kind
		}
		// The next run starts a fresh session instead of resuming one that no longer fits.
		if req.FailureCode == agent.FailureCodeContextExhausted {
			req.SessionID = ""
		}
	}
	req.FailureMessage = failureMessageForCode(req.FailureCode)
	if req.Outcome == "failed" && (req.FailureCode == agent.FailureCodeModelUnavailable || req.FailureCode == agent.FailureCodeThinkingLevelUnsupported) {
		req.FailureMessage = s.modelFailureMessage(ctx, wsID, runID, req.FailureCode)
	}
	if req.Outcome == "failed" && req.FailureMessage == "" && isQuotaOrRateLimitFailure(req.FailureCode, rawFailureMsg, "") {
		req.FailureMessage = runQuotaExceeded
	}
	res, err := s.finishRun(ctx, wsID, ownerUserID, runID, req, 0)
	if err == nil && req.Outcome == "failed" && isQuotaOrRateLimitFailure(req.FailureCode, rawFailureMsg, req.FailureMessage) {
		s.recordQuotaExceededRateLimitBestEffort(ctx, wsID, runID)
	}
	return res, err
}

func isQuotaOrRateLimitFailure(code, rawMessage, mappedMessage string) bool {
	if code == "rate_limited" {
		return false
	}
	if code == "quota_exceeded" || mappedMessage == runQuotaExceeded {
		return true
	}
	return code == "" && agent.ClassifyFailureCode(rawMessage) == agent.FailureCodeQuotaExceeded
}

func (s *RunService) recordQuotaExceededRateLimitBestEffort(ctx context.Context, wsID, runID uuid.UUID) {
	run, err := s.getRunScope(ctx, wsID, runID)
	if err != nil || !run.RuntimeID.Valid {
		return
	}
	now := s.now()
	resetsAt := now.Add(5 * time.Hour)
	if _, err := s.queries.UpsertRuntimeRateLimit(ctx, db.UpsertRuntimeRateLimitParams{
		WorkspaceID:    wsID,
		RuntimeID:      run.RuntimeID.Bytes,
		WindowKind:     "5h",
		UtilizationPct: 100,
		ResetsAt:       pgconv.Timestamptz(resetsAt),
		Detail:         "Upstream quota / rate limit reached",
		UpdatedAt:      now,
	}); err == nil {
		s.publish(wsID, Actor{Type: ActorAgent, ID: run.AgentID}, EventRuntimeChanged, uuid.UUID(run.RuntimeID.Bytes))
	}
}

func sanitizeVerificationResults(in []protocol.VerificationCheckResult) ([]protocol.VerificationCheckResult, error) {
	if len(in) > 50 {
		return nil, ErrValidation{Field: "verification", Message: "at most 50 verification results are allowed"}
	}
	out := make([]protocol.VerificationCheckResult, 0, len(in))
	for _, r := range in {
		name := strings.TrimSpace(strings.ReplaceAll(r.Name, "\x00", ""))
		if name == "" || !utf8.ValidString(name) || len(name) > 128 {
			return nil, ErrValidation{Field: "verification", Message: "each verification result must have a valid name of at most 128 bytes"}
		}
		snippet := strings.ReplaceAll(r.OutputSnippet, "\x00", "")
		if !utf8.ValidString(snippet) {
			snippet = strings.ToValidUTF8(snippet, "")
		}
		if len(snippet) > 4096 {
			snippet = snippet[:4096]
			for len(snippet) > 0 && !utf8.ValidString(snippet) {
				snippet = snippet[:len(snippet)-1]
			}
		}
		dur := r.DurationMS
		if dur < 0 {
			dur = 0
		}
		attempt := r.Attempt
		if attempt < 0 {
			attempt = 0
		}
		if r.Source != "" && r.Source != protocol.VerificationSourceIssue || r.Baseline && r.Source == "" {
			return nil, ErrValidation{Field: "verification", Message: "verification source must be empty or issue, and only issue checks have a baseline"}
		}
		out = append(out, protocol.VerificationCheckResult{
			Name:          name,
			Passed:        r.Passed,
			ExitCode:      r.ExitCode,
			DurationMS:    dur,
			Attempt:       attempt,
			OutputSnippet: snippet,
			Source:        r.Source,
			Baseline:      r.Baseline,
		})
	}
	return out, nil
}

// RecoverOrphanRun rechecks generation and lease under the same locks as FinishRun.
func (s *RunService) RecoverOrphanRun(ctx context.Context, wsID, runID uuid.UUID, expectedGeneration int64, orphanTimeout time.Duration) (protocol.FinishRunResponse, error) {
	return s.finishRun(ctx, wsID, uuid.Nil, runID, protocol.FinishRunRequest{
		Generation: expectedGeneration, Outcome: "failed", FailureKind: "transient",
	}, orphanTimeout)
}

func (s *RunService) finishRun(ctx context.Context, wsID, owner, runID uuid.UUID, req protocol.FinishRunRequest, orphanTimeout time.Duration) (protocol.FinishRunResponse, error) {
	initial, err := s.getRunScope(ctx, wsID, runID)
	if err != nil {
		return protocol.FinishRunResponse{}, err
	}
	if owner != uuid.Nil && initial.RuntimeID != pgconv.UUID(req.RuntimeID) {
		return protocol.FinishRunResponse{}, ErrRuntimeForbidden
	}
	actor := Actor{Type: ActorAgent, ID: initial.AgentID}
	out := protocol.FinishRunResponse{RunID: runID}
	var recordedPendingSources bool
	var initialFallbackRoutes []FallbackRoute
	if !initial.ChatID.Valid && req.Outcome == "failed" && int(initial.RouteIndex) < maxFallbackRoutes {
		if a, aErr := s.queries.GetAgent(ctx, db.GetAgentParams{WorkspaceID: wsID, ID: initial.AgentID}); aErr == nil {
			initialFallbackRoutes = decodeFallbackRoutes(a.FallbackRoutes)
		}
	}
	var finishedIssue db.Issue
	var finished, retry, escalated, failoverRun, continuationRun db.Run
	var parentEscalation db.Run
	var rootCreator uuid.UUID
	var audience *uuid.UUID
	var assistant db.ChatMessage
	var finishedChat db.Chat
	var silentCheckinSuppressed bool
	var discussionReply db.DocComment
	var discussionInbox []db.InboxItem
	var inputChanges []db.RunInput
	var retryInputs []db.RunInput
	var fallbacks []db.Run
	var moved *Issue
	var rebalanced bool
	var changedPeerAsks []db.PeerAsk
	var wakePeerAskers bool
	var settlePendingRunID uuid.UUID
	ctx, inboxHints := WithInboxHints(ctx)
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		var chat db.Chat
		var issue db.Issue
		var position float64
		var rebalanceColumn []db.IssueColumnPositionsRow
		var err error
		if initial.ChatID.Valid {
			chat, err = q.LockChatInternal(ctx, db.LockChatInternalParams{WorkspaceID: wsID, ID: initial.ChatID.Bytes})
			if err != nil {
				return runLookupError(err)
			}
			audience = chatAudience(chat)
		} else {
			if err := lockIssueWorkspaceShare(ctx, q, wsID); err != nil {
				return err
			}
			if req.Outcome == "failed" {
				if _, err := q.LockActiveIssueStatusForUse(ctx, db.LockActiveIssueStatusForUseParams{WorkspaceID: wsID, Key: "todo"}); err != nil {
					return fmt.Errorf("lock todo status for run finish: %w", err)
				}
			}
			issue, position, rebalanceColumn, err = lockRunIssue(ctx, q, wsID, initial.IssueID.Bytes, req.Outcome == "failed")
			if err != nil {
				return err
			}
		}
		finishedIssue = issue
		var runtime db.Runtime
		lockedRuntimes := make(map[uuid.UUID]db.Runtime)
		var runtimeIDs []uuid.UUID
		seenRT := make(map[uuid.UUID]struct{})
		if initial.RuntimeID.Valid {
			id := uuid.UUID(initial.RuntimeID.Bytes)
			runtimeIDs = append(runtimeIDs, id)
			seenRT[id] = struct{}{}
		}
		for i := int(initial.RouteIndex); i < len(initialFallbackRoutes); i++ {
			id := initialFallbackRoutes[i].RuntimeID
			if id == uuid.Nil {
				continue
			}
			if _, ok := seenRT[id]; !ok {
				seenRT[id] = struct{}{}
				runtimeIDs = append(runtimeIDs, id)
			}
		}
		for _, rtID := range sortUUIDs(runtimeIDs) {
			rt, rtErr := q.LockRuntimeForRun(ctx, db.LockRuntimeForRunParams{WorkspaceID: wsID, ID: rtID})
			if initial.RuntimeID.Valid && rtID == uuid.UUID(initial.RuntimeID.Bytes) {
				if owner != uuid.Nil {
					if err := verifyRunRuntime(rt, rtErr, owner, req.Generation); err != nil {
						return err
					}
				} else if rtErr != nil && !errors.Is(rtErr, pgx.ErrNoRows) {
					return fmt.Errorf("lock orphaned run runtime: %w", rtErr)
				}
				if rtErr == nil {
					runtime = rt
					lockedRuntimes[rtID] = rt
				}
				continue
			}
			if rtErr != nil {
				if errors.Is(rtErr, pgx.ErrNoRows) {
					continue
				}
				return fmt.Errorf("lock fallback runtime: %w", rtErr)
			}
			lockedRuntimes[rtID] = rt
		}
		root, squad, rootSquad, agents, err := lockFinishAgents(ctx, q, initial, issue, req.Outcome == "failed")
		if err != nil {
			return err
		}
		agent := agents[initial.AgentID]
		row, err := q.LockRun(ctx, db.LockRunParams{WorkspaceID: wsID, ID: runID})
		if err != nil {
			return runLookupError(err)
		}
		if owner != uuid.Nil {
			if err := checkRunIdentity(row, req.RuntimeID, req.Generation); err != nil {
				return err
			}
		}
		if len(req.UnmergedSources) > 0 && row.IssueID.Valid && (activeRun(row.Status) || row.Status == "cancelled") {
			details, err := json.Marshal(map[string]any{"run_id": row.ID, "identifiers": req.UnmergedSources, "undetermined": req.UndeterminedSources, "count": len(req.UnmergedSources)})
			if err != nil {
				return err
			}
			n, err := q.RecordRunPendingSources(ctx, db.RecordRunPendingSourcesParams{WorkspaceID: wsID, IssueID: row.IssueID.Bytes, ActorID: row.AgentID, Details: details, CreatedAt: s.now()})
			if err != nil {
				return fmt.Errorf("record pending sources: %w", err)
			}
			recordedPendingSources = n > 0
		}
		out.Status = row.Status
		out.FinishedAt = row.FinishedAt.Time
		if terminalRun(row.Status) {
			if row.Status == "completed" && row.PendingCompletionStatusKey != "" {
				settlePendingRunID = row.ID
			}
			if row.Status == "cancelled" && owner != uuid.Nil && (req.BranchName != "" || req.LeftoverRef != "" || req.PRURL != "") &&
				(row.BranchName == "" || row.LeftoverRef == "" || row.PrUrl == "") {
				updated, err := q.SetCancelledRunDelivery(ctx, db.SetCancelledRunDeliveryParams{
					WorkspaceID: wsID, ID: runID, BranchName: req.BranchName, LeftoverRef: req.LeftoverRef, PrUrl: req.PRURL, UpdatedAt: s.now(),
				})
				if err != nil {
					return fmt.Errorf("record cancelled run delivery: %w", err)
				}
				if updated.BranchName != row.BranchName || updated.LeftoverRef != row.LeftoverRef || updated.PrUrl != row.PrUrl {
					finished = updated
				}
			}
			retryID, err := q.GetRunRetry(ctx, db.GetRunRetryParams{WorkspaceID: wsID, RetryOfRunID: pgconv.UUID(runID)})
			if err == nil {
				out.RetryRunID = &retryID
			} else if !errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("read existing run retry: %w", err)
			}
			if owner != uuid.Nil && row.Status == "completed" && row.SessionID != "" {
				if chat.ID != uuid.Nil {
					out.KeepSession = !chat.ArchivedAt.Valid && chat.AgentID == row.AgentID && s.agentSessionStillWanted(ctx, q, wsID, owner, row, agent)
				} else if issue.ID != uuid.Nil && !(strings.TrimSpace(row.ContinuationSummary) != "" && row.ContinuationFreshSession) {
					out.KeepSession = s.issueSessionStillWanted(ctx, q, wsID, owner, row, issue, squad, agent)
				}
			}
			return nil
		}
		now := s.now()
		if owner == uuid.Nil {
			if !activeRun(row.Status) || row.Generation != req.Generation || row.RuntimeID != initial.RuntimeID {
				return nil
			}
			replaced := runtime.ID == uuid.Nil || runtime.Generation > row.Generation
			if !replaced && row.LastHeartbeatAt.Valid && !row.LastHeartbeatAt.Time.Before(now.Add(-orphanTimeout)) {
				return nil
			}
			req.FailureMessage = runHeartbeatExpired
			if replaced {
				req.FailureMessage = runGenerationReplaced
			}
		} else if !activeRun(row.Status) {
			return ErrRunNotActive
		}

		sessionID := row.SessionID
		if req.SessionID != "" && req.Outcome != "cancelled" {
			sessionID = req.SessionID
		}
		saveIssueSession := sessionID != ""
		if saveIssueSession && issue.ID != uuid.Nil && row.RuntimeID.Valid && sessionID != row.SessionID {
			existing, err := q.GetAgentIssueSession(ctx, db.GetAgentIssueSessionParams{WorkspaceID: wsID, AgentID: row.AgentID, IssueID: issue.ID, RuntimeID: row.RuntimeID.Bytes})
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			// A finish without a matching main-turn update cannot transfer the
			// claim receipt from an existing continuation to a different session.
			if existing.SessionID != "" && existing.SessionID != sessionID {
				saveIssueSession = false
				sessionID = row.SessionID
			}
		}
		finished, err = terminateRunTx(ctx, q, row, req.Outcome, req.FailureKind, PublicRunFailureMessage(req.Outcome, req.FailureKind, req.FailureMessage), sessionID, req.BranchName, req.LeftoverRef, req.PRURL, now)
		if err != nil {
			return err
		}
		if len(req.Verification) > 0 {
			encodedVer, err := json.Marshal(req.Verification)
			if err != nil {
				return fmt.Errorf("encode run verification results: %w", err)
			}
			finished, err = q.SetRunVerificationResults(ctx, db.SetRunVerificationResultsParams{
				VerificationResults: encodedVer,
				UpdatedAt:           now,
				WorkspaceID:         wsID,
				ID:                  runID,
			})
			if err != nil {
				return fmt.Errorf("record run verification results: %w", err)
			}
			finished, err = attachVerificationToReceipt(ctx, q, finished, req.Verification, now)
			if err != nil {
				return err
			}
		}
		if issue.ID != uuid.Nil {
			finished, err = recordRunEvidence(ctx, q, issue, finished, req, now)
			if err != nil {
				return err
			}
		}
		out.Status = finished.Status
		out.FinishedAt = finished.FinishedAt.Time
		if chat.ID != uuid.Nil && (!row.ChatID.Valid || row.ChatID.Bytes != chat.ID) {
			return ErrRunForbidden
		}
		inputStatus := "failed"
		if row.Steerable {
			inputStatus = "uncertain"
		}
		inputChanges, err = terminalizeRunInputs(ctx, q, row, inputStatus, "run_ended", now)
		if err != nil {
			return err
		}
		if chat.ID != uuid.Nil {
			docDiscussionReadable := true
			docCanAcceptDiscussionReply := true
			if chat.DocID.Valid {
				if !chat.DocThreadID.Valid {
					docDiscussionReadable = false
					docCanAcceptDiscussionReply = false
				} else {
					docRow, docErr := q.GetDoc(ctx, db.GetDocParams{WorkspaceID: wsID, ID: chat.DocID.Bytes})
					if errors.Is(docErr, pgx.ErrNoRows) {
						docDiscussionReadable = false
						docCanAcceptDiscussionReply = false
					} else if docErr != nil {
						return fmt.Errorf("load discussion document: %w", docErr)
					} else if docRow.Visibility == DocVisibilityPrivate &&
						(docRow.CreatedByType != ActorMember || docRow.CreatedByID == uuid.Nil ||
							chat.OwnerUserID != docRow.CreatedByID ||
							(row.TriggeredByType == ActorMember && row.TriggeredByID != docRow.CreatedByID)) {
						docDiscussionReadable = false
						docCanAcceptDiscussionReply = false
					} else {
						needed := []uuid.UUID{chat.OwnerUserID}
						if row.TriggeredByType == ActorMember && row.TriggeredByID != uuid.Nil && row.TriggeredByID != chat.OwnerUserID {
							needed = append(needed, row.TriggeredByID)
						}
						readers, readErr := q.ConnectedDocReaders(ctx, db.ConnectedDocReadersParams{
							WorkspaceID: wsID,
							DocID:       chat.DocID.Bytes,
							UserIds:     needed,
						})
						if readErr != nil {
							return fmt.Errorf("check discussion document readability: %w", readErr)
						}
						docDiscussionReadable = len(readers) == len(needed)
						docCanAcceptDiscussionReply = docDiscussionReadable || req.Outcome != "completed"
					}
				}
			}
			willRetry := req.Outcome == "failed" && req.FailureKind == "transient" && row.Attempt < 2 && agent.ID != uuid.Nil && !chat.ArchivedAt.Valid && docDiscussionReadable
			assistant, silentCheckinSuppressed, err = finishChatTurn(ctx, q, chat, row, req, sessionID, willRetry, now)
			if err != nil {
				return err
			}
			if silentCheckinSuppressed {
				finishedChat = chat
			}
			if !willRetry && chat.DocThreadID.Valid && docCanAcceptDiscussionReply {
				discussionReply, discussionInbox, err = finishDocDiscussion(ctx, q, chat, row, assistant.Body, req.Outcome, now)
				if err != nil {
					return err
				}
			}
			if willRetry {
				retryCtx := withExplicitRunOrigin(context.WithValue(ctx, appTriggerMemberKey{}, uuid.UUID(row.AppUserID.Bytes)), runRowOriginUserID(row))
				retry, err = enqueueRunRetry(retryCtx, q, row, agent, Actor{Type: row.TriggeredByType, ID: row.TriggeredByID}, now)
				if err != nil {
					return err
				}
				out.RetryRunID = &retry.ID
				var trigger chatTriggerContext
				if err := json.Unmarshal(row.TriggerContext, &trigger); err != nil {
					return err
				}
				if _, err := q.SetChatMessageRun(ctx, db.SetChatMessageRunParams{WorkspaceID: wsID, ChatID: chat.ID, ID: trigger.UserMessageID, RunID: pgconv.UUID(retry.ID), UpdatedAt: now}); err != nil {
					return err
				}
			}
			if agent.ID != uuid.Nil && !chat.ArchivedAt.Valid && docDiscussionReadable {
				for i, input := range inputChanges {
					if input.Kind != "steer_chat" || input.Status != "failed" {
						continue
					}
					saved, fallback, err := fallbackChatInput(ctx, q, chat, agent, input, now)
					if err != nil {
						return err
					}
					inputChanges[i] = saved
					fallbacks = append(fallbacks, fallback)
				}
			}
			if owner != uuid.Nil && finished.Status == "completed" && sessionID != "" && !chat.ArchivedAt.Valid && chat.AgentID == row.AgentID {
				out.KeepSession = s.agentSessionStillWanted(ctx, q, wsID, owner, row, agent)
			}
			return nil
		}
		hasContinuation := req.Outcome == "completed" && strings.TrimSpace(row.ContinuationSummary) != ""
		if hasContinuation && row.ContinuationFreshSession && issue.ID != uuid.Nil {
			if err := q.DeleteAgentIssueSession(ctx, db.DeleteAgentIssueSessionParams{
				WorkspaceID: wsID,
				AgentID:     row.AgentID,
				IssueID:     issue.ID,
			}); err != nil {
				return fmt.Errorf("delete agent issue session for fresh continuation: %w", err)
			}
		} else if req.Outcome == "failed" && req.SessionID == "" && issue.ID != uuid.Nil && row.RuntimeID.Valid {
			if err := q.DeleteAgentIssueSessionForRuntime(ctx, db.DeleteAgentIssueSessionForRuntimeParams{
				WorkspaceID: wsID, AgentID: row.AgentID, IssueID: issue.ID, RuntimeID: row.RuntimeID.Bytes,
			}); err != nil {
				return fmt.Errorf("delete failed issue session: %w", err)
			}
		} else if saveIssueSession && req.Outcome != "cancelled" && issue.ID != uuid.Nil && row.RuntimeID.Valid {
			var syncedIssueSeq int64
			var syncedStatusKey, syncedDescSHA string
			if req.Outcome == "completed" || req.PromptAccepted && req.SessionID != "" {
				var receipt protocol.RunContextReceipt
				syncedIssueSeq = row.ContextSeq
				// An older or unreadable receipt leaves the spec unsynced for the next claim.
				if json.Unmarshal(row.ContextReceipt, &receipt) == nil && receipt.Issue != nil {
					syncedStatusKey = receipt.Issue.StatusKey
					syncedDescSHA = receipt.Issue.SpecSHA
					if len(receipt.Issue.ReviewRoundIDs) > 0 {
						syncedDescSHA += ":" + strings.Join(receipt.Issue.ReviewRoundIDs, ",")
					} else if receipt.Issue.ReviewRoundID != "" {
						syncedDescSHA += ":" + receipt.Issue.ReviewRoundID
					}
				}
			} else if req.SessionID != "" {
				if existing, gErr := q.GetAgentIssueSession(ctx, db.GetAgentIssueSessionParams{
					WorkspaceID: wsID, AgentID: row.AgentID, IssueID: issue.ID, RuntimeID: row.RuntimeID.Bytes,
				}); gErr == nil && existing.SessionID == sessionID {
					syncedIssueSeq = existing.SyncedIssueSeq
					syncedStatusKey = existing.SyncedStatusKey
					syncedDescSHA = existing.SyncedDescriptionSha
				}
			}
			if req.Outcome == "completed" || req.SessionID != "" {
				if err := q.UpsertAgentIssueSession(ctx, db.UpsertAgentIssueSessionParams{
					WorkspaceID:          wsID,
					AgentID:              row.AgentID,
					IssueID:              issue.ID,
					RuntimeID:            row.RuntimeID.Bytes,
					SessionID:            sessionID,
					SyncedIssueSeq:       syncedIssueSeq,
					SyncedStatusKey:      syncedStatusKey,
					SyncedDescriptionSha: syncedDescSHA,
					UpdatedAt:            now,
				}); err != nil {
					return fmt.Errorf("save agent issue session: %w", err)
				}
			}
		}
		if issue.ID == uuid.Nil {
			return nil
		}

		finishIssueTail := func() error {
			if hasContinuation {
				continuationRun, err = maybeEnqueueContinuationRun(ctx, q, wsID, issue, row, squad, agent, now)
				if err != nil || continuationRun.ID != uuid.Nil {
					return err
				}
			}

			isParallelRun := isSquadParallelDescendant(ctx, q, wsID, row)

			if req.Outcome == "completed" {
				if isParallelRun && row.SquadID.Valid && squad.ID != uuid.Nil && squad.Mode == "parallel_review" {
					var err error
					escalated, err = maybeEnqueueSquadSynthesis(ctx, q, wsID, issue, row, squad, agents[squad.LeaderAgentID], now)
					return err
				}
				if row.SquadID.Valid && squad.ID != uuid.Nil && squad.Mode == "maker_checker" && row.AgentID != squad.LeaderAgentID {
					var err error
					escalated, err = maybeEnqueueMakerCheckerReview(ctx, q, wsID, issue, row, squad, agents[squad.LeaderAgentID], now)
					return err
				}
				return nil
			}
			if req.Outcome != "failed" {
				return nil
			}
			if issue.AssigneeType.String == ActorMember {
				round, err := q.LatestReviewState(ctx, db.LatestReviewStateParams{WorkspaceID: wsID, IssueID: issue.ID})
				if err != nil && !errors.Is(err, pgx.ErrNoRows) {
					return err
				}
				if round.State == "pending" {
					return nil
				}
			}
			if agent.ID != uuid.Nil && !agent.ArchivedAt.Valid && int(row.RouteIndex) < maxFallbackRoutes {
				routes := decodeFallbackRoutes(agent.FallbackRoutes)
				primaryOffline := runtime.ID == uuid.Nil || !IsRuntimeOnline(now, runtime.LastHeartbeatAt)
				if nextIdx, hop, reason, matched := matchFallbackRoute(routes, row.RouteIndex, req.FailureCode, req.FailureKind, owner == uuid.Nil, primaryOffline, lockedRuntimes, now); matched {
					retry, err = q.EnqueueFailoverRun(ctx, db.EnqueueFailoverRunParams{AppUserID: row.AppUserID,
						WorkspaceID:            row.WorkspaceID,
						IssueID:                row.IssueID,
						ChatID:                 row.ChatID,
						ChatTurnSeq:            row.ChatTurnSeq,
						SquadID:                row.SquadID,
						IsGuest:                row.IsGuest,
						WorkflowStep:           row.WorkflowStep,
						TriggerContext:         row.TriggerContext,
						RunMode:                "rpc",
						AgentID:                row.AgentID,
						RuntimeID:              pgconv.UUID(hop.RuntimeID),
						TriggerKind:            "failover",
						TriggeredByType:        row.TriggeredByType,
						TriggeredByID:          row.TriggeredByID,
						Attempt:                row.Attempt + 1,
						RetryOfRunID:           pgconv.UUID(row.ID),
						WakeupID:               row.WakeupID,
						RouteIndex:             nextIdx,
						RoutedFromRunID:        pgconv.UUID(row.ID),
						ParentRunID:            pgconv.UUID(row.ID),
						OriginUserID:           runRowOriginUserID(row),
						RouteReason:            reason,
						EffectiveModel:         hop.Model,
						EffectiveThinkingLevel: hop.ThinkingLevel,
						CreatedAt:              now,
					})
					if err != nil {
						return fmt.Errorf("enqueue failover run: %w", err)
					}
					retryInputs, err = copyRetryInputs(ctx, q, row, retry)
					if err != nil {
						return err
					}
					failoverRun = retry
					out.RetryRunID = &retry.ID
					return nil
				}
			}
			if req.FailureKind == "transient" && row.Attempt < 2 && agent.ID != uuid.Nil {
				retryCtx := withExplicitRunOrigin(context.WithValue(ctx, appTriggerMemberKey{}, uuid.UUID(row.AppUserID.Bytes)), runRowOriginUserID(row))
				retry, err = enqueueRunRetry(retryCtx, q, row, agent, Actor{Type: row.TriggeredByType, ID: row.TriggeredByID}, now)
				if err != nil {
					return err
				}
				retryInputs, err = copyRetryInputs(ctx, q, row, retry)
				if err != nil {
					return err
				}
				out.RetryRunID = &retry.ID
				return nil
			}
			if isParallelRun && row.SquadID.Valid && squad.ID != uuid.Nil && squad.Mode == "parallel_review" {
				var err error
				escalated, err = maybeEnqueueSquadSynthesis(ctx, q, wsID, issue, row, squad, agents[squad.LeaderAgentID], now)
				return err
			}
			leader := agents[squad.LeaderAgentID]
			if leader.ID != uuid.Nil && leader.ID != row.AgentID && leader.ID == rootSquad.LeaderAgentID {
				parentEscalation, err = enqueueChildFailure(ctx, q, root, issue, finished, rootSquad, leader, now)
				if err != nil || parentEscalation.ID != uuid.Nil {
					return err
				}
			} else if leader.ID != uuid.Nil && leader.ID != row.AgentID {
				_, err := q.InsertSquadHandoff(ctx, db.InsertSquadHandoffParams{WorkspaceID: wsID, IssueID: issue.ID, SquadID: squad.ID, FromAgentID: row.AgentID,
					ToType: ActorAgent, ToID: leader.ID, RunID: pgconv.UUID(row.ID), Outcome: "escalated_failure", CreatedAt: now})
				if err != nil && !errors.Is(err, pgx.ErrNoRows) {
					return err
				}
				if err == nil {
					escalated, err = enqueueRun(ctx, q, db.EnqueueRunParams{WorkspaceID: wsID, IssueID: row.IssueID, SquadID: row.SquadID, IsGuest: row.IsGuest,
						AgentID: leader.ID, RuntimeID: leader.RuntimeID, TriggerKind: "squad_escalation", TriggeredByType: ActorAgent, TriggeredByID: row.AgentID,
						ParentRunID: pgconv.UUID(row.ID), Attempt: 1, CreatedAt: now, RunMode: "rpc", TriggerContext: []byte("{}")})
					return err
				}
				return nil
			}
			if issue.StatusKey != "in_progress" {
				return nil
			}
			pending, err := q.HasUnfinishedIssueRun(ctx, db.HasUnfinishedIssueRunParams{WorkspaceID: wsID, IssueID: pgconv.UUID(issue.ID)})
			if err != nil {
				return fmt.Errorf("check other unfinished issue runs: %w", err)
			}
			if pending {
				return nil
			}
			if rebalanceColumn != nil {
				position, err = rebalanceIssueColumn(ctx, q, wsID, "todo", rebalanceColumn, issue.ID, 0)
				if err != nil {
					return err
				}
				rebalanced = true
			}
			updated, err := q.MoveIssue(ctx, db.MoveIssueParams{
				WorkspaceID: wsID, ID: issue.ID, StatusKey: "todo", Position: position,
				AssigneeType: issue.AssigneeType, AssigneeID: issue.AssigneeID, UpdatedAt: now,
			})
			if err != nil {
				return fmt.Errorf("move issue after run failure: %w", err)
			}
			var failSkip []uuid.UUID
			if row.TriggeredByType == ActorMember && row.TriggeredByID != uuid.Nil {
				failSkip = append(failSkip, row.TriggeredByID)
			}
			if root.ID != uuid.Nil && root.CreatorType == ActorMember && root.CreatorID != uuid.Nil {
				failSkip = append(failSkip, root.CreatorID)
			}
			if err := RecordIssueActivities(ctx, q, actor, &issue, updated, IssueActivityContext{StatusReason: IssueActivityReasonRunFailed, RunID: &row.ID, SourceRunID: row.ID, SkipProjectInbox: failSkip}); err != nil {
				return err
			}
			workspace, err := issueWorkspace(ctx, q, wsID)
			if err != nil {
				return err
			}
			detail, err := readIssueDetailWithAttachments(ctx, q, workspace.IssuePrefix, updated)
			moved = &detail
			return err
		}
		if err := finishIssueTail(); err != nil {
			return err
		}
		if owner != uuid.Nil && finished.Status == "completed" && sessionID != "" && saveIssueSession &&
			!(hasContinuation && row.ContinuationFreshSession) && escalated.ID == uuid.Nil && finished.PendingCompletionStatusKey == "" {
			out.KeepSession = s.issueSessionStillWanted(ctx, q, wsID, owner, row, issue, squad, agent)
		}
		if finished.Status == "completed" && finished.PendingCompletionStatusKey != "" {
			settlePendingRunID = finished.ID
		}

		if finished.Status == "failed" && retry.ID == uuid.Nil && root.ID != uuid.Nil {
			if root.CreatorType == ActorMember {
				rootCreator = root.CreatorID
			}
			if parentEscalation.ID == uuid.Nil {
				parentEscalation, err = enqueueChildFailure(ctx, q, root, issue, finished, rootSquad, agents[rootSquad.LeaderAgentID], now)
			}
			if err != nil {
				return err
			}
		}
		// Rank 15: peer_asks
		var nextTargetRunID uuid.UUID
		switch {
		case failoverRun.ID != uuid.Nil:
			nextTargetRunID = failoverRun.ID
		case retry.ID != uuid.Nil:
			nextTargetRunID = retry.ID
		case continuationRun.ID != uuid.Nil && strings.TrimSpace(req.FinalText) == "":
			nextTargetRunID = continuationRun.ID
		}
		changedPeerAsks, wakePeerAskers, err = resolveRunPeerAsksTx(ctx, q, wsID, row.ID, req.Outcome, req.FinalText, nextTargetRunID, now)
		return err
	})
	if err != nil {
		return protocol.FinishRunResponse{}, err
	}
	s.publishInboxHints(actor, inboxHints)
	if discussionReply.ID != uuid.Nil {
		s.publish(wsID, actor, EventDocCommentChanged, DocCommentChanged{ID: discussionReply.ID, DocID: discussionReply.DocID})
		for _, item := range discussionInbox {
			s.publishScoped(wsID, actor, &item.UserID, EventInboxChanged, nil)
		}
	}
	if finished.ID != uuid.Nil {
		s.reconcileParent(ctx, wsID, finishedIssue.ParentID.Bytes, actor)
		if finished.Status == "completed" && isJoinedRun(finished.TriggerKind, finished.TriggerContext) {
			s.reconcileParent(ctx, wsID, finishedIssue.ID, actor)
		}
	}
	if recordedPendingSources && moved == nil {
		s.publish(wsID, actor, EventActivityCreated, uuid.UUID(initial.IssueID.Bytes))
	}
	if finished.ID != uuid.Nil {
		s.publishRun(actor, finished, audience)
	}
	s.publishQueued(actor, parentEscalation)
	s.publishQueued(actor, retry, audience)
	s.publishQueued(actor, escalated)
	s.publishQueued(actor, continuationRun)
	for _, input := range inputChanges {
		s.publishRunInput(actor, finished, input, audience)
	}
	for _, input := range retryInputs {
		s.publishRunInput(actor, retry, input, audience)
	}
	for _, run := range fallbacks {
		s.publishQueued(actor, run, audience)
	}
	for _, pa := range changedPeerAsks {
		s.publish(wsID, actor, EventPeerAskChanged, PeerAskChanged{ID: pa.ID, IssueID: pa.IssueID})
	}
	if assistant.ID != uuid.Nil && audience != nil {
		s.publishScoped(wsID, actor, audience, EventChatMessageChanged, assistant)
		if s.OnCommittedChatReply != nil && assistant.Status == "committed" {
			s.OnCommittedChatReply(ctx, assistant)
		}
	}
	if silentCheckinSuppressed && finishedChat.ID != uuid.Nil && audience != nil {
		s.publishScoped(wsID, actor, audience, EventChatChanged, finishedChat)
	}
	if moved != nil {
		s.publish(wsID, actor, EventIssueUpdated, *moved)
		s.publish(wsID, actor, EventActivityCreated, moved.ID)
		if rebalanced {
			s.publish(wsID, actor, EventIssuePositionsChanged, "todo")
		}
	}
	if settlePendingRunID != uuid.Nil {
		s.settlePendingCompletion(context.WithoutCancel(ctx), wsID, settlePendingRunID)
	}
	if finished.IssueID.Valid {
		id := uuid.UUID(finished.IssueID.Bytes)
		if wakePeerAskers {
			_ = s.WakePeerAskers(ctx, wsID, id)
		}
		if moved != nil {
			s.checkChangedIssueDependencies(ctx, wsID, actor, []uuid.UUID{id})
		} else {
			s.checkHeldIssues(ctx, wsID, actor, []uuid.UUID{id})
		}
		if s.OnShipPR != nil && finished.PrUrl != "" {
			s.OnShipPR(ctx, wsID, id, finished.PrUrl, finished.BranchName)
		}
		if s.Inbox != nil && finished.Status == "failed" && failoverRun.ID == uuid.Nil && retry.ID == uuid.Nil {
			s.notifyRunFailedInbox(ctx, wsID, id, actor, finished, rootCreator)
		}
		s.notifySquadReportInbox(ctx, wsID, finished)
	}
	return out, nil
}

func isSquadParallelDescendant(ctx context.Context, q *db.Queries, wsID uuid.UUID, row db.Run) bool {
	if row.TriggerKind == "squad_parallel" {
		return true
	}
	if row.TriggerKind != "retry" && row.TriggerKind != "failover" {
		return false
	}
	ok, err := q.IsSquadParallelDescendant(ctx, db.IsSquadParallelDescendantParams{
		WorkspaceID: wsID,
		ID:          row.ID,
	})
	return err == nil && ok
}

// RecoverStrandedFailoverRun advances or fails a queued routed failover run whose target
// runtime was deleted or went offline before claiming it. Locks follow canonical order.
func (s *RunService) RecoverStrandedFailoverRun(ctx context.Context, wsID, runID uuid.UUID, grace time.Duration) (protocol.FinishRunResponse, error) {
	initial, err := s.getRunScope(ctx, wsID, runID)
	if err != nil {
		return protocol.FinishRunResponse{}, err
	}
	if initial.Status != "queued" || initial.RouteIndex <= 0 {
		return protocol.FinishRunResponse{RunID: runID, Status: initial.Status}, nil
	}
	actor := Actor{Type: ActorAgent, ID: initial.AgentID}
	out := protocol.FinishRunResponse{RunID: runID, Status: initial.Status}
	var initialFallbackRoutes []FallbackRoute
	if int(initial.RouteIndex) < maxFallbackRoutes {
		if a, aErr := s.queries.GetAgent(ctx, db.GetAgentParams{WorkspaceID: wsID, ID: initial.AgentID}); aErr == nil {
			initialFallbackRoutes = decodeFallbackRoutes(a.FallbackRoutes)
		}
	}
	var finished, retry, escalated, failoverRun db.Run
	var parentID uuid.UUID
	var parentEscalation db.Run
	var rootCreator uuid.UUID
	var audience *uuid.UUID
	var inputChanges, retryInputs []db.RunInput
	var changedPeerAsks []db.PeerAsk
	var wakePeerAskers bool
	var moved *Issue
	var rebalanced bool
	ctx, inboxHints := WithInboxHints(ctx)
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		var chat db.Chat
		var issue db.Issue
		var position float64
		var rebalanceColumn []db.IssueColumnPositionsRow
		var err error
		if initial.ChatID.Valid {
			chat, err = q.LockChatInternal(ctx, db.LockChatInternalParams{WorkspaceID: wsID, ID: initial.ChatID.Bytes})
			if err != nil {
				return runLookupError(err)
			}
			audience = chatAudience(chat)
		} else if initial.IssueID.Valid {
			if err := lockIssueWorkspaceShare(ctx, q, wsID); err != nil {
				return err
			}
			if _, err := q.LockActiveIssueStatusForUse(ctx, db.LockActiveIssueStatusForUseParams{WorkspaceID: wsID, Key: "todo"}); err != nil {
				return fmt.Errorf("lock todo status for stranded failover recovery: %w", err)
			}
			issue, position, rebalanceColumn, err = lockRunIssue(ctx, q, wsID, initial.IssueID.Bytes, true)
			if err != nil {
				return err
			}
			parentID = issue.ParentID.Bytes
		}
		lockedRuntimes := make(map[uuid.UUID]db.Runtime)
		var runtimeIDs []uuid.UUID
		seenRT := make(map[uuid.UUID]struct{})
		if initial.RuntimeID.Valid {
			id := uuid.UUID(initial.RuntimeID.Bytes)
			runtimeIDs = append(runtimeIDs, id)
			seenRT[id] = struct{}{}
		}
		for i := int(initial.RouteIndex); i < len(initialFallbackRoutes); i++ {
			id := initialFallbackRoutes[i].RuntimeID
			if id == uuid.Nil {
				continue
			}
			if _, ok := seenRT[id]; !ok {
				seenRT[id] = struct{}{}
				runtimeIDs = append(runtimeIDs, id)
			}
		}
		for _, rtID := range sortUUIDs(runtimeIDs) {
			rt, rtErr := q.LockRuntimeForRun(ctx, db.LockRuntimeForRunParams{WorkspaceID: wsID, ID: rtID})
			if rtErr != nil {
				if errors.Is(rtErr, pgx.ErrNoRows) {
					continue
				}
				return fmt.Errorf("lock fallback runtime for stranded recovery: %w", rtErr)
			}
			lockedRuntimes[rtID] = rt
		}
		root, squad, rootSquad, agents, err := lockFinishAgents(ctx, q, initial, issue, true)
		if err != nil {
			return err
		}
		agent := agents[initial.AgentID]
		row, err := q.LockRun(ctx, db.LockRunParams{WorkspaceID: wsID, ID: runID})
		if err != nil {
			return runLookupError(err)
		}
		out.Status = row.Status
		if row.Status != "queued" || row.RouteIndex <= 0 {
			return nil
		}
		now := s.now()
		if row.RuntimeID.Valid {
			if row.RuntimeID != initial.RuntimeID {
				return nil
			}
			if targetRT, exists := lockedRuntimes[row.RuntimeID.Bytes]; exists {
				if IsRuntimeOnline(now, targetRT.LastHeartbeatAt) {
					return nil
				}
				if grace > 0 && row.CreatedAt.After(now.Add(-grace)) {
					return nil
				}
			}
		}
		finished, err = terminateRunTx(ctx, q, row, "failed", "permanent", runRuntimeOffline, row.SessionID, "", "", "", now)
		if err != nil {
			return err
		}
		out.Status = finished.Status
		inputChanges, err = terminalizeRunInputs(ctx, q, row, "failed", "run_ended", now)
		if err != nil {
			return err
		}
		if issue.ID == uuid.Nil {
			return nil
		}
		postErr := func() error {
			if issue.AssigneeType.String == ActorMember {
				round, err := q.LatestReviewState(ctx, db.LatestReviewStateParams{WorkspaceID: wsID, IssueID: issue.ID})
				if err != nil && !errors.Is(err, pgx.ErrNoRows) {
					return err
				}
				if round.State == "pending" {
					return nil
				}
			}
			if agent.ID != uuid.Nil && !agent.ArchivedAt.Valid && int(row.RouteIndex) < maxFallbackRoutes {
				routes := decodeFallbackRoutes(agent.FallbackRoutes)
				if nextIdx, hop, reason, matched := matchFallbackRoute(routes, row.RouteIndex, "runtime_offline", "permanent", false, true, lockedRuntimes, now, row.RouteReason); matched {
					retry, err = q.EnqueueFailoverRun(ctx, db.EnqueueFailoverRunParams{AppUserID: row.AppUserID,
						WorkspaceID:            row.WorkspaceID,
						IssueID:                row.IssueID,
						ChatID:                 row.ChatID,
						ChatTurnSeq:            row.ChatTurnSeq,
						SquadID:                row.SquadID,
						IsGuest:                row.IsGuest,
						WorkflowStep:           row.WorkflowStep,
						TriggerContext:         row.TriggerContext,
						RunMode:                "rpc",
						AgentID:                row.AgentID,
						RuntimeID:              pgconv.UUID(hop.RuntimeID),
						TriggerKind:            "failover",
						TriggeredByType:        row.TriggeredByType,
						TriggeredByID:          row.TriggeredByID,
						Attempt:                row.Attempt + 1,
						RetryOfRunID:           pgconv.UUID(row.ID),
						WakeupID:               row.WakeupID,
						RouteIndex:             nextIdx,
						RoutedFromRunID:        pgconv.UUID(row.ID),
						ParentRunID:            pgconv.UUID(row.ID),
						OriginUserID:           runRowOriginUserID(row),
						RouteReason:            reason,
						EffectiveModel:         hop.Model,
						EffectiveThinkingLevel: hop.ThinkingLevel,
						CreatedAt:              now,
					})
					if err != nil {
						return fmt.Errorf("enqueue next failover run: %w", err)
					}
					retryInputs, err = copyRetryInputs(ctx, q, row, retry)
					if err != nil {
						return err
					}
					failoverRun = retry
					out.RetryRunID = &retry.ID
					return nil
				}
			}
			isParallelRun := isSquadParallelDescendant(ctx, q, wsID, row)
			if isParallelRun && row.SquadID.Valid && squad.ID != uuid.Nil && squad.Mode == "parallel_review" {
				var err error
				escalated, err = maybeEnqueueSquadSynthesis(ctx, q, wsID, issue, row, squad, agents[squad.LeaderAgentID], now)
				return err
			}
			leader := agents[squad.LeaderAgentID]
			if leader.ID != uuid.Nil && leader.ID != row.AgentID && leader.ID == rootSquad.LeaderAgentID {
				parentEscalation, err = enqueueChildFailure(ctx, q, root, issue, finished, rootSquad, leader, now)
				if err != nil || parentEscalation.ID != uuid.Nil {
					return err
				}
			} else if leader.ID != uuid.Nil && leader.ID != row.AgentID {
				_, err := q.InsertSquadHandoff(ctx, db.InsertSquadHandoffParams{
					WorkspaceID: wsID, IssueID: issue.ID, SquadID: squad.ID, FromAgentID: row.AgentID,
					ToType: ActorAgent, ToID: leader.ID, RunID: pgconv.UUID(row.ID), Outcome: "escalated_failure", CreatedAt: now,
				})
				if err != nil && !errors.Is(err, pgx.ErrNoRows) {
					return err
				}
				if err == nil {
					escalated, err = enqueueRun(ctx, q, db.EnqueueRunParams{
						WorkspaceID: wsID, IssueID: row.IssueID, SquadID: row.SquadID, IsGuest: row.IsGuest,
						AgentID: leader.ID, RuntimeID: leader.RuntimeID, TriggerKind: "squad_escalation",
						TriggeredByType: ActorAgent, TriggeredByID: row.AgentID, ParentRunID: pgconv.UUID(row.ID),
						Attempt: 1, CreatedAt: now, RunMode: "rpc", TriggerContext: []byte("{}"),
					})
					return err
				}
				return nil
			}
			if issue.StatusKey != "in_progress" {
				return nil
			}
			pending, err := q.HasUnfinishedIssueRun(ctx, db.HasUnfinishedIssueRunParams{WorkspaceID: wsID, IssueID: pgconv.UUID(issue.ID)})
			if err != nil {
				return fmt.Errorf("check other unfinished issue runs: %w", err)
			}
			if pending {
				return nil
			}
			if rebalanceColumn != nil {
				position, err = rebalanceIssueColumn(ctx, q, wsID, "todo", rebalanceColumn, issue.ID, 0)
				if err != nil {
					return err
				}
				rebalanced = true
			}
			updated, err := q.MoveIssue(ctx, db.MoveIssueParams{
				WorkspaceID: wsID, ID: issue.ID, StatusKey: "todo", Position: position,
				AssigneeType: issue.AssigneeType, AssigneeID: issue.AssigneeID, UpdatedAt: now,
			})
			if err != nil {
				return fmt.Errorf("move issue after stranded failover failure: %w", err)
			}
			var failSkip []uuid.UUID
			if row.TriggeredByType == ActorMember && row.TriggeredByID != uuid.Nil {
				failSkip = append(failSkip, row.TriggeredByID)
			}
			if root.ID != uuid.Nil && root.CreatorType == ActorMember && root.CreatorID != uuid.Nil {
				failSkip = append(failSkip, root.CreatorID)
			}
			if err := RecordIssueActivities(ctx, q, actor, &issue, updated, IssueActivityContext{StatusReason: IssueActivityReasonRunFailed, RunID: &row.ID, SourceRunID: row.ID, SkipProjectInbox: failSkip}); err != nil {
				return err
			}
			workspace, err := issueWorkspace(ctx, q, wsID)
			if err != nil {
				return err
			}
			detail, err := readIssueDetailWithAttachments(ctx, q, workspace.IssuePrefix, updated)
			moved = &detail
			return err
		}()
		if postErr != nil {
			return postErr
		}
		if finished.Status == "failed" && retry.ID == uuid.Nil && root.ID != uuid.Nil {
			if root.CreatorType == ActorMember {
				rootCreator = root.CreatorID
			}
			if parentEscalation.ID == uuid.Nil {
				parentEscalation, err = enqueueChildFailure(ctx, q, root, issue, finished, rootSquad, agents[rootSquad.LeaderAgentID], now)
			}
			if err != nil {
				return err
			}
		}
		changedPeerAsks, wakePeerAskers, err = resolveRunPeerAsksTx(ctx, q, wsID, row.ID, "failed", "", retry.ID, now)
		return err
	})
	if err != nil {
		return protocol.FinishRunResponse{}, err
	}
	s.publishInboxHints(actor, inboxHints)
	if finished.ID != uuid.Nil {
		s.reconcileParent(ctx, wsID, parentID, actor)
		s.publishRun(actor, finished, audience)
	}
	s.publishQueued(actor, parentEscalation)
	s.publishQueued(actor, retry, audience)
	s.publishQueued(actor, escalated)
	for _, input := range inputChanges {
		s.publishRunInput(actor, finished, input, audience)
	}
	for _, input := range retryInputs {
		s.publishRunInput(actor, retry, input, audience)
	}
	for _, pa := range changedPeerAsks {
		s.publish(wsID, actor, EventPeerAskChanged, PeerAskChanged{ID: pa.ID, IssueID: pa.IssueID})
	}
	if moved != nil {
		s.publish(wsID, actor, EventIssueUpdated, *moved)
		s.publish(wsID, actor, EventActivityCreated, moved.ID)
		if rebalanced {
			s.publish(wsID, actor, EventIssuePositionsChanged, "todo")
		}
	}
	if finished.IssueID.Valid {
		id := uuid.UUID(finished.IssueID.Bytes)
		if wakePeerAskers {
			_ = s.WakePeerAskers(ctx, wsID, id)
		}
		if moved != nil {
			s.checkChangedIssueDependencies(ctx, wsID, actor, []uuid.UUID{id})
		} else {
			s.checkHeldIssues(ctx, wsID, actor, []uuid.UUID{id})
		}
		if s.Inbox != nil && finished.Status == "failed" && failoverRun.ID == uuid.Nil && retry.ID == uuid.Nil {
			s.notifyRunFailedInbox(ctx, wsID, id, actor, finished, rootCreator)
		}
	}
	return out, nil
}

func matchFallbackRoute(routes []FallbackRoute, currentRouteIndex int32, failureCode, failureKind string, orphan, primaryOffline bool, lockedRuntimes map[uuid.UUID]db.Runtime, now time.Time, extraCodes ...string) (int32, FallbackRoute, string, bool) {
	if len(routes) == 0 || int(currentRouteIndex) >= maxFallbackRoutes {
		return 0, FallbackRoute{}, "", false
	}
	var codes []string
	addCode := func(c string) {
		if c != "" && !slices.Contains(codes, c) {
			codes = append(codes, c)
		}
	}
	if failureCode != "" {
		addCode(failureCode)
	}
	for _, c := range extraCodes {
		addCode(c)
	}
	if orphan {
		if primaryOffline {
			addCode("runtime_offline")
		}
		addCode("heartbeat_expired")
	}
	if failureKind == "transient" {
		addCode("transient")
	}
	if len(codes) == 0 {
		return 0, FallbackRoute{}, "", false
	}
	for nextIdx := int(currentRouteIndex) + 1; nextIdx <= len(routes) && nextIdx <= maxFallbackRoutes; nextIdx++ {
		hop := routes[nextIdx-1]
		var matchedCode string
		for _, code := range codes {
			if slices.Contains(hop.OnErrors, code) {
				matchedCode = code
				break
			}
		}
		if matchedCode == "" {
			continue
		}
		rt, ok := lockedRuntimes[hop.RuntimeID]
		if !ok || !IsRuntimeOnline(now, rt.LastHeartbeatAt) {
			continue
		}
		reason := failureCode
		if reason == "" {
			reason = matchedCode
		}
		return int32(nextIdx), hop, reason, true
	}
	return 0, FallbackRoute{}, "", false
}

// A failed run reaches the inbox only when Baton will not try the work again (no retry or failover).
// A squad leader may also be told, but a stopped run usually needs a person: a credential, quota or decision.
func (s *RunService) notifyRunFailedInbox(ctx context.Context, wsID, issueID uuid.UUID, actor Actor, run db.Run, rootCreator uuid.UUID) {
	var repeated *RepeatedFailureDetail
	if detail, ok := repeatedRunFailureDetail(run); ok {
		repeated = &detail
	}
	s.notifyRunFailure(ctx, wsID, issueID, actor, run, rootCreator, PublicRunFailureMessage(run.Status, run.FailureKind, run.FailureMessage), repeated)
}

// notifyRunFailure tells the people responsible for the issue that a run stopped,
// naming the check that failed twice when the stop was for a repeated failure.
func (s *RunService) notifyRunFailure(ctx context.Context, wsID, issueID uuid.UUID, actor Actor, run db.Run, rootCreator uuid.UUID, body string, repeated *RepeatedFailureDetail) {
	ws, err := s.queries.GetWorkspaceByID(ctx, wsID)
	if err != nil {
		return
	}
	issue, err := s.queries.GetIssue(ctx, db.GetIssueParams{WorkspaceID: wsID, ID: issueID})
	if err != nil {
		return
	}
	recipients := make(map[uuid.UUID]bool)
	if rootCreator != uuid.Nil {
		recipients[rootCreator] = true
	}
	if issue.AssigneeType.String == ActorMember && issue.AssigneeID.Valid {
		recipients[issue.AssigneeID.Bytes] = true
	}
	if issue.CreatorType == ActorMember && issue.CreatorID != uuid.Nil {
		recipients[issue.CreatorID] = true
	}
	if run.TriggeredByType == ActorMember && run.TriggeredByID != uuid.Nil {
		recipients[run.TriggeredByID] = true
	}
	if len(recipients) == 0 {
		return
	}
	identifier := FormatIssueIdentifier(ws.IssuePrefix, issue.Number)
	iid := issueID
	aid := actor.ID
	for userID := range recipients {
		details := map[string]any{
			"run_id":          run.ID,
			"status":          run.Status,
			"failure_message": body,
		}
		if repeated != nil {
			details["repeated_failure"] = *repeated
		}
		s.Inbox.NotifyBestEffort(ctx, CreateInboxItemInput{
			WorkspaceID:     wsID,
			UserID:          userID,
			IssueID:         &iid,
			Kind:            "run_failed",
			IssueIdentifier: identifier,
			Title:           issue.Title,
			Body:            body,
			ActorType:       actor.Type,
			ActorID:         &aid,
			Details:         details,
		})
	}
}

// The workspace lock stabilizes column positions. If rebalancing could be needed,
// lock all affected issues in ID order before taking runtime, agent, or run locks.
func lockRunIssue(ctx context.Context, q *db.Queries, wsID, issueID uuid.UUID, failure bool) (db.Issue, float64, []db.IssueColumnPositionsRow, error) {
	var position float64
	var rebalanceColumn []db.IssueColumnPositionsRow
	if failure {
		issue, err := q.GetIssue(ctx, db.GetIssueParams{WorkspaceID: wsID, ID: issueID})
		if errors.Is(err, pgx.ErrNoRows) {
			return db.Issue{}, 0, nil, nil
		}
		if err != nil {
			return db.Issue{}, 0, nil, issueLookupError("read run issue", err)
		}
		if issue.StatusKey == "in_progress" {
			top, err := q.GetIssueColumnTopPosition(ctx, db.GetIssueColumnTopPositionParams{WorkspaceID: wsID, StatusKey: "todo"})
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return db.Issue{}, 0, nil, fmt.Errorf("read todo column top for run finish: %w", err)
			}
			if err == nil {
				var fits bool
				position, fits = Between(nil, &top)
				if !fits {
					rebalanceColumn, err = q.IssueColumnPositions(ctx, db.IssueColumnPositionsParams{WorkspaceID: wsID, StatusKey: "todo"})
					if err != nil {
						return db.Issue{}, 0, nil, fmt.Errorf("read todo column for run finish rebalance: %w", err)
					}
				}
			}
		}
	}
	if rebalanceColumn != nil {
		ids := []uuid.UUID{issueID}
		for _, card := range rebalanceColumn {
			ids = append(ids, card.ID)
		}
		if _, err := q.LockIssueSet(ctx, db.LockIssueSetParams{WorkspaceID: wsID, Ids: ids}); err != nil {
			return db.Issue{}, 0, nil, fmt.Errorf("lock issues for run finish: %w", err)
		}
		issue, err := q.GetIssue(ctx, db.GetIssueParams{WorkspaceID: wsID, ID: issueID})
		if err != nil {
			return db.Issue{}, 0, nil, issueLookupError("read locked run issue", err)
		}
		return issue, position, rebalanceColumn, nil
	}
	issue, err := q.LockIssueForWrite(ctx, db.LockIssueForWriteParams{WorkspaceID: wsID, ID: issueID})
	if errors.Is(err, pgx.ErrNoRows) {
		return db.Issue{}, 0, nil, nil
	}
	if err != nil {
		return db.Issue{}, 0, nil, issueLookupError("lock run issue", err)
	}
	return issue, position, nil, nil
}

// The workspace lock held by finish protects task hierarchy and assignment.
func lockFinishAgents(ctx context.Context, q *db.Queries, run db.Run, issue db.Issue, failed bool) (root db.Issue, squad db.Squad, rootSquad db.Squad, agents map[uuid.UUID]db.Agent, err error) {
	var squadIDs []uuid.UUID
	if run.SquadID.Valid {
		squadIDs = append(squadIDs, run.SquadID.Bytes)
	}
	if failed && issue.ParentID.Valid {
		root = issue
		for root.ParentID.Valid {
			root, err = q.GetIssue(ctx, db.GetIssueParams{WorkspaceID: run.WorkspaceID, ID: root.ParentID.Bytes})
			if errors.Is(err, pgx.ErrNoRows) {
				root = db.Issue{}
				break
			}
			if err != nil {
				return
			}
		}
		if root.AssigneeType.String == ActorSquad && root.AssigneeID.Valid {
			squadIDs = append(squadIDs, root.AssigneeID.Bytes)
		}
	}
	agentIDs := []uuid.UUID{run.AgentID}
	if len(squadIDs) > 0 {
		var squads []db.Squad
		squads, err = q.LockActiveSquadsForUse(ctx, db.LockActiveSquadsForUseParams{WorkspaceID: run.WorkspaceID, Ids: squadIDs})
		if err != nil {
			return
		}
		for _, sq := range squads {
			if run.SquadID == pgconv.UUID(sq.ID) {
				squad = sq
			}
			if root.AssigneeType.String == ActorSquad && root.AssigneeID == pgconv.UUID(sq.ID) {
				rootSquad = sq
			}
			agentIDs = append(agentIDs, sq.LeaderAgentID)
		}
	}
	agents, err = lockCollaborationAgents(ctx, q, run.WorkspaceID, agentIDs, true)
	return
}

func enqueueChildFailure(ctx context.Context, q *db.Queries, root, child db.Issue, failed db.Run, squad db.Squad, leader db.Agent, now time.Time) (db.Run, error) {
	if leader.ID == uuid.Nil {
		return db.Run{}, nil
	}
	category, err := q.GetIssueStatusCategory(ctx, db.GetIssueStatusCategoryParams{WorkspaceID: root.WorkspaceID, Key: root.StatusKey})
	if err != nil || category == "closed" || category == "done" {
		return db.Run{}, err
	}
	alreadyWoken, err := q.HasChildFailureTakeover(ctx, db.HasChildFailureTakeoverParams{WorkspaceID: root.WorkspaceID, RootID: pgconv.UUID(root.ID), ChildID: pgconv.UUID(child.ID)})
	if alreadyWoken || err != nil {
		return db.Run{}, err
	}
	ws, err := issueWorkspace(ctx, q, root.WorkspaceID)
	if err != nil {
		return db.Run{}, err
	}
	payload, err := json.Marshal(protocol.ChildFailure{Identifier: FormatIssueIdentifier(ws.IssuePrefix, child.Number), RunID: failed.ID, Reason: PublicRunFailureMessage(failed.Status, failed.FailureKind, failed.FailureMessage)})
	if err != nil {
		return db.Run{}, err
	}
	return enqueueRun(withExplicitRunOrigin(ctx, runRowOriginUserID(failed)), q, db.EnqueueRunParams{WorkspaceID: root.WorkspaceID, IssueID: pgconv.UUID(root.ID), AgentID: leader.ID, SquadID: pgconv.UUID(squad.ID), RuntimeID: leader.RuntimeID, TriggerKind: "squad_escalation", TriggeredByType: ActorAgent, TriggeredByID: failed.AgentID, ParentRunID: pgconv.UUID(failed.ID), OriginUserID: runRowOriginUserID(failed), TriggerContext: payload, RunMode: "rpc", Attempt: 1, CreatedAt: now})
}

func enqueueRunRetry(ctx context.Context, q *db.Queries, row db.Run, agent db.Agent, actor Actor, now time.Time) (db.Run, error) {
	return enqueueRun(ctx, q, db.EnqueueRunParams{
		WorkspaceID: row.WorkspaceID, IssueID: row.IssueID, ChatID: row.ChatID, ChatTurnSeq: row.ChatTurnSeq,
		SquadID: row.SquadID, IsGuest: row.IsGuest, WorkflowStep: row.WorkflowStep, TriggerContext: row.TriggerContext,
		AgentID: row.AgentID, RuntimeID: agent.RuntimeID, TriggerKind: "retry", TriggeredByType: actor.Type, TriggeredByID: actor.ID,
		Attempt: row.Attempt + 1, RetryOfRunID: pgconv.UUID(row.ID), ParentRunID: pgconv.UUID(row.ID), CreatedAt: now, RunMode: "rpc", WakeupID: row.WakeupID,
	})
}

func maybeEnqueueSquadSynthesis(ctx context.Context, q *db.Queries, wsID uuid.UUID, issue db.Issue, row db.Run, squad db.Squad, leader db.Agent, now time.Time) (db.Run, error) {
	if leader.ID == uuid.Nil || issue.StatusKey == "backlog" {
		return db.Run{}, nil
	}
	if !row.IsGuest && (issue.AssigneeType.String != ActorSquad || issue.AssigneeID != row.SquadID) {
		return db.Run{}, nil
	}
	if row.WorkflowStep != "" && issue.StatusKey != row.WorkflowStep {
		return db.Run{}, nil
	}
	category, err := q.GetIssueStatusCategory(ctx, db.GetIssueStatusCategoryParams{WorkspaceID: wsID, Key: issue.StatusKey})
	if err != nil {
		return db.Run{}, err
	}
	if category == "done" || category == "closed" {
		return db.Run{}, nil
	}
	unfinished, err := q.CountUnfinishedSquadParallelRuns(ctx, db.CountUnfinishedSquadParallelRunsParams{
		WorkspaceID: wsID, IssueID: row.IssueID, SquadID: row.SquadID,
	})
	if err != nil {
		return db.Run{}, err
	}
	if unfinished != 0 {
		return db.Run{}, nil
	}
	hasSynthesis, err := q.HasActiveOrQueuedSquadSynthesisRun(ctx, db.HasActiveOrQueuedSquadSynthesisRunParams{
		WorkspaceID: wsID, IssueID: row.IssueID, SquadID: row.SquadID,
	})
	if err != nil {
		return db.Run{}, err
	}
	if hasSynthesis {
		return db.Run{}, nil
	}
	synth, err := enqueueRun(withExplicitRunOrigin(ctx, runRowOriginUserID(row)), q, db.EnqueueRunParams{
		WorkspaceID: wsID, IssueID: row.IssueID, SquadID: row.SquadID, IsGuest: row.IsGuest,
		WorkflowStep: row.WorkflowStep, TriggerContext: row.TriggerContext,
		AgentID: leader.ID, RuntimeID: leader.RuntimeID,
		TriggerKind: "squad_synthesis", TriggeredByType: ActorAgent, TriggeredByID: row.AgentID,
		ParentRunID: pgconv.UUID(row.ID), OriginUserID: runRowOriginUserID(row), Attempt: 1, CreatedAt: now, RunMode: "rpc",
	})
	if err != nil {
		return db.Run{}, err
	}
	if _, err := q.InsertSquadHandoff(ctx, db.InsertSquadHandoffParams{
		WorkspaceID: wsID, IssueID: issue.ID, SquadID: squad.ID, FromAgentID: row.AgentID,
		ToType: ActorAgent, ToID: leader.ID, RunID: pgconv.UUID(synth.ID),
		Outcome: "parallel_synthesis", CreatedAt: now,
	}); err != nil {
		return db.Run{}, err
	}
	return synth, nil
}

func maybeEnqueueMakerCheckerReview(ctx context.Context, q *db.Queries, wsID uuid.UUID, issue db.Issue, row db.Run, squad db.Squad, leader db.Agent, now time.Time) (db.Run, error) {
	if leader.ID == uuid.Nil || issue.StatusKey == "backlog" {
		return db.Run{}, nil
	}
	if issue.AssigneeType.String != ActorSquad || issue.AssigneeID != row.SquadID {
		return db.Run{}, nil
	}
	if row.WorkflowStep != "" && issue.StatusKey != row.WorkflowStep {
		return db.Run{}, nil
	}
	category, err := q.GetIssueStatusCategory(ctx, db.GetIssueStatusCategoryParams{WorkspaceID: wsID, Key: issue.StatusKey})
	if err != nil {
		return db.Run{}, err
	}
	if category == "done" || category == "closed" {
		return db.Run{}, nil
	}
	unfinished, err := q.HasUnfinishedIssueRun(ctx, db.HasUnfinishedIssueRunParams{
		WorkspaceID: wsID, IssueID: pgconv.UUID(issue.ID),
	})
	if err != nil {
		return db.Run{}, err
	}
	if unfinished {
		return db.Run{}, nil
	}
	review, err := enqueueRun(withExplicitRunOrigin(ctx, runRowOriginUserID(row)), q, db.EnqueueRunParams{
		WorkspaceID: wsID, IssueID: row.IssueID, SquadID: row.SquadID, IsGuest: row.IsGuest,
		WorkflowStep: row.WorkflowStep, TriggerContext: row.TriggerContext,
		AgentID: leader.ID, RuntimeID: leader.RuntimeID,
		TriggerKind: "squad_review", TriggeredByType: ActorAgent, TriggeredByID: row.AgentID,
		ParentRunID: pgconv.UUID(row.ID), OriginUserID: runRowOriginUserID(row), Attempt: 1, CreatedAt: now, RunMode: "rpc",
	})
	if err != nil {
		return db.Run{}, err
	}
	if _, err := q.InsertSquadHandoff(ctx, db.InsertSquadHandoffParams{
		WorkspaceID: wsID, IssueID: issue.ID, SquadID: squad.ID, FromAgentID: row.AgentID,
		ToType: ActorAgent, ToID: leader.ID, RunID: pgconv.UUID(review.ID),
		Outcome: "maker_checker_review", CreatedAt: now,
	}); err != nil {
		return db.Run{}, err
	}
	return review, nil
}

func maybeEnqueueContinuationRun(ctx context.Context, q *db.Queries, wsID uuid.UUID, issue db.Issue, row db.Run, squad db.Squad, agent db.Agent, now time.Time) (db.Run, error) {
	summary := strings.TrimSpace(row.ContinuationSummary)
	if summary == "" || issue.ID == uuid.Nil || issue.StatusKey == "backlog" {
		return db.Run{}, nil
	}
	if agent.ID == uuid.Nil || agent.ArchivedAt.Valid || !agent.RuntimeID.Valid || row.ContinuationHop >= maxContinuationHops {
		return db.Run{}, nil
	}
	category, err := q.GetIssueStatusCategory(ctx, db.GetIssueStatusCategoryParams{
		WorkspaceID: wsID,
		Key:         issue.StatusKey,
	})
	if err != nil {
		return db.Run{}, fmt.Errorf("read issue status category for continuation: %w", err)
	}
	if category == "done" || category == "closed" {
		return db.Run{}, nil
	}
	unfinished, err := q.HasUnfinishedIssueRun(ctx, db.HasUnfinishedIssueRunParams{
		WorkspaceID: wsID,
		IssueID:     pgconv.UUID(issue.ID),
	})
	if err != nil {
		return db.Run{}, fmt.Errorf("check unfinished issue runs for continuation: %w", err)
	}
	if unfinished {
		return db.Run{}, nil
	}

	nextHop := row.ContinuationHop + 1
	workflowStep := ""
	payloadMap := map[string]any{
		"continuation_summary": summary,
		"continuation_hop":     int(nextHop),
	}
	if row.WorkflowStep != "" && issue.StatusKey == row.WorkflowStep {
		workflowStep = row.WorkflowStep
		var existing map[string]any
		if len(row.TriggerContext) > 0 && json.Unmarshal(row.TriggerContext, &existing) == nil && existing != nil {
			existing["continuation_summary"] = summary
			existing["continuation_hop"] = int(nextHop)
			payloadMap = existing
		}
	}
	triggerCtx, err := json.Marshal(payloadMap)
	if err != nil {
		return db.Run{}, fmt.Errorf("encode continuation trigger context: %w", err)
	}

	squadID := row.SquadID
	isGuest := row.IsGuest
	if squadID.Valid && (squad.ID == uuid.Nil || squad.ArchivedAt.Valid) {
		squadID, isGuest = pgconv.UUID(uuid.Nil), false
		squadID.Valid = false
	}

	contRun, err := q.EnqueueContinuationRun(ctx, db.EnqueueContinuationRunParams{
		WorkspaceID:     wsID,
		IssueID:         pgconv.UUID(issue.ID),
		SquadID:         squadID,
		IsGuest:         isGuest,
		WorkflowStep:    workflowStep,
		TriggerContext:  triggerCtx,
		RunMode:         "rpc",
		AgentID:         agent.ID,
		RuntimeID:       agent.RuntimeID,
		TriggeredByType: ActorAgent,
		TriggeredByID:   row.AgentID,
		ContinuationHop: nextHop,
		WakeupID:        row.WakeupID,
		AppUserID:       row.AppUserID,
		ParentRunID:     pgconv.UUID(row.ID),
		OriginUserID:    runRowOriginUserID(row),
		CreatedAt:       now,
	})
	if err != nil {
		return db.Run{}, fmt.Errorf("enqueue continuation run: %w", err)
	}
	return contRun, nil
}

func finishChatTurn(ctx context.Context, q *db.Queries, chat db.Chat, row db.Run, req protocol.FinishRunRequest, sessionID string, willRetry bool, now time.Time) (db.ChatMessage, bool, error) {
	if req.Outcome == "failed" {
		if err := q.DeleteAgentChatSessionForRuntime(ctx, db.DeleteAgentChatSessionForRuntimeParams{
			WorkspaceID: chat.WorkspaceID, RuntimeID: row.RuntimeID.Bytes,
			ChatID:  chat.ID,
			AgentID: row.AgentID,
		}); err != nil {
			return db.ChatMessage{}, false, err
		}
	} else if req.Outcome == "completed" && sessionID != "" {
		if err := q.UpsertAgentChatSession(ctx, db.UpsertAgentChatSessionParams{
			WorkspaceID:   chat.WorkspaceID,
			ChatID:        chat.ID,
			OwnerUserID:   chat.OwnerUserID,
			AgentID:       row.AgentID,
			RuntimeID:     row.RuntimeID.Bytes,
			SessionID:     sessionID,
			SyncedTurnSeq: row.ChatTurnSeq.Int64,
			UpdatedAt:     now,
		}); err != nil {
			return db.ChatMessage{}, false, err
		}
	}
	if row.SilentCheckinAt.Valid && req.Outcome == "completed" {
		if _, err := q.WithdrawSilentCheckinChatMessages(ctx, db.WithdrawSilentCheckinChatMessagesParams{
			WorkspaceID: chat.WorkspaceID,
			ChatID:      chat.ID,
			RunID:       pgconv.UUID(row.ID),
			UpdatedAt:   pgconv.Timestamptz(now),
		}); err != nil {
			return db.ChatMessage{}, false, fmt.Errorf("withdraw silent checkin chat messages: %w", err)
		}
		return db.ChatMessage{}, true, nil
	}
	body := req.FinalText
	if body == "" && req.Outcome != "completed" {
		events, err := q.ListRunEventsInternal(ctx, db.ListRunEventsInternalParams{WorkspaceID: row.WorkspaceID, RunID: row.ID})
		if err != nil {
			return db.ChatMessage{}, false, err
		}
		body, _ = reconstructChatOutput(events)
	}
	if willRetry && body == "" {
		return db.ChatMessage{}, false, nil
	}
	status := req.Outcome
	if status == "completed" {
		status = "committed"
	}
	msg, err := saveAssistantMessage(ctx, q, row, body, status, now)
	return msg, false, err
}

func (s *RunService) agentSessionStillWanted(ctx context.Context, q *db.Queries, wsID, owner uuid.UUID, row db.Run, agent db.Agent) bool {
	if agent.ID != row.AgentID || agent.ArchivedAt.Valid || !row.RuntimeID.Valid || !agent.RuntimeID.Valid || agent.RuntimeID != row.RuntimeID {
		return false
	}
	if !row.ClaimedAt.Valid || agent.UpdatedAt.After(row.ClaimedAt.Time) {
		return false
	}
	var receipt protocol.RunContextReceipt
	if len(row.ContextReceipt) > 0 && json.Unmarshal(row.ContextReceipt, &receipt) == nil {
		wantModel := agent.Model
		if row.EffectiveModel != "" {
			wantModel = row.EffectiveModel
		}
		wantThinking := agent.ThinkingLevel
		if row.EffectiveThinkingLevel != "" {
			wantThinking = row.EffectiveThinkingLevel
		}
		var customArgs []string
		if json.Unmarshal(agent.CustomArgs, &customArgs) != nil || len(customArgs) != receipt.Execution.CustomArgsCount {
			return false
		}
		if wantModel != receipt.Execution.Model ||
			wantThinking != receipt.Execution.ThinkingLevel ||
			(strings.TrimSpace(agent.Instructions) != "") != receipt.Execution.HasInstructions {
			return false
		}
		if resolvedEnv, err := resolveAgentEnvVarsTx(ctx, q, wsID, agent.ID, agent.EnvVars, s.masterKey); err != nil || !slices.Equal(sortedKeys(resolvedEnv), receipt.Execution.EnvVarKeys) {
			return false
		}
		if !s.runAppsUnchanged(ctx, q, owner, row, receipt.MCPServers) {
			return false
		}
	}
	changed, err := q.HasAgentConfigChangedAfter(ctx, db.HasAgentConfigChangedAfterParams{
		WorkspaceID: wsID,
		AgentID:     agent.ID,
		ClaimedAt:   row.ClaimedAt.Time,
		RuntimeID:   row.RuntimeID.Bytes,
	})
	return err == nil && !changed
}

// runAppsUnchanged reports whether the run would still be started with the
// apps it was started with. A parked process keeps the credentials from its
// start, so it must not outlive an app being removed, disconnected or expiring.
func (s *RunService) runAppsUnchanged(ctx context.Context, q *db.Queries, owner uuid.UUID, row db.Run, started []protocol.RunContextMCPServer) bool {
	var current protocol.RunExecutionBundle
	if _, err := loadRunApps(ctx, q, row, owner, s.appRuntimeOpts(), &current); err != nil {
		return false
	}
	return slices.EqualFunc(started, receiptMCPServers(&current), func(a, b protocol.RunContextMCPServer) bool {
		return a.Name == b.Name && a.Scope == b.Scope && a.Transport == b.Transport &&
			slices.Equal(a.EnvKeys, b.EnvKeys) && slices.Equal(a.HeaderKeys, b.HeaderKeys)
	})
}

func (s *RunService) issueSessionStillWanted(ctx context.Context, q *db.Queries, wsID, owner uuid.UUID, row db.Run, issue db.Issue, squad db.Squad, agent db.Agent) bool {
	if row.IsGuest || !s.agentSessionStillWanted(ctx, q, wsID, owner, row, agent) {
		return false
	}
	if !row.SquadID.Valid {
		if issue.AssigneeType.String != ActorAgent || !issue.AssigneeID.Valid || issue.AssigneeID.Bytes != row.AgentID {
			return false
		}
	} else {
		if issue.AssigneeType.String != ActorSquad || !issue.AssigneeID.Valid || issue.AssigneeID.Bytes != row.SquadID.Bytes ||
			squad.ID != row.SquadID.Bytes || squad.ArchivedAt.Valid {
			return false
		}
		if squad.LeaderAgentID != row.AgentID {
			members, err := listSquadMembers(ctx, q, wsID, []uuid.UUID{squad.ID})
			if err != nil || !squadHasAgent(squad, members, row.AgentID) {
				return false
			}
		}
	}
	keep, err := q.ShouldKeepIssueSession(ctx, db.ShouldKeepIssueSessionParams{
		WorkspaceID: wsID,
		IssueID:     issue.ID,
		AgentID:     row.AgentID,
		RunID:       row.ID,
		ClaimedAt:   row.ClaimedAt.Time,
	})
	return err == nil && keep
}
