package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
	"baton/server/pkg/protocol"
)

var (
	errSynthesisObsolete             = errors.New("synthesis responsibility ended")
	errSynthesisHeld                 = errors.New("synthesis not currently owed or still waiting")
	errSkipRunCandidate              = errors.New("run candidate no longer eligible")
	errRuntimeFull                   = errors.New("runtime at capacity")
	errTriggerMemberRemoved          = errors.New("trigger_member_removed")
	errClaimAgentAccessRevoked       = errors.New("agent_access_revoked")
	errClaimDocRevoked               = errors.New("triggering member no longer has access to the document discussion")
	errClaimEnded                    = errors.New("claim ended before bundle assembly")
	errClaimBindingChanged           = errors.New("agent binding changed before bundle assembly")
	errClaimPeerAskClosed            = errors.New("peer ask no longer pending before bundle assembly")
	errClaimSquadChanged             = errors.New("squad eligibility changed before bundle assembly")
	errClaimWorktreeUnsupported      = errors.New("runtime does not support local worktree mode")
	errClaimDockerSandboxUnsupported = errors.New("runtime does not support docker worktree sandbox")
)

func (s *RunService) Claim(ctx context.Context, wsID, ownerUserID uuid.UUID, req protocol.ClaimRequest) (*protocol.RunExecutionBundle, error) {
	bundle, _, err := s.claim(ctx, wsID, ownerUserID, req)
	return bundle, err
}

// ClaimJSON claims the next eligible run and returns the size-checked JSON
// payload directly so the HTTP handler avoids marshaling up to 64 MiB twice.
func (s *RunService) ClaimJSON(ctx context.Context, wsID, ownerUserID uuid.UUID, req protocol.ClaimRequest) ([]byte, error) {
	_, rawJSON, err := s.claim(ctx, wsID, ownerUserID, req)
	return rawJSON, err
}

func (s *RunService) claim(ctx context.Context, wsID, ownerUserID uuid.UUID, req protocol.ClaimRequest) (*protocol.RunExecutionBundle, []byte, error) {
	runtime, err := s.queries.GetRuntime(ctx, db.GetRuntimeParams{WorkspaceID: wsID, ID: req.RuntimeID})
	if err := verifyRunRuntime(runtime, err, ownerUserID, req.Generation); err != nil {
		return nil, nil, err
	}
	actor := Actor{Type: ActorMember, ID: ownerUserID}
	for offset := int32(0); ; offset += 20 {
		candidates, err := s.queries.ListClaimCandidates(ctx, db.ListClaimCandidatesParams{WorkspaceID: wsID, RuntimeID: pgconv.UUID(req.RuntimeID), RetryCutoff: s.now().Add(-30 * time.Second), RateLimitMessage: runRateLimited, PageOffset: offset})
		if err != nil {
			return nil, nil, fmt.Errorf("list run claim candidates: %w", err)
		}
		for _, candidate := range candidates {
			var claim db.Run
			var raw string
			var audience *uuid.UUID
			var inputs []db.BundleRunInputsRow
			var expires time.Time
			err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
				q := s.queries.WithTx(tx)
				var err error
				claim, err = claimRunCandidate(ctx, q, wsID, ownerUserID, req, candidate, s.now)
				if err != nil {
					return err
				}
				audience, err = runAudience(ctx, q, claim)
				if err != nil {
					return err
				}
				inputs, err = q.BundleRunInputs(ctx, qBundleParams(claim))
				if err != nil {
					return fmt.Errorf("bundle claim inputs: %w", err)
				}
				peerInputs, err := deliverPendingPeerRunInputsTx(ctx, q, claim)
				if err != nil {
					return err
				}
				inputs = append(inputs, peerInputs...)
				raw, expires, err = mintRunTokenTx(ctx, q, claim, claim.ClaimedAt.Time, s.TokenTTL)
				return err
			})
			switch {
			case errors.Is(err, errSynthesisObsolete):
				s.reconcileParent(ctx, wsID, claim.IssueID.Bytes, actor)
				continue
			case errors.Is(err, errSkipRunCandidate), errors.Is(err, errSynthesisHeld):
				continue
			case errors.Is(err, errRuntimeFull):
				return nil, nil, nil
			case err != nil:
				return nil, nil, err
			}

			s.publishRun(actor, claim, audience)
			for _, input := range inputs {
				if input.BundledAt.Time.Equal(claim.ClaimedAt.Time) {
					s.publishRunInput(actor, claim, db.RunInput(input), audience)
				}
			}
			bundle, err := s.loadExecutionBundle(ctx, claim, ownerUserID, req.Capabilities)
			if errors.Is(err, errClaimEnded) {
				return nil, nil, nil
			}
			var encoded []byte
			if err == nil {
				bundle.RunToken, bundle.RunTokenExpiresAt = raw, expires
				encoded, err = s.encodeClaimBundle(bundle)
			}
			if err == nil && claim.IssueID.Valid {
				err = s.recordRunContextReceipt(ctx, claim, bundle)
				if errors.Is(err, errClaimReceiptLost) {
					return nil, nil, nil
				}
			}
			if err == nil && claim.ChatID.Valid {
				state, checkErr := s.queries.CheckChatClaimDelivery(ctx, db.CheckChatClaimDeliveryParams{
					WorkspaceID: wsID, ID: claim.ID, RuntimeID: claim.RuntimeID, Generation: claim.Generation, ClaimedAt: claim.ClaimedAt,
				})
				switch {
				case errors.Is(checkErr, pgx.ErrNoRows), checkErr == nil && !state.SameAttempt:
					return nil, nil, nil
				case checkErr != nil:
					err = checkErr
				case !state.MemberPresent:
					err = errTriggerMemberRemoved
				}
			}
			if err != nil {
				// An undelivered claim needs compensation even if the request disconnected.
				recovery, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
				defer cancel()
				if errors.Is(err, errTriggerMemberRemoved) || errors.Is(err, errClaimAgentAccessRevoked) {
					if failErr := s.failUndeliveredClaim(recovery, actor, claim, err.Error(), err.Error()); failErr != nil {
						return nil, nil, failErr
					}
					continue
				}
				if errors.Is(err, errClaimDocRevoked) {
					_, finishErr := s.FinishRun(recovery, wsID, ownerUserID, claim.ID, protocol.FinishRunRequest{
						RuntimeID: req.RuntimeID, Generation: req.Generation, Outcome: "failed", FailureKind: "permanent",
					})
					if finishErr != nil {
						return nil, nil, finishErr
					}
					continue
				}
				if errors.Is(err, errClaimWorktreeUnsupported) {
					if failErr := s.failUndeliveredClaim(recovery, actor, claim, runWorktreeUnsupported, "runtime_worktree_unsupported"); failErr != nil {
						return nil, nil, failErr
					}
					continue
				}
				if errors.Is(err, errClaimDockerSandboxUnsupported) {
					if failErr := s.failUndeliveredClaim(recovery, actor, claim, runDockerSandboxUnsupported, "runtime_docker_sandbox_unsupported"); failErr != nil {
						return nil, nil, failErr
					}
					continue
				}
				invalidSquad := errors.Is(err, errClaimSquadChanged)
				peerAskClosed := errors.Is(err, errClaimPeerAskClosed)
				requeueErr := s.requeueUndeliveredRun(recovery, actor, claim)
				if requeueErr == nil && (errors.Is(err, errSynthesisObsolete) || errors.Is(err, errSynthesisHeld)) {
					s.reconcileParent(recovery, wsID, claim.IssueID.Bytes, actor)
					continue
				}
				if peerAskClosed && requeueErr == nil {
					continue
				}
				if (invalidSquad || errors.Is(err, errClaimBindingChanged)) && requeueErr == nil {
					return nil, nil, nil
				}
				return nil, nil, errors.Join(err, requeueErr)
			}
			return bundle, encoded, nil
		}
		if len(candidates) < 20 {
			return nil, nil, nil
		}
	}
}

func (s *RunService) encodeClaimBundle(bundle *protocol.RunExecutionBundle) ([]byte, error) {
	limit := protocol.MaxClaimBundleBytes
	if s.MaxClaimBundleBytes > 0 {
		limit = min(limit, s.MaxClaimBundleBytes)
	}
	encoded, err := json.Marshal(bundle)
	if err != nil {
		return nil, fmt.Errorf("encode claim bundle: %w", err)
	}
	if len(encoded) > limit {
		return nil, fmt.Errorf("claim bundle exceeds %d-byte limit (%d bytes)", limit, len(encoded))
	}
	return encoded, nil
}

func claimRunCandidate(ctx context.Context, q *db.Queries, wsID, owner uuid.UUID, req protocol.ClaimRequest, candidate db.ListClaimCandidatesRow, now func() time.Time) (db.Run, error) {
	if _, err := q.LockActiveWorkspaceForShare(ctx, wsID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return db.Run{}, errSkipRunCandidate
		}
		return db.Run{}, fmt.Errorf("lock claim workspace: %w", err)
	}
	runtime, err := q.LockRuntimeForClaim(ctx, db.LockRuntimeForClaimParams{WorkspaceID: wsID, ID: req.RuntimeID})
	if err := verifyRunRuntime(runtime, err, owner, req.Generation); err != nil {
		return db.Run{}, err
	}
	runtimeID := pgconv.UUID(req.RuntimeID)
	active, err := q.CountActiveRuntimeRuns(ctx, db.CountActiveRuntimeRunsParams{WorkspaceID: wsID, RuntimeID: runtimeID})
	if err != nil {
		return db.Run{}, fmt.Errorf("count active runtime runs: %w", err)
	}
	if active >= int64(runtime.MaxConcurrency) {
		return db.Run{}, errRuntimeFull
	}

	agent, err := q.LockAgentForWrite(ctx, db.LockAgentForWriteParams{WorkspaceID: wsID, ID: candidate.AgentID})
	if errors.Is(err, pgx.ErrNoRows) {
		return db.Run{}, errSkipRunCandidate
	}
	if err != nil {
		return db.Run{}, fmt.Errorf("lock agent for run claim: %w", err)
	}
	if agent.ArchivedAt.Valid {
		return db.Run{}, errSkipRunCandidate
	}
	active, err = q.CountActiveAgentRuns(ctx, db.CountActiveAgentRunsParams{WorkspaceID: wsID, AgentID: agent.ID})
	if err != nil {
		return db.Run{}, fmt.Errorf("count active agent runs: %w", err)
	}
	if active >= int64(agent.MaxConcurrency) {
		return db.Run{}, errSkipRunCandidate
	}

	run, err := q.LockQueuedRun(ctx, db.LockQueuedRunParams{WorkspaceID: wsID, ID: candidate.ID})
	if errors.Is(err, pgx.ErrNoRows) {
		return db.Run{}, errSkipRunCandidate
	}
	if err != nil {
		return db.Run{}, fmt.Errorf("lock queued run: %w", err)
	}
	runtimeMatches := false
	if run.RouteIndex > 0 {
		runtimeMatches = run.RuntimeID.Valid && run.RuntimeID == runtimeID
	} else {
		runtimeMatches = agent.RuntimeID == runtimeID
	}
	if !runtimeMatches {
		return db.Run{}, errSkipRunCandidate
	}
	var live bool
	if run.ChatID.Valid {
		chat, err := q.GetChatInternal(ctx, db.GetChatInternalParams{WorkspaceID: wsID, ID: run.ChatID.Bytes})
		if errors.Is(err, pgx.ErrNoRows) || chat.ArchivedAt.Valid {
			return db.Run{}, errSkipRunCandidate
		}
		if err != nil {
			return db.Run{}, err
		}
		earlier, err := q.HasEarlierQueuedChatRun(ctx, db.HasEarlierQueuedChatRunParams{WorkspaceID: wsID, ChatID: run.ChatID, ID: run.ID})
		if err != nil {
			return db.Run{}, err
		}
		if earlier {
			return db.Run{}, errSkipRunCandidate
		}
		live, err = q.HasActiveChatRun(ctx, db.HasActiveChatRunParams{WorkspaceID: wsID, ChatID: run.ChatID})
		if err != nil {
			return db.Run{}, err
		}
	} else {
		live, err = q.HasActiveAgentIssueRun(ctx, db.HasActiveAgentIssueRunParams{WorkspaceID: wsID, AgentID: agent.ID, IssueID: run.IssueID})
	}
	if err != nil {
		return db.Run{}, fmt.Errorf("check active agent issue run: %w", err)
	}
	if live {
		return db.Run{}, errSkipRunCandidate
	}
	if isJoinedRun(run.TriggerKind, run.TriggerContext) {
		if _, err := loadSynthesis(ctx, q, run, now()); err != nil {
			return run, err
		}
	}
	run, err = q.ClaimRun(ctx, db.ClaimRunParams{
		WorkspaceID: wsID, ID: run.ID, RuntimeID: runtimeID,
		Generation: req.Generation, ClaimedAt: pgconv.Timestamptz(now()),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return db.Run{}, errSkipRunCandidate
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" && (pgErr.ConstraintName == "runs_active_issue_session_unique" || pgErr.ConstraintName == "runs_active_chat_unique") {
		return db.Run{}, errSkipRunCandidate
	}
	if err != nil {
		return db.Run{}, fmt.Errorf("claim queued run: %w", err)
	}
	return run, nil
}

func (s *RunService) failUndeliveredClaim(ctx context.Context, actor Actor, claim db.Run, runFailureMessage, inputFailureReason string) error {
	var saved, escalation db.Run
	var parentID uuid.UUID
	var rootCreator uuid.UUID
	var audience *uuid.UUID
	var inputs []db.RunInput
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		var issue db.Issue
		if claim.IssueID.Valid {
			if err := lockIssueWorkspaceShare(ctx, q, claim.WorkspaceID); err != nil {
				return err
			}
			var err error
			issue, err = q.LockIssueForWrite(ctx, db.LockIssueForWriteParams{WorkspaceID: claim.WorkspaceID, ID: claim.IssueID.Bytes})
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			if err != nil {
				return err
			}
			parentID = issue.ParentID.Bytes
		}
		runtime, err := q.LockRuntimeForRun(ctx, db.LockRuntimeForRunParams{WorkspaceID: claim.WorkspaceID, ID: claim.RuntimeID.Bytes})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("lock runtime for unsupported worktree claim: %w", err)
		}
		if runtime.Generation != claim.Generation {
			return nil
		}
		root, _, rootSquad, agents, err := lockFinishAgents(ctx, q, claim, issue, true)
		if err != nil {
			return err
		}
		row, err := q.LockRun(ctx, db.LockRunParams{WorkspaceID: claim.WorkspaceID, ID: claim.ID})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return runLookupError(err)
		}
		if row.Status != "claimed" || row.Generation != claim.Generation || row.RuntimeID != claim.RuntimeID ||
			!row.ClaimedAt.Time.Equal(claim.ClaimedAt.Time) {
			return nil
		}
		now := s.now()
		saved, err = terminateRunTx(ctx, q, row, "failed", "permanent", runFailureMessage, row.SessionID, "", "", "", now)
		if err != nil {
			return err
		}
		audience, err = runAudience(ctx, q, saved)
		if err != nil {
			return err
		}
		inputs, err = terminalizeRunInputs(ctx, q, row, "failed", inputFailureReason, now)
		if err != nil {
			return err
		}
		if root.CreatorType == ActorMember {
			rootCreator = root.CreatorID
		}
		escalation, err = enqueueChildFailure(ctx, q, root, issue, saved, rootSquad, agents[rootSquad.LeaderAgentID], now)
		return err
	})
	if err == nil && saved.ID != uuid.Nil {
		s.reconcileParent(ctx, saved.WorkspaceID, parentID, actor)
		s.publishQueued(actor, escalation)
		if s.Inbox != nil && saved.IssueID.Valid {
			s.notifyRunFailedInbox(ctx, saved.WorkspaceID, saved.IssueID.Bytes, actor, saved, rootCreator)
		}
		s.publishRun(actor, saved, audience)
		for _, input := range inputs {
			s.publishRunInput(actor, saved, input, audience)
		}
	}
	return err
}

func (s *RunService) requeueUndeliveredRun(ctx context.Context, actor Actor, claim db.Run) error {
	// The committed claim provides the scope and squad before any compensation locks.
	var saved db.Run
	var inputs []db.RunInput
	var audience *uuid.UUID
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		runtime, err := q.LockRuntimeForRun(ctx, db.LockRuntimeForRunParams{WorkspaceID: claim.WorkspaceID, ID: claim.RuntimeID.Bytes})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("lock runtime for claim compensation: %w", err)
		}
		// Generation replacement already owns recovery of this attempt.
		if runtime.Generation != claim.Generation {
			return nil
		}
		var squad db.Squad
		agentIDs := []uuid.UUID{claim.AgentID}
		if claim.SquadID.Valid {
			squads, err := q.LockSquadsForWrite(ctx, db.LockSquadsForWriteParams{WorkspaceID: claim.WorkspaceID, Ids: []uuid.UUID{claim.SquadID.Bytes}})
			if err != nil {
				return fmt.Errorf("lock squad for claim compensation: %w", err)
			}
			if len(squads) > 0 {
				squad = squads[0]
				if squad.LeaderAgentID != claim.AgentID {
					agentIDs = append(agentIDs, squad.LeaderAgentID)
				}
			}
		}
		active := make(map[uuid.UUID]bool, len(agentIDs))
		for _, id := range sortUUIDs(agentIDs) {
			agent, err := q.LockAgentForRun(ctx, db.LockAgentForRunParams{WorkspaceID: claim.WorkspaceID, ID: id})
			if errors.Is(err, pgx.ErrNoRows) {
				continue
			}
			if err != nil {
				return fmt.Errorf("lock agent for claim compensation: %w", err)
			}
			active[id] = !agent.ArchivedAt.Valid
		}
		row, err := q.LockRun(ctx, db.LockRunParams{WorkspaceID: claim.WorkspaceID, ID: claim.ID})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return runLookupError(err)
		}
		if row.Status != "claimed" || row.Generation != claim.Generation || row.RuntimeID != claim.RuntimeID ||
			!row.ClaimedAt.Time.Equal(claim.ClaimedAt.Time) {
			return nil
		}
		squadID, guest := row.SquadID, row.IsGuest
		leaderRole := false
		if squadID.Valid && squad.ID != uuid.Nil && !squad.ArchivedAt.Valid && row.AgentID != squad.LeaderAgentID {
			var lrErr error
			leaderRole, lrErr = isSquadLeaderRoleRun(ctx, q, claim.WorkspaceID, row)
			if lrErr != nil {
				return lrErr
			}
		}
		var reason string
		switch {
		case row.SquadID.Valid && (squad.ID == uuid.Nil || squad.ArchivedAt.Valid):
			if squad.LeaderAgentID == row.AgentID && active[row.AgentID] {
				squadID, guest = pgtype.UUID{}, false
			} else {
				reason = "squad_archived"
			}
		case leaderRole && active[squad.LeaderAgentID] && row.AgentID != squad.LeaderAgentID:
		// Requeue and retarget the undelivered claim below.
		case !active[row.AgentID]:
			reason = "agent_archived"
		case row.SquadID.Valid:
			members, err := q.ListSquadMembers(ctx, db.ListSquadMembersParams{WorkspaceID: claim.WorkspaceID, SquadIds: []uuid.UUID{squad.ID}})
			if err != nil {
				return err
			}
			if !squadHasAgent(squad, members, row.AgentID) {
				reason = "squad_member_removed"
			} else if !active[squad.LeaderAgentID] {
				reason = "squad_changed"
			}
		}
		if reason == "" && row.TriggerKind == "peer_ask" {
			_, askErr := q.GetPendingPeerAskForTargetRun(ctx, db.GetPendingPeerAskForTargetRunParams{
				WorkspaceID: claim.WorkspaceID,
				TargetRunID: pgconv.UUID(row.ID),
			})
			if errors.Is(askErr, pgx.ErrNoRows) {
				reason = "peer_ask_closed"
			} else if askErr != nil {
				return askErr
			}
		}
		audience, err = runAudience(ctx, q, row)
		if err != nil {
			return err
		}
		now := s.now()
		if reason != "" {
			saved, err = cancelRunTx(ctx, q, row, now)
			if err != nil {
				return err
			}
			inputs, err = terminalizeRunInputs(ctx, q, row, "failed", reason, now)
			return err
		}
		saved, err = q.RequeueUndeliveredRun(ctx, db.RequeueUndeliveredRunParams{
			WorkspaceID: claim.WorkspaceID, ID: claim.ID, SquadID: squadID, IsGuest: guest, UpdatedAt: now,
		})
		if err != nil {
			return fmt.Errorf("requeue undelivered run: %w", err)
		}
		if leaderRole && squadID.Valid && row.AgentID != squad.LeaderAgentID {
			saved, err = q.RetargetQueuedTakeover(ctx, db.RetargetQueuedTakeoverParams{WorkspaceID: claim.WorkspaceID, ID: claim.ID, AgentID: squad.LeaderAgentID, UpdatedAt: now})
			if err != nil {
				return err
			}
		}
		return revokeRunTokensTx(ctx, q, claim.WorkspaceID, claim.ID, now)
	})
	if err == nil && saved.ID != uuid.Nil {
		if saved.Status == "cancelled" {
			if saved.IssueID.Valid {
				s.reconcileIssueParent(ctx, saved.WorkspaceID, saved.IssueID.Bytes, actor)
			}
			s.publishCancelled(actor, saved, audience)
			for _, input := range inputs {
				s.publishRunInput(actor, saved, input, audience)
			}
		} else {
			s.publishQueued(actor, saved, audience)
		}
	}
	return err
}

func (s *RunService) loadExecutionBundle(ctx context.Context, claim db.Run, owner uuid.UUID, capabilities []string) (*protocol.RunExecutionBundle, error) {
	ctx = withAuthorNameCache(ctx)
	wsID, runtimeID := claim.WorkspaceID, uuid.UUID(claim.RuntimeID.Bytes)
	var agentName string
	var notices []appNotice
	var workspaceSkills []protocol.SkillBundle
	out := &protocol.RunExecutionBundle{Run: protocol.RunDescriptor{
		ID: claim.ID, WorkspaceID: wsID, IssueID: claim.IssueID.Bytes, AgentID: claim.AgentID, RuntimeID: runtimeID,
		Scope: runScope(claim), ChatID: pgconv.PtrUUID(claim.ChatID), SquadID: pgconv.PtrUUID(claim.SquadID), IsGuest: claim.IsGuest, WorkflowStep: claim.WorkflowStep, RunMode: claim.RunMode,
		Attempt: int(claim.Attempt), TriggerKind: claim.TriggerKind, WakeupID: pgconv.PtrUUID(claim.WakeupID), Generation: claim.Generation,
		RouteIndex: int(claim.RouteIndex), RoutedFromRunID: pgconv.PtrUUID(claim.RoutedFromRunID),
		RouteReason: claim.RouteReason, EffectiveModel: claim.EffectiveModel,
	}}
	if out.Run.Scope == "issue" {
		out.BranchModel = protocol.BranchModelTask
	}
	if s.MCP != nil {
		if refreshErr := s.MCP.refreshRunApps(ctx, claim, owner); refreshErr != nil {
			return nil, refreshErr
		}
	}
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		row, err := q.GetRunInternal(ctx, db.GetRunInternalParams{WorkspaceID: wsID, ID: claim.ID})
		if errors.Is(err, pgx.ErrNoRows) {
			return errClaimEnded
		}
		if err != nil {
			return runLookupError(err)
		}
		if row.Status != "claimed" {
			return errClaimEnded
		}
		runtime, err := q.GetRuntime(ctx, db.GetRuntimeParams{WorkspaceID: wsID, ID: runtimeID})
		if err := verifyRunRuntime(runtime, err, owner, claim.Generation); err != nil {
			return err
		}
		var issueRow db.Issue
		if row.IssueID.Valid {
			workspace, err := issueWorkspace(ctx, q, wsID)
			if err != nil {
				return err
			}
			codeSettings := decodeWorkspaceCodeSettings(workspace.CodeSettings, false)
			out.AddCoAuthoredBy = codeSettings.AddCoAuthoredBy
			issue, err := q.GetIssue(ctx, db.GetIssueParams{WorkspaceID: wsID, ID: claim.IssueID.Bytes})
			if err != nil {
				return issueLookupError("read execution issue", err)
			}
			issueRow = issue
			if err := attachIssueDoneChecks(ctx, q, out, issue, row.ID); err != nil {
				return err
			}
			out.TaskRelationships, err = loadTaskRelationships(ctx, q, issue, workspace.IssuePrefix, claim.AgentID)
			if err != nil {
				return fmt.Errorf("read issue relationships: %w", err)
			}
			out.Issue = protocol.IssueSnapshot{
				DirectAssignee:     issue.AssigneeType.String == ActorAgent && issue.AssigneeID == pgconv.UUID(claim.AgentID),
				AcceptanceCriteria: issue.AcceptanceCriteria,
				ID:                 issue.ID, Identifier: FormatIssueIdentifier(workspace.IssuePrefix, issue.Number),
				Title: issue.Title, Description: NeutralDocMentions(issue.Description), StatusKey: issue.StatusKey, Priority: issue.Priority,
				ProjectID: pgconv.PtrUUID(issue.ProjectID), ParentID: pgconv.PtrUUID(issue.ParentID),
			}
			steps, err := ApplicableIssueSteps(ctx, q, wsID, issue.ProjectID, issue.IssueTypeKey)
			if err != nil {
				return err
			}
			if _, ok := findIssueStep(steps, "blocked"); !ok {
				out.Issue.NoBlockedStatus = true
			}
			reviewer, err := deliveryReviewer(ctx, q, issue, steps)
			if err != nil {
				return err
			}
			if reviewer != nil {
				out.Issue.DeliveryStatus = "in_review"
			} else if gate, ok := findIssueStep(steps, "in_review"); ok && !gate.RequiresReview && gate.Handler.Type == "none" {
				out.Issue.DeliveryStatus = "done"
			}
			if out.Issue.ProjectID != nil {
				out.Project, err = loadRunProject(ctx, q, wsID, *out.Issue.ProjectID)
				if err != nil {
					return err
				}
				if out.Project != nil {
					caps := parseRuntimeCapabilities(runtime.Capabilities)
					var fallbackVerification *protocol.VerificationPolicy
					for _, res := range out.Project.Resources {
						if res.Kind == "local_directory" && res.MachineID == runtime.MachineID {
							if res.Mode == "worktree" && !caps.LocalWorktree {
								return errClaimWorktreeUnsupported
							}
							if res.Mode == "docker_worktree" && (!caps.LocalWorktree || !caps.DockerSandbox) {
								return errClaimDockerSandboxUnsupported
							}
							if out.Verification == nil && res.VerificationPolicy != nil {
								out.Verification = res.VerificationPolicy
							}
						}
						if fallbackVerification == nil && res.VerificationPolicy != nil {
							fallbackVerification = res.VerificationPolicy
						}
					}
					if out.Verification == nil {
						out.Verification = fallbackVerification
					}
				}
			}
		}
		agent, err := q.GetAgent(ctx, db.GetAgentParams{WorkspaceID: wsID, ID: claim.AgentID})
		if err != nil {
			return agentWriteError("read execution agent", err)
		}
		if agent.Visibility == AgentVisibilityMembers {
			origin := runRowOriginUserID(row)
			if !origin.Valid {
				return errClaimAgentAccessRevoked
			}
			if err := requireAgentAccess(ctx, q, agent, origin.Bytes, errClaimAgentAccessRevoked); err != nil {
				return err
			}
		}
		if agent.ArchivedAt.Valid {
			return errClaimBindingChanged
		}
		if row.RouteIndex > 0 {
			if row.RuntimeID != claim.RuntimeID {
				return errClaimBindingChanged
			}
		} else if agent.RuntimeID != claim.RuntimeID {
			return errClaimBindingChanged
		}
		agentName = agent.Name
		out.Agent = protocol.AgentExecutionConfig{
			ID: agent.ID, Name: agent.Name, Instructions: agent.Instructions, Model: agent.Model,
			ThinkingLevel: agent.ThinkingLevel, EnvVars: map[string]string{}, CustomArgs: []string{},
			MaxRunTokens: pgconv.PtrInt8(agent.MaxRunTokens), MaxRunCostUSD: pgconv.PtrFloat8(agent.MaxRunCostUsd),
			DoomLoopProtection: agent.DoomLoopProtection, IsChiefOfStaff: agent.IsChiefOfStaff,
		}
		if agent.IsChiefOfStaff && !row.ChatID.Valid {
			out.Agent.Instructions = composeChiefInstructions(agent.Name, agent.Instructions)
		}
		if row.EffectiveModel != "" {
			out.Agent.Model = row.EffectiveModel
		}
		if row.EffectiveThinkingLevel != "" {
			out.Agent.ThinkingLevel = row.EffectiveThinkingLevel
		}
		if row.TriggeredByType == ActorMember {
			isMember, err := isIssueMember(ctx, q, wsID, row.TriggeredByID)
			if err != nil {
				return err
			}
			if !isMember {
				return errTriggerMemberRemoved
			}
			user, err := q.GetUserByID(ctx, row.TriggeredByID)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("read trigger user profile: %w", err)
			}
			if err == nil {
				out.UserAboutMe = strings.TrimSpace(user.AboutMe)
				if user.Timezone.Valid {
					out.UserTimezone = strings.TrimSpace(user.Timezone.String)
				}
			}
		}
		resolvedEnv, err := resolveAgentEnvVarsTx(ctx, q, wsID, agent.ID, agent.EnvVars, s.masterKey)
		if err != nil {
			return err
		}
		out.Agent.EnvVars = resolvedEnv
		if err := json.Unmarshal(agent.CustomArgs, &out.Agent.CustomArgs); err != nil {
			return errors.New("decode execution agent arguments")
		}
		workspaceSkills, err = loadRunSkills(ctx, q, wsID, agent.ID)
		if err != nil {
			return err
		}
		out.Plugins, err = LoadEnabledAgentPlugins(ctx, q, wsID, agent.ID)
		if err != nil {
			return err
		}
		notices, err = loadRunApps(ctx, q, row, owner, s.appRuntimeOpts(), out)
		if err != nil {
			return err
		}
		if row.ChatID.Valid {
			if err := loadChatExecution(ctx, q, row, out); err != nil {
				return err
			}
			if out.Agent.IsChiefOfStaff {
				out.Agent.Instructions = composeChiefInstructions(agent.Name, agent.Instructions)
			}
			return nil
		}
		if isJoinedRun(row.TriggerKind, row.TriggerContext) {
			children, err := loadSynthesis(ctx, q, row, s.now())
			if err != nil {
				return err
			}
			out.SynthesisSequence = children[0].Sequence
			for _, c := range children {
				out.JoinedChildren = append(out.JoinedChildren, protocol.JoinedChildSnapshot{ID: c.ID, Identifier: FormatIssueIdentifier(c.IssuePrefix, c.Number), Title: c.Title, StatusKey: c.StatusKey, Category: c.Category})
				out.ChildDeliveries = append(out.ChildDeliveries, c.Deliveries...)
			}
		}
		bundledCommentIDs, err := loadIssueRunContext(ctx, q, row, out)
		if err != nil {
			return err
		}
		if out.PreviousFailure, err = loadPreviousRunFailure(ctx, q, row); err != nil {
			return err
		}
		session, err := q.GetAgentIssueSession(ctx, db.GetAgentIssueSessionParams{WorkspaceID: wsID, AgentID: agent.ID, IssueID: row.IssueID.Bytes, RuntimeID: runtimeID})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("read agent issue session: %w", err)
		}
		previousSHA, covered, _ := strings.Cut(session.SyncedDescriptionSha, ":")
		if err := loadReturnedReviewFeedback(ctx, q, row, covered, &out.Issue); err != nil {
			return fmt.Errorf("read delivery feedback: %w", err)
		}
		upToSeq := max(row.ContextSeq, issueRow.ActivitySeq)
		commentRows, cErr := q.ListIssueDeltaCommentsInternal(ctx, db.ListIssueDeltaCommentsInternalParams{
			WorkspaceID:   wsID,
			IssueID:       issueRow.ID,
			AfterIssueSeq: 0,
			UpToIssueSeq:  upToSeq,
			RuntimeID:     uuid.Nil,
			AgentID:       uuid.Nil,
		})
		if cErr != nil {
			return fmt.Errorf("list issue comments: %w", cErr)
		}
		out.Issue.Comments, err = buildBoundedIssueComments(ctx, q, wsID, commentRows, bundledCommentIDs)
		if err != nil {
			return err
		}
		if session.SessionID != "" {
			out.Run.SessionID = session.SessionID
			if session.SyncedIssueSeq > 0 || session.SyncedDescriptionSha != "" {
				out.Issue.SessionSynced = true
				out.Issue.DescriptionChanged = previousSHA != claimedIssueSpecSHA(out.Issue) || out.Issue.ReviewRoundID != uuid.Nil && !out.Issue.ReviewFeedbackSynced
				if session.SyncedStatusKey != "" && session.SyncedStatusKey != out.Issue.StatusKey {
					out.Issue.PreviousStatusKey = session.SyncedStatusKey
				}
				deltaRows, dErr := q.ListIssueDeltaCommentsInternal(ctx, db.ListIssueDeltaCommentsInternalParams{
					WorkspaceID:   wsID,
					IssueID:       issueRow.ID,
					AfterIssueSeq: session.SyncedIssueSeq,
					UpToIssueSeq:  upToSeq,
					RuntimeID:     runtimeID,
					AgentID:       agent.ID,
				})
				if dErr != nil {
					return fmt.Errorf("list issue delta comments: %w", dErr)
				}
				out.Issue.DeltaComments, err = buildBoundedIssueComments(ctx, q, wsID, deltaRows, bundledCommentIDs)
				if err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if err := s.addAppNotices(ctx, claim, notices, out); err != nil {
		return nil, err
	}
	applyExecutionSkillsAndPlatformInstructions(out, agentName, workspaceSkills, capabilities)
	return out, nil
}

func applyExecutionSkillsAndPlatformInstructions(out *protocol.RunExecutionBundle, agentName string, workspaceSkills []protocol.SkillBundle, capabilities []string) {
	skills := assembleRunSkills(out.Agent.IsChiefOfStaff, workspaceSkills)
	if protocol.HasCapability(capabilities, protocol.DaemonCapabilityPlatformSkillV1) && out.Agent.IsChiefOfStaff && out.Chat != nil {
		out.PlatformInstructions = ComposeChiefPlatformInstructions(agentName, out.Chat)
	}
	if protocol.HasCapability(capabilities, protocol.DaemonCapabilitySkillBundlesV1) {
		out.Skills = []protocol.SkillBundle{}
		if len(skills) > 0 {
			out.SkillRefs = make([]protocol.SkillRef, 0, len(skills))
			for _, skill := range skills {
				out.SkillRefs = append(out.SkillRefs, protocol.SkillRefFromBundle(skill))
			}
		}
		if out.Chat != nil && out.Chat.RequestedSkill != nil {
			stamped := stampSkillBundle(*out.Chat.RequestedSkill)
			ref := protocol.SkillRefFromBundle(stamped)
			out.Chat.RequestedSkillRef = &ref
			out.Chat.RequestedSkill = nil
		}
		return
	}
	out.Skills = skills
	if out.Chat != nil && out.Chat.RequestedSkill != nil {
		stamped := stampSkillBundle(*out.Chat.RequestedSkill)
		out.Chat.RequestedSkill = &stamped
	}
}

func buildBoundedIssueComments(ctx context.Context, q *db.Queries, wsID uuid.UUID, rows []db.Comment, bundledCommentIDs map[uuid.UUID]bool) ([]protocol.IssueDeltaComment, error) {
	const budget = 64 * 1024
	remaining := budget
	var out []protocol.IssueDeltaComment
	for _, c := range slices.Backward(rows) {
		if bundledCommentIDs[c.ID] {
			continue
		}
		if remaining == 0 {
			break
		}
		text := NeutralDocMentions(c.Body)
		body := runTextTail(text, remaining)
		remaining -= len(body)
		name, err := runAuthorName(ctx, q, wsID, c.AuthorType, c.AuthorID)
		if err != nil {
			return nil, err
		}
		out = append(out, protocol.IssueDeltaComment{
			IssueSeq:   c.IssueSeq,
			AuthorType: c.AuthorType,
			AuthorName: name,
			Body:       body,
			CreatedAt:  c.CreatedAt,
		})
		if body != text {
			break
		}
	}
	slices.Reverse(out)
	return out, nil
}

func loadRunProject(ctx context.Context, q *db.Queries, wsID, projectID uuid.UUID) (*protocol.ProjectSnapshot, error) {
	project, err := q.GetProject(ctx, db.GetProjectParams{WorkspaceID: wsID, ID: projectID})
	if err != nil {
		return nil, projectLookupError("read execution project", err)
	}
	rows, err := q.ListRunProjectResources(ctx, db.ListRunProjectResourcesParams{WorkspaceID: wsID, ProjectID: projectID})
	if err != nil {
		return nil, fmt.Errorf("read execution project resources: %w", err)
	}
	out := &protocol.ProjectSnapshot{ID: project.ID, Name: project.Name, Resources: make([]protocol.ProjectResourceSnapshot, 0, len(rows))}
	for _, row := range rows {
		var ref resourceRef
		if err := json.Unmarshal(row.Ref, &ref); err != nil {
			return nil, fmt.Errorf("decode execution project resource: %w", err)
		}
		out.Resources = append(out.Resources, protocol.ProjectResourceSnapshot{
			ID: row.ID, Kind: row.Kind, Label: row.Label, Position: row.Position, URL: ref.URL, GitRef: ref.GitRef,
			MachineID: ref.MachineID, Path: ref.Path, Mode: ref.Mode, DockerImage: ref.DockerImage, AutoPR: ref.AutoPR, BaseBranch: ref.BaseBranch,
			VerificationPolicy: decodeVerificationPolicy(row.VerificationPolicy),
		})
	}
	return out, nil
}

func loadRunSkills(ctx context.Context, q *db.Queries, wsID, agentID uuid.UUID) ([]protocol.SkillBundle, error) {
	skills, err := LoadEnabledAgentSkills(ctx, q, wsID, agentID)
	if err != nil {
		return nil, err
	}
	out := make([]protocol.SkillBundle, 0, len(skills))
	for _, skill := range skills {
		bundle := protocol.SkillBundle{ID: skill.ID, Name: skill.Name, Description: skill.Description,
			Content: skill.Content, Files: make([]protocol.SkillFileBundle, 0, len(skill.Files))}
		for _, file := range skill.Files {
			bundle.Files = append(bundle.Files, protocol.SkillFileBundle{RelPath: file.RelPath, Content: file.Content})
		}
		out = append(out, bundle)
	}
	return out, nil
}

func qBundleParams(run db.Run) db.BundleRunInputsParams {
	return db.BundleRunInputsParams{WorkspaceID: run.WorkspaceID, RunID: run.ID, BundledAt: run.ClaimedAt}
}

func deliverPendingPeerRunInputsTx(ctx context.Context, q *db.Queries, claim db.Run) ([]db.BundleRunInputsRow, error) {
	if !claim.IssueID.Valid {
		return nil, nil
	}
	allInputs, err := q.ListRunInputs(ctx, db.ListRunInputsParams{WorkspaceID: claim.WorkspaceID, RunID: claim.ID})
	if err != nil {
		return nil, fmt.Errorf("list run inputs for peer delivery: %w", err)
	}
	var peerIDs []uuid.UUID
	for _, inp := range allInputs {
		if inp.Status == "pending" && (inp.Kind == "peer_ask" || inp.Kind == "peer_reply") {
			peerIDs = append(peerIDs, inp.ID)
		}
	}
	if len(peerIDs) == 0 {
		return nil, nil
	}
	sortUUIDs(peerIDs)
	if _, err := q.LockRunInputs(ctx, db.LockRunInputsParams{WorkspaceID: claim.WorkspaceID, Ids: peerIDs}); err != nil {
		return nil, fmt.Errorf("lock peer run inputs: %w", err)
	}
	delivered := make([]db.BundleRunInputsRow, 0, len(peerIDs))
	for _, id := range peerIDs {
		ack, aErr := q.AckRunInput(ctx, db.AckRunInputParams{
			WorkspaceID: claim.WorkspaceID,
			RunID:       claim.ID,
			ID:          id,
			Status:      "delivered",
			UpdatedAt:   claim.ClaimedAt.Time,
		})
		if errors.Is(aErr, pgx.ErrNoRows) {
			continue
		}
		if aErr != nil {
			return nil, fmt.Errorf("deliver peer run input: %w", aErr)
		}
		ack.BundledAt = claim.ClaimedAt
		delivered = append(delivered, db.BundleRunInputsRow(ack))
	}
	return delivered, nil
}

func isBundledRunInput(input db.RunInput) bool {
	if input.BundledAt.Valid {
		return true
	}
	return (input.Kind == "peer_ask" || input.Kind == "peer_reply") && input.Status == "delivered"
}

type continuationTriggerContext struct {
	ContinuationSummary string `json:"continuation_summary"`
	ContinuationHop     int    `json:"continuation_hop"`
}

type workflowRunContext struct {
	WorkflowID    uuid.UUID `json:"workflow_id"`
	StatusKey     string    `json:"step_status_key"`
	Instructions  string    `json:"step_instructions"`
	NextStatusKey *string   `json:"next_status_key"`
	BackStatusKey *string   `json:"back_status_key"`
}

func loadIssueRunContext(ctx context.Context, q *db.Queries, run db.Run, out *protocol.RunExecutionBundle) (map[uuid.UUID]bool, error) {
	ws := run.WorkspaceID
	bundledCommentIDs := make(map[uuid.UUID]bool)
	if run.WorkflowStep != "" {
		var snapshot workflowRunContext
		if err := json.Unmarshal(run.TriggerContext, &snapshot); err != nil {
			return nil, fmt.Errorf("decode workflow run snapshot: %w", err)
		}
		out.WorkflowStep = &protocol.WorkflowStepSnapshot{WorkflowID: snapshot.WorkflowID, StatusKey: snapshot.StatusKey, Instructions: snapshot.Instructions}
		if snapshot.NextStatusKey != nil {
			out.WorkflowStep.NextStatusKey = *snapshot.NextStatusKey
		}
		if snapshot.BackStatusKey != nil {
			out.WorkflowStep.BackStatusKey = *snapshot.BackStatusKey
		}
	}
	if (run.TriggerKind == "squad_escalation" || run.TriggerKind == "retry" || run.TriggerKind == "failover") && len(run.TriggerContext) > 0 {
		var failure protocol.ChildFailure
		if err := json.Unmarshal(run.TriggerContext, &failure); err != nil {
			return nil, err
		}
		if failure.RunID != uuid.Nil && failure.Identifier != "" {
			out.ChildFailure = &failure
		}
	}
	if run.TriggerKind == "checkpoint_continue" {
		var cont continuationTriggerContext
		if len(run.TriggerContext) > 0 {
			_ = json.Unmarshal(run.TriggerContext, &cont)
		}
		out.Issue.ContinuationSummary = cont.ContinuationSummary
		if out.Issue.ContinuationSummary == "" {
			out.Issue.ContinuationSummary = run.ContinuationSummary
		}
		out.Issue.ContinuationHop = cont.ContinuationHop
		if out.Issue.ContinuationHop == 0 && run.ContinuationHop > 0 {
			out.Issue.ContinuationHop = int(run.ContinuationHop)
		}
	}

	if err := loadIssuePeerContext(ctx, q, run, out); err != nil {
		return nil, err
	}

	rows, err := q.ListRunInputs(ctx, db.ListRunInputsParams{WorkspaceID: ws, RunID: run.ID})
	if err != nil {
		return nil, err
	}
	const budget = 64 * 1024
	const notice = "[Earlier comments truncated — read the full thread with: baton issue comment list <issue>]"
	remaining := budget
	total := 0
	for _, input := range rows {
		if isBundledRunInput(input) {
			if input.SourceCommentID.Valid {
				bundledCommentIDs[input.SourceCommentID.Bytes] = true
			}
			total += len(input.Body)
			if total > budget {
				break
			}
		}
	}
	truncated := total > budget
	if truncated {
		remaining -= len(notice)
	}
	for _, input := range slices.Backward(rows) {
		if !isBundledRunInput(input) {
			continue
		}
		input.Body = NeutralDocMentions(input.Body)
		body := input.Body
		if len(body) > remaining {
			if len(out.Inputs) != 0 {
				break
			}
			body = runTextTail(body, remaining)
		}
		remaining -= len(body)
		name, err := runAuthorName(ctx, q, ws, input.AuthorType, input.AuthorID)
		if err != nil {
			return nil, err
		}
		out.Inputs = append(out.Inputs, protocol.RunInputSnapshot{ID: input.ID, Kind: input.Kind, AuthorType: input.AuthorType, AuthorName: name, Body: body, CreatedAt: input.CreatedAt})
		if body != input.Body {
			break
		}
	}
	slices.Reverse(out.Inputs)
	bodies := []string{out.Issue.Description}
	for _, input := range out.Inputs {
		bodies = append(bodies, input.Body)
	}
	seenDocs := map[uuid.UUID]bool{}
	viewer, err := docRunViewer(ctx, q, run)
	if err != nil {
		return nil, err
	}
	for _, body := range bodies {
		for _, m := range ParseMentions(body) {
			if m.Type != "doc" || seenDocs[m.ID] {
				continue
			}
			seenDocs[m.ID] = true
			item, err := docContextItem(viewer, q, ws, m.ID)
			if errors.Is(err, ErrDocNotFound) {
				continue
			}
			if err != nil {
				return nil, err
			}
			out.Issue.Documents = append(out.Issue.Documents, item)
		}
	}
	if truncated {
		out.Inputs = append([]protocol.RunInputSnapshot{{Body: notice}}, out.Inputs...)
	}

	if !run.SquadID.Valid {
		return bundledCommentIDs, nil
	}
	squad, err := q.GetSquad(ctx, db.GetSquadParams{WorkspaceID: ws, ID: run.SquadID.Bytes})
	if errors.Is(err, pgx.ErrNoRows) || squad.ArchivedAt.Valid {
		return nil, errClaimSquadChanged
	}
	if err != nil {
		return nil, err
	}
	leader, err := q.GetAgent(ctx, db.GetAgentParams{WorkspaceID: ws, ID: squad.LeaderAgentID})
	if errors.Is(err, pgx.ErrNoRows) || leader.ArchivedAt.Valid {
		return nil, errClaimSquadChanged
	}
	if err != nil {
		return nil, err
	}
	members, err := q.ListSquadMembers(ctx, db.ListSquadMembersParams{WorkspaceID: ws, SquadIds: []uuid.UUID{squad.ID}})
	if err != nil {
		return nil, err
	}
	if (childTakeover(run) && run.AgentID != squad.LeaderAgentID) || !squadHasAgent(squad, members, run.AgentID) {
		return nil, errClaimSquadChanged
	}
	if run.AgentID != squad.LeaderAgentID && squad.UpdatedAt.After(run.CreatedAt) {
		leaderRole, err := isSquadLeaderRoleRun(ctx, q, ws, run)
		if err != nil {
			return nil, err
		}
		if leaderRole {
			return nil, errClaimSquadChanged
		}
	}
	brief := &protocol.SquadBriefingSnapshot{ID: squad.ID, Name: squad.Name, Mode: squad.Mode, Role: SquadRoleMember, IsGuest: run.IsGuest, Instructions: squad.Instructions, LeaderAgentID: squad.LeaderAgentID, Members: []protocol.SquadMemberSnapshot{}}
	if run.AgentID == squad.LeaderAgentID {
		brief.Role = SquadRoleLeader
	}
	for _, member := range members {
		var name string
		if member.MemberType == ActorAgent {
			agent, err := q.GetAgent(ctx, db.GetAgentParams{WorkspaceID: ws, ID: member.MemberID})
			if errors.Is(err, pgx.ErrNoRows) || agent.ArchivedAt.Valid {
				continue
			}
			if err != nil {
				return nil, err
			}
			name = agent.Name
		} else {
			name, err = runAuthorName(ctx, q, ws, member.MemberType, member.MemberID)
			if err != nil {
				return nil, err
			}
			if name == "" {
				continue
			}
		}
		if member.MemberType == ActorAgent && member.MemberID == run.AgentID {
			brief.RoleDescription = member.Role
		}
		brief.Members = append(brief.Members, protocol.SquadMemberSnapshot{MemberType: member.MemberType, MemberID: member.MemberID, Name: name, Role: member.Role, IsLeader: member.MemberType == ActorAgent && member.MemberID == squad.LeaderAgentID})
	}
	out.Squad = brief
	return bundledCommentIDs, nil
}

func childTakeover(run db.Run) bool {
	if run.TriggerKind != "squad_escalation" && run.TriggerKind != "retry" && run.TriggerKind != "failover" {
		return false
	}
	var failure protocol.ChildFailure
	return json.Unmarshal(run.TriggerContext, &failure) == nil && failure.RunID != uuid.Nil && failure.Identifier != ""
}

func isSquadLeaderRoleRun(ctx context.Context, q *db.Queries, wsID uuid.UUID, run db.Run) (bool, error) {
	if childTakeover(run) || isJoinedRun(run.TriggerKind, run.TriggerContext) {
		return true, nil
	}
	return q.IsSquadLeaderRoleRun(ctx, db.IsSquadLeaderRoleRunParams{WorkspaceID: wsID, ID: run.ID})
}

func loadIssuePeerContext(ctx context.Context, q *db.Queries, run db.Run, out *protocol.RunExecutionBundle) error {
	ws := run.WorkspaceID
	switch run.TriggerKind {
	case "peer_ask":
		ask, err := q.GetPendingPeerAskForTargetRun(ctx, db.GetPendingPeerAskForTargetRunParams{
			WorkspaceID: ws,
			TargetRunID: pgconv.UUID(run.ID),
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return errClaimPeerAskClosed
		}
		if err != nil {
			return fmt.Errorf("read pending peer ask for target run: %w", err)
		}
		return populatePeerAskContext(ctx, q, ws, ask, out)
	case "peer_reply":
		var trigger peerReplyTriggerContext
		if len(run.TriggerContext) > 0 {
			_ = json.Unmarshal(run.TriggerContext, &trigger)
		}
		if trigger.PeerAskID == uuid.Nil {
			return nil
		}
		ask, err := q.GetPeerAsk(ctx, db.GetPeerAskParams{
			WorkspaceID: ws,
			ID:          trigger.PeerAskID,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read peer ask for reply run: %w", err)
		}
		return populatePeerReplyContext(ctx, q, ws, ask, out)
	default:
		// Handle coalesced peer_ask or peer_reply attached to an existing queued run.
		if ask, err := q.GetPendingPeerAskForTargetRun(ctx, db.GetPendingPeerAskForTargetRunParams{
			WorkspaceID: ws,
			TargetRunID: pgconv.UUID(run.ID),
		}); err == nil {
			return populatePeerAskContext(ctx, q, ws, ask, out)
		}
		if run.IssueID.Valid {
			if asks, err := q.ListIssuePeerAsks(ctx, db.ListIssuePeerAsksParams{
				WorkspaceID: ws,
				IssueID:     run.IssueID.Bytes,
			}); err == nil {
				for _, a := range asks {
					if a.ResumeRunID.Valid && a.ResumeRunID.Bytes == run.ID {
						return populatePeerReplyContext(ctx, q, ws, a, out)
					}
				}
			}
		}
		return nil
	}
}

func populatePeerAskContext(ctx context.Context, q *db.Queries, ws uuid.UUID, ask db.PeerAsk, out *protocol.RunExecutionBundle) error {
	hydrated, err := hydratePeerAsk(ctx, q, ask)
	if err != nil {
		return err
	}
	askerName, err := runAuthorName(ctx, q, ws, ActorAgent, ask.AskerAgentID)
	if err != nil {
		return err
	}
	out.Issue.PeerContext = &protocol.PeerExecutionContext{
		AskID:           ask.ID,
		Kind:            "ask",
		AskerAgentName:  askerName,
		TargetAgentName: out.Agent.Name,
		QuestionBody:    hydrated.QuestionBody,
		Status:          ask.Status,
	}
	return nil
}

func populatePeerReplyContext(ctx context.Context, q *db.Queries, ws uuid.UUID, ask db.PeerAsk, out *protocol.RunExecutionBundle) error {
	hydrated, err := hydratePeerAsk(ctx, q, ask)
	if err != nil {
		return err
	}
	targetName, err := runAuthorName(ctx, q, ws, ActorAgent, ask.TargetAgentID)
	if err != nil {
		return err
	}
	out.Issue.PeerContext = &protocol.PeerExecutionContext{
		AskID:           ask.ID,
		Kind:            "reply",
		AskerAgentName:  out.Agent.Name,
		TargetAgentName: targetName,
		QuestionBody:    hydrated.QuestionBody,
		ReplyBody:       hydrated.ReplyBody,
		Status:          ask.Status,
		Resolution:      ask.Resolution,
	}
	return nil
}

func loadChatExecution(ctx context.Context, q *db.Queries, run db.Run, out *protocol.RunExecutionBundle) error {
	ws, id := run.WorkspaceID, uuid.UUID(run.ChatID.Bytes)
	chat, err := q.GetChatInternal(ctx, db.GetChatInternalParams{WorkspaceID: ws, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return errClaimEnded
	}
	if err != nil {
		return err
	}
	if chat.ArchivedAt.Valid {
		return errClaimBindingChanged
	}
	if chat.DocID.Valid {
		_, err := q.GetChat(ctx, db.GetChatParams{WorkspaceID: ws, ID: id, OwnerUserID: run.TriggeredByID})
		if errors.Is(err, pgx.ErrNoRows) || run.TriggeredByType != ActorMember {
			return errClaimDocRevoked
		}
		if err != nil {
			return err
		}
	}
	var trigger chatTriggerContext
	if err := json.Unmarshal(run.TriggerContext, &trigger); err != nil {
		return fmt.Errorf("decode chat trigger: %w", err)
	}
	msg, err := q.GetChatMessageInternal(ctx, db.GetChatMessageInternalParams{WorkspaceID: ws, ChatID: id, ID: trigger.UserMessageID})
	if err != nil {
		return err
	}
	if msg.Role != "user" || msg.TurnSeq != run.ChatTurnSeq.Int64 || trigger.TurnSeq != msg.TurnSeq {
		return errors.New("chat run trigger does not match its turn")
	}
	out.Chat = &protocol.ChatExecutionSnapshot{
		ID: id, Title: chat.Title, Visibility: chat.Visibility, AutoMode: chat.AutoMode,
		DocumentDiscussion: chat.DocID.Valid, TurnSeq: msg.TurnSeq, TriggerMessageID: msg.ID, TriggerBody: NeutralDocMentions(msg.Body),
		IssueCreation: chat.IssueCreation && !chat.DocID.Valid && run.TriggeredByType == ActorMember && run.TriggeredByID == chat.OwnerUserID && chat.AgentID == run.AgentID,
	}
	if chat.IssueCreation || chat.DocID.Valid {
		out.Agent.IsChiefOfStaff = false
	}
	viewer, err := docRunViewer(ctx, q, run)
	if err != nil {
		return err
	}
	projectID := trigger.ContextProjectID
	if out.Chat.IssueCreation {
		projectID = pgconv.PtrUUID(chat.IssueCreationProjectID)
	}
	contextItems, err := loadChatContextItems(viewer, q, ws, msg.Body, projectID)
	if err != nil {
		return err
	}
	out.Chat.ContextItems = contextItems
	if trigger.SkillSlug != "" {
		skill, err := loadChatRequestedSkill(ctx, q, ws, trigger.SkillSlug)
		if err != nil {
			return err
		}
		out.Chat.RequestedSkill = skill
	}
	session, sessErr := q.GetAgentChatSession(ctx, db.GetAgentChatSessionParams{WorkspaceID: ws, ChatID: id, AgentID: run.AgentID, RuntimeID: run.RuntimeID.Bytes})
	if sessErr != nil && !errors.Is(sessErr, pgx.ErrNoRows) {
		return sessErr
	}
	out.Run.SessionID = session.SessionID
	rows, err := q.ListChatMessagesUpToTurnSeqInternal(ctx, db.ListChatMessagesUpToTurnSeqInternalParams{WorkspaceID: ws, ChatID: id, RunID: pgconv.UUID(run.ID), TurnSeq: run.ChatTurnSeq.Int64})
	if err != nil {
		return err
	}
	files, err := chatTurnAttachments(ctx, q, ws, id, rows)
	if err != nil {
		return err
	}
	out.Chat.TriggerAttachments = attachmentSnapshots(files[msg.ID])
	remaining := 64 * 1024
	for _, row := range slices.Backward(rows) {
		if row.ID == msg.ID {
			continue
		}
		if remaining == 0 {
			break
		}
		row.Body = NeutralDocMentions(row.Body)
		body := runTextTail(row.Body, remaining)
		remaining -= len(body)
		name, err := runAuthorName(ctx, q, ws, row.AuthorType, row.AuthorID)
		if err != nil {
			return err
		}
		out.Chat.History = append(out.Chat.History, protocol.ChatHistoryMessage{
			TurnSeq:     row.TurnSeq,
			Role:        row.Role,
			AuthorName:  name,
			Body:        body,
			Steered:     row.SteeredRunID.Valid,
			CreatedAt:   row.CreatedAt,
			Attachments: attachmentSnapshots(files[row.ID]),
		})
	}
	slices.Reverse(out.Chat.History)
	if out.Agent.IsChiefOfStaff && !chat.DocID.Valid && !chat.IssueCreation && msg.TurnSeq == 1 && len(out.Chat.History) == 0 {
		out.Chat.OpeningAlreadySent = true
	}

	if sessErr == nil && session.SessionID != "" && session.SyncedTurnSeq > 0 {
		out.Chat.SessionSynced = true
		deltaRows, dErr := q.ListChatDeltaMessagesInternal(ctx, db.ListChatDeltaMessagesInternalParams{
			WorkspaceID:      ws,
			ChatID:           id,
			AfterTurnSeq:     session.SyncedTurnSeq,
			UpToTurnSeq:      run.ChatTurnSeq.Int64,
			TriggerMessageID: msg.ID,
			RuntimeID:        run.RuntimeID.Bytes,
			AgentID:          run.AgentID,
		})
		if dErr != nil {
			return dErr
		}
		deltaFiles, err := chatTurnAttachments(ctx, q, ws, id, deltaRows)
		if err != nil {
			return err
		}
		deltaRemaining := 64 * 1024
		for _, row := range slices.Backward(deltaRows) {
			if deltaRemaining == 0 {
				break
			}
			row.Body = NeutralDocMentions(row.Body)
			body := runTextTail(row.Body, deltaRemaining)
			deltaRemaining -= len(body)
			name, nErr := runAuthorName(ctx, q, ws, row.AuthorType, row.AuthorID)
			if nErr != nil {
				return nErr
			}
			out.Chat.Delta = append(out.Chat.Delta, protocol.ChatHistoryMessage{
				TurnSeq:     row.TurnSeq,
				Role:        row.Role,
				AuthorName:  name,
				Body:        body,
				Steered:     row.SteeredRunID.Valid,
				CreatedAt:   row.CreatedAt,
				Attachments: attachmentSnapshots(deltaFiles[row.ID]),
			})
		}
		slices.Reverse(out.Chat.Delta)
	}
	return nil
}

func docRunViewer(ctx context.Context, q *db.Queries, run db.Run) (context.Context, error) {
	principal := RunPrincipal{
		RunID:       run.ID,
		AgentID:     run.AgentID,
		WorkspaceID: run.WorkspaceID,
		IssueID:     run.IssueID.Bytes,
		ChatID:      run.ChatID.Bytes,
		Scope:       runScope(run),
		IsGuest:     run.IsGuest,
	}
	if run.IssueID.Valid {
		if bound, err := q.GetIssue(ctx, db.GetIssueParams{WorkspaceID: run.WorkspaceID, ID: run.IssueID.Bytes}); err == nil && bound.ProjectID.Valid {
			principal.BoundProjectID = bound.ProjectID.Bytes
		}
	}
	var delegatedChat bool
	if run.ChatID.Valid {
		if chat, err := q.GetChatInternal(ctx, db.GetChatInternalParams{WorkspaceID: run.WorkspaceID, ID: run.ChatID.Bytes}); err == nil {
			principal.ChatOwnerUserID = chat.OwnerUserID
			delegatedChat = chat.IssueCreation && !chat.DocID.Valid
			if chat.DocID.Valid && chat.DocThreadID.Valid {
				principal.IsDocDiscussion = true
				principal.DocID = chat.DocID.Bytes
				principal.DocThreadID = chat.DocThreadID.Bytes
			} else if !chat.DocID.Valid && chat.Visibility == "private" && chat.OwnerUserID != uuid.Nil {
				principal.IsPrivateChat = true
			}
		}
	}
	if ag, err := q.GetAgent(ctx, db.GetAgentParams{WorkspaceID: run.WorkspaceID, ID: run.AgentID}); err == nil {
		principal.IsChiefOfStaff = ag.IsChiefOfStaff && !delegatedChat && !principal.IsDocDiscussion
	}
	if run.TriggeredByType == ActorMember {
		member, err := q.GetMember(ctx, db.GetMemberParams{WorkspaceID: run.WorkspaceID, UserID: run.TriggeredByID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ctx, errTriggerMemberRemoved
		}
		if err != nil {
			return ctx, fmt.Errorf("read trigger member: %w", err)
		}
		principal.TriggerUserID = run.TriggeredByID
		principal.TriggerUserRole = member.Role
	}
	if origin := runRowOriginUserID(run); origin.Valid {
		principal.OriginUserID = origin.Bytes
		if origin.Bytes == principal.TriggerUserID {
			principal.OriginUserRole = principal.TriggerUserRole
		} else {
			member, err := q.GetMember(ctx, db.GetMemberParams{WorkspaceID: run.WorkspaceID, UserID: origin.Bytes})
			switch {
			case errors.Is(err, pgx.ErrNoRows):
				principal.OriginDeparted = true
			case err != nil:
				return ctx, fmt.Errorf("read origin member: %w", err)
			default:
				principal.OriginUserRole = member.Role
			}
		}
	}
	return WithRunPrincipal(ctx, principal, ""), nil
}
func docContextItem(ctx context.Context, q *db.Queries, ws, id uuid.UUID) (protocol.ChatContextItem, error) {
	d, err := visibleDoc(ctx, q, ws, id, false)
	if err != nil {
		return protocol.ChatContextItem{}, err
	}
	return protocol.ChatContextItem{Kind: "doc", ID: id.String(), Label: d.Title, Summary: fmt.Sprintf("revision %d. Read current Markdown with baton doc get %s. Use baton doc edit for local changes and baton doc update for a full rewrite. If doc edit is missing, upgrade the Baton CLI.", d.Revision, id)}, nil
}

func loadChatContextItems(ctx context.Context, q *db.Queries, ws uuid.UUID, body string, ctxProjectID *uuid.UUID) ([]protocol.ChatContextItem, error) {
	mentions := ParseMentions(body)
	if ctxProjectID != nil && *ctxProjectID != uuid.Nil {
		mentions = append([]Mention{{Type: "project", ID: *ctxProjectID}}, mentions...)
	}
	if len(mentions) == 0 {
		return nil, nil
	}
	seen := make(map[Mention]struct{}, len(mentions))
	items := make([]protocol.ChatContextItem, 0, len(mentions))
	var issuePrefix string
	// Each detailed issue contributes at most 3,000 description and 5,000 comment characters.
	const maxReferencedIssues = 3
	issueCount := 0
	for _, m := range mentions {
		if _, dup := seen[m]; dup {
			continue
		}
		seen[m] = struct{}{}
		switch m.Type {
		case "all":
			items = append(items, protocol.ChatContextItem{Kind: "all", ID: "all", Label: "All workspace members"})
		case "doc":
			item, err := docContextItem(ctx, q, ws, m.ID)
			if errors.Is(err, ErrDocNotFound) {
				continue
			}
			if err != nil {
				return nil, err
			}
			items = append(items, item)
		case ActorAgent:
			agent, err := q.GetAgent(ctx, db.GetAgentParams{WorkspaceID: ws, ID: m.ID})
			if errors.Is(err, pgx.ErrNoRows) {
				continue
			}
			if err != nil {
				return nil, fmt.Errorf("load chat context agent: %w", err)
			}
			viewerID := uuid.Nil
			if run, ok := RunPrincipalFrom(ctx); ok {
				viewerID = run.ActiveOriginUserID()
			} else if v, ok := ViewerFromContext(ctx); ok {
				viewerID = v.UserID
			}
			accessible, err := canAccessAgent(ctx, q, agent, viewerID)
			if err != nil {
				return nil, fmt.Errorf("check chat context agent access: %w", err)
			}
			if !accessible {
				continue
			}
			items = append(items, protocol.ChatContextItem{
				Kind:    "agent",
				ID:      agent.ID.String(),
				Label:   agent.Name,
				Summary: summarizeContextText(agent.Description, 200),
			})
		case ActorSquad:
			squad, err := q.GetSquad(ctx, db.GetSquadParams{WorkspaceID: ws, ID: m.ID})
			if errors.Is(err, pgx.ErrNoRows) {
				continue
			}
			if err != nil {
				return nil, fmt.Errorf("load chat context squad: %w", err)
			}
			summary := summarizeContextText(squad.Description, 200)
			if squad.Mode != "" {
				if summary != "" {
					summary = "mode=" + squad.Mode + " " + summary
				} else {
					summary = "mode=" + squad.Mode
				}
			}
			items = append(items, protocol.ChatContextItem{
				Kind:    "squad",
				ID:      squad.ID.String(),
				Label:   squad.Name,
				Summary: summary,
			})
		case ActorMember:
			name, err := runAuthorName(ctx, q, ws, ActorMember, m.ID)
			if err != nil {
				return nil, fmt.Errorf("load chat context member: %w", err)
			}
			if name == "" {
				continue
			}
			items = append(items, protocol.ChatContextItem{
				Kind:  "member",
				ID:    m.ID.String(),
				Label: name,
			})
		case "issue":
			if issueCount == maxReferencedIssues {
				continue
			}
			issue, err := visibleIssue(ctx, q, ws, m.ID)
			if errors.Is(err, ErrIssueNotFound) {
				continue
			}
			if err != nil {
				return nil, fmt.Errorf("load chat context issue: %w", err)
			}
			if issuePrefix == "" {
				wsRow, err := issueWorkspace(ctx, q, ws)
				if err != nil {
					return nil, err
				}
				issuePrefix = wsRow.IssuePrefix
			}
			identifier := FormatIssueIdentifier(issuePrefix, issue.Number)
			summary, err := chatIssueSummary(ctx, q, issue)
			if err != nil {
				return nil, err
			}
			issueCount++
			items = append(items, protocol.ChatContextItem{
				Kind:    "issue",
				ID:      issue.ID.String(),
				Label:   identifier + " " + issue.Title,
				Summary: summary,
			})
		case "project":
			project, err := visibleProject(ctx, q, ws, m.ID)
			if errors.Is(err, ErrProjectNotFound) {
				continue
			}
			if err != nil {
				return nil, fmt.Errorf("load chat context project: %w", err)
			}
			summary := summarizeContextText(project.Description, 200)
			if summary == "" && project.Status != "" {
				summary = "status=" + project.Status
			}
			items = append(items, protocol.ChatContextItem{
				Kind:    "project",
				ID:      project.ID.String(),
				Label:   project.Name,
				Summary: summary,
			})
		case "workflow":
			workflows, err := q.ListWorkflows(ctx, db.ListWorkflowsParams{WorkspaceID: ws, WorkflowID: pgconv.UUID(m.ID)})
			if err != nil {
				return nil, fmt.Errorf("load chat context workflow: %w", err)
			}
			if len(workflows) == 0 {
				continue
			}
			wf := workflows[0]
			items = append(items, protocol.ChatContextItem{
				Kind:    "workflow",
				ID:      wf.ID.String(),
				Label:   wf.Name,
				Summary: summarizeContextText(wf.Description, 200),
			})
		}
	}
	if len(items) == 0 {
		return nil, nil
	}
	return items, nil
}

func loadChatRequestedSkill(ctx context.Context, q *db.Queries, ws uuid.UUID, slug string) (*protocol.SkillBundle, error) {
	skillID, err := q.GetSkillIDByName(ctx, db.GetSkillIDByNameParams{WorkspaceID: ws, Name: slug})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("find chat requested skill: %w", err)
	}
	skill, err := q.GetSkill(ctx, db.GetSkillParams{WorkspaceID: ws, ID: skillID})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load chat requested skill: %w", err)
	}
	files, err := q.ListSkillFiles(ctx, db.ListSkillFilesParams{WorkspaceID: ws, SkillID: skill.ID})
	if err != nil {
		return nil, fmt.Errorf("load chat requested skill files: %w", err)
	}
	raw := protocol.SkillBundle{
		ID:          skill.ID,
		Name:        skill.Name,
		Description: skill.Description,
		Content:     skill.Content,
		Source:      protocol.SkillSourceWorkspace,
		Files:       make([]protocol.SkillFileBundle, 0, len(files)),
	}
	for _, f := range files {
		raw.Files = append(raw.Files, protocol.SkillFileBundle{RelPath: f.RelPath, Content: f.Content})
	}
	bundle := stampSkillBundle(raw)
	return &bundle, nil
}

func chatIssueSummary(ctx context.Context, q *db.Queries, issue db.Issue) (string, error) {
	var summary strings.Builder
	summary.WriteString("status=" + issue.StatusKey)
	if issue.Priority != "" && issue.Priority != PriorityNone {
		summary.WriteString(" priority=" + issue.Priority)
	}
	if description := chatContextExcerpt(issue.Description, 3000); description != "" {
		fmt.Fprintf(&summary, "\n  Description: %s", description)
	}
	comments, err := q.ListLatestChatIssueComments(ctx, db.ListLatestChatIssueCommentsParams{WorkspaceID: issue.WorkspaceID, IssueID: issue.ID})
	if err != nil {
		return "", fmt.Errorf("load referenced issue comments: %w", err)
	}
	if len(comments) > 0 {
		summary.WriteString("\n  Recent comments (newest first):")
	}
	for _, comment := range comments {
		name, err := runAuthorName(ctx, q, issue.WorkspaceID, comment.AuthorType, comment.AuthorID)
		if err != nil {
			return "", fmt.Errorf("load referenced issue comment author: %w", err)
		}
		if name == "" {
			name = comment.AuthorType
		}
		fmt.Fprintf(&summary, "\n  - %s (%s): %s", summarizeContextText(name, 200), comment.CreatedAt.UTC().Format(time.RFC3339),
			chatContextExcerpt(comment.Body, 1000))
	}
	return summary.String(), nil
}

func chatContextExcerpt(body string, maxRunes int) string {
	text := truncateRunesSafe(strings.TrimSpace(NeutralDocMentions(body)), maxRunes)
	return strings.ReplaceAll(text, "\n", "\n    ")
}

func summarizeContextText(raw string, maxRunes int) string {
	s := strings.Join(strings.Fields(raw), " ")
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	runes := []rune(s)
	return string(runes[:maxRunes])
}

func runTextTail(body string, budget int) string {
	if len(body) <= budget {
		return body
	}
	at := len(body) - budget
	for at < len(body) && !utf8.RuneStart(body[at]) {
		at++
	}
	return body[at:]
}

type authorNameCacheKey struct {
	ws   uuid.UUID
	kind string
	id   uuid.UUID
}

type authorNameCacheContextKey struct{}

func withAuthorNameCache(ctx context.Context) context.Context {
	return context.WithValue(ctx, authorNameCacheContextKey{}, make(map[authorNameCacheKey]string))
}

func runAuthorName(ctx context.Context, q *db.Queries, ws uuid.UUID, kind string, id uuid.UUID) (string, error) {
	cache, _ := ctx.Value(authorNameCacheContextKey{}).(map[authorNameCacheKey]string)
	key := authorNameCacheKey{ws: ws, kind: kind, id: id}
	if cache != nil {
		if name, ok := cache[key]; ok {
			return name, nil
		}
	}
	var name string
	var err error
	if kind == ActorAgent {
		row, rErr := q.GetAgent(ctx, db.GetAgentParams{WorkspaceID: ws, ID: id})
		if errors.Is(rErr, pgx.ErrNoRows) {
			name = ""
		} else {
			name, err = row.Name, rErr
		}
	} else if kind == ActorAutopilot {
		row, rErr := q.GetAutopilot(ctx, db.GetAutopilotParams{WorkspaceID: ws, ID: id})
		if errors.Is(rErr, pgx.ErrNoRows) {
			name = "Autopilot"
		} else if rErr != nil {
			return "", rErr
		} else {
			name = "Autopilot: " + row.Name
		}
	} else {
		member, mErr := isIssueMember(ctx, q, ws, id)
		if mErr != nil {
			return "", mErr
		}
		if member {
			row, uErr := q.GetUserByID(ctx, id)
			if errors.Is(uErr, pgx.ErrNoRows) {
				name = ""
			} else {
				name, err = row.Name, uErr
			}
		}
	}
	if err != nil {
		return "", err
	}
	if cache != nil {
		cache[key] = name
	}
	return name, nil
}
func loadTaskRelationships(ctx context.Context, q *db.Queries, issue db.Issue, prefix string, agentID uuid.UUID) (*protocol.TaskRelationships, error) {
	r := &protocol.TaskRelationships{SquadAssigned: issue.AssigneeType.String == ActorSquad, Responsible: issue.AssigneeType.String == ActorAgent && issue.AssigneeID == pgconv.UUID(agentID)}
	if r.SquadAssigned {
		squad, err := q.GetSquad(ctx, db.GetSquadParams{WorkspaceID: issue.WorkspaceID, ID: issue.AssigneeID.Bytes})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, err
		}
		r.Responsible = err == nil && squad.LeaderAgentID == agentID
	}
	related := func(id uuid.UUID, number int32) protocol.RelatedIssue {
		return protocol.RelatedIssue{ID: id, Identifier: FormatIssueIdentifier(prefix, number)}
	}
	if issue.ParentID.Valid && issue.ProjectID.Valid {
		p, err := q.GetIssue(ctx, db.GetIssueParams{WorkspaceID: issue.WorkspaceID, ID: issue.ParentID.Bytes})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, err
		}
		if err == nil && p.ProjectID == issue.ProjectID && (p.AssigneeType.String == ActorAgent || p.AssigneeType.String == ActorSquad) {
			r.Parent = new(related(p.ID, p.Number))
		}
	}
	children, err := q.ListFinishedChildIssues(ctx, db.ListFinishedChildIssuesParams{WorkspaceID: issue.WorkspaceID, ParentID: pgconv.UUID(issue.ID)})
	if err != nil {
		return nil, err
	}
	for _, i := range children {
		r.FinishedChildren = append(r.FinishedChildren, related(i.ID, i.Number))
	}
	links, err := q.ListIssueDependencyLinks(ctx, db.ListIssueDependencyLinksParams{WorkspaceID: issue.WorkspaceID, ID: issue.ID})
	if err != nil {
		return nil, err
	}
	for _, l := range links {
		if l.IssueID == issue.ID && l.Category == "done" {
			r.FinishedPrerequisites = append(r.FinishedPrerequisites, related(l.BlockerID, l.Number))
		}
	}
	sourcesByID := map[uuid.UUID][]*protocol.RelatedIssue{}
	for _, sources := range [][]protocol.RelatedIssue{r.FinishedChildren, r.FinishedPrerequisites} {
		for n := range sources {
			i := &sources[n]
			sourcesByID[i.ID] = append(sourcesByID[i.ID], i)
		}
	}
	if len(sourcesByID) > 0 {
		rows, err := q.LatestTaskDeliveries(ctx, db.LatestTaskDeliveriesParams{WorkspaceID: issue.WorkspaceID, IssueIds: slices.Collect(maps.Keys(sourcesByID))})
		if err != nil {
			return nil, err
		}
		for _, d := range rows {
			for _, i := range sourcesByID[d.IssueID.Bytes] {
				i.EmptyDelivery = d.EmptyDelivery
				i.DeliveredAt = d.FinishedAt.Time
				i.DeliveryRunID, i.HeadSHA, i.DeliveredBranch, i.Uncertain = d.ID, d.HeadSha, d.BranchName, d.Uncertain
			}
		}
	}
	return r, nil
}
