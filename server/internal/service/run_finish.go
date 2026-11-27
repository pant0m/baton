package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/protocol"
)

const (
	runHeartbeatExpired   = "run failed (runtime heartbeat expired)"
	runGenerationReplaced = "run failed (runtime generation replaced)"
)

func PublicRunFailureMessage(status, kind, stored string) string {
	if status != "failed" {
		return ""
	}
	switch stored {
	case runHeartbeatExpired, runGenerationReplaced:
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
	req.FailureMessage = ""
	return s.finishRun(ctx, wsID, ownerUserID, runID, req, 0)
}

// RecoverOrphanRun rechecks generation and lease under the same locks as FinishRun.
func (s *RunService) RecoverOrphanRun(ctx context.Context, wsID, runID uuid.UUID, expectedGeneration int64, orphanTimeout time.Duration) (protocol.FinishRunResponse, error) {
	return s.finishRun(ctx, wsID, uuid.Nil, runID, protocol.FinishRunRequest{
		Generation: expectedGeneration, Outcome: "failed", FailureKind: "transient",
	}, orphanTimeout)
}

func (s *RunService) finishRun(ctx context.Context, wsID, owner, runID uuid.UUID, req protocol.FinishRunRequest, orphanTimeout time.Duration) (protocol.FinishRunResponse, error) {
	initial, err := s.Get(ctx, wsID, runID)
	if err != nil {
		return protocol.FinishRunResponse{}, err
	}
	if owner != uuid.Nil && initial.RuntimeID != issueUUID(req.RuntimeID) {
		return protocol.FinishRunResponse{}, ErrRuntimeForbidden
	}
	actor := Actor{Type: "agent", ID: initial.AgentID}
	out := protocol.FinishRunResponse{RunID: runID}
	var finished, retry db.Run
	var moved *Issue
	var rebalanced bool
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if err := lockIssueWorkspace(ctx, q, wsID); err != nil {
			return err
		}
		_, err := q.LockActiveIssueStatusForUse(ctx, db.LockActiveIssueStatusForUseParams{WorkspaceID: wsID, Key: "todo"})
		if err != nil {
			return fmt.Errorf("lock todo status for run finish: %w", err)
		}
		issue, position, rebalanceColumn, err := lockRunIssue(ctx, q, wsID, initial.IssueID.Bytes, req.Outcome == "failed")
		if err != nil {
			return err
		}
		var runtime db.Runtime
		if initial.RuntimeID.Valid {
			runtime, err = q.LockRuntimeForRun(ctx, db.LockRuntimeForRunParams{WorkspaceID: wsID, ID: initial.RuntimeID.Bytes})
			if owner != uuid.Nil {
				if err := verifyRunRuntime(runtime, err, owner, req.Generation); err != nil {
					return err
				}
			} else if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("lock orphaned run runtime: %w", err)
			}
		}
		agent, err := q.LockAgentForRun(ctx, db.LockAgentForRunParams{WorkspaceID: wsID, ID: initial.AgentID})
		if err != nil {
			return agentWriteError("lock agent for run finish", err)
		}
		row, err := q.LockRun(ctx, db.LockRunParams{WorkspaceID: wsID, ID: runID})
		if err != nil {
			return runLookupError(err)
		}
		if owner != uuid.Nil {
			if err := checkRunIdentity(row, req.RuntimeID, req.Generation); err != nil {
				return err
			}
		}
		out.Status = row.Status
		if terminalRun(row.Status) {
			retryID, err := q.GetRunRetry(ctx, db.GetRunRetryParams{WorkspaceID: wsID, RetryOfRunID: issueUUID(runID)})
			if err == nil {
				out.RetryRunID = &retryID
			} else if !errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("read existing run retry: %w", err)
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
		finished, err = terminateRunTx(ctx, q, row, req.Outcome, req.FailureKind, PublicRunFailureMessage(req.Outcome, req.FailureKind, req.FailureMessage), sessionID, now)
		if err != nil {
			return err
		}
		out.Status = finished.Status
		if req.SessionID != "" && req.Outcome != "cancelled" && issue.ID != uuid.Nil {
			if err := q.UpsertAgentIssueSession(ctx, db.UpsertAgentIssueSessionParams{
				WorkspaceID: wsID, AgentID: row.AgentID, IssueID: row.IssueID.Bytes,
				RuntimeID: row.RuntimeID.Bytes, SessionID: sessionID, UpdatedAt: now,
			}); err != nil {
				return fmt.Errorf("save agent issue session: %w", err)
			}
		}
		if req.Outcome != "failed" || issue.ID == uuid.Nil {
			return nil
		}
		if req.FailureKind == "transient" && row.Attempt < 2 && !agent.ArchivedAt.Valid {
			retry, err = enqueueRun(ctx, q, db.EnqueueRunParams{
				WorkspaceID: wsID, IssueID: row.IssueID, AgentID: row.AgentID, RuntimeID: agent.RuntimeID,
				TriggerKind: "retry", TriggeredByType: row.TriggeredByType, TriggeredByID: row.TriggeredByID,
				Attempt: row.Attempt + 1, RetryOfRunID: issueUUID(row.ID), CreatedAt: now, RunMode: "json", TriggerContext: []byte("{}"),
			})
			if err != nil {
				return err
			}
			out.RetryRunID = &retry.ID
			return nil
		}
		if issue.StatusKey != "in_progress" {
			return nil
		}
		pending, err := q.HasUnfinishedIssueRun(ctx, db.HasUnfinishedIssueRunParams{WorkspaceID: wsID, IssueID: issueUUID(issue.ID)})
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
		if err := RecordIssueActivities(ctx, q, actor, &issue, updated, IssueActivityContext{StatusReason: IssueActivityReasonRunFailed}); err != nil {
			return err
		}
		workspace, err := issueWorkspace(ctx, q, wsID)
		if err != nil {
			return err
		}
		detail, err := readIssueDetailWithAttachments(ctx, q, workspace.IssuePrefix, updated)
		moved = &detail
		return err
	})
	if err != nil {
		return protocol.FinishRunResponse{}, err
	}
	if finished.ID != uuid.Nil {
		s.publishRun(actor, finished)
	}
	s.publishQueued(actor, retry)
	if moved != nil {
		s.publish(wsID, actor, EventIssueUpdated, *moved)
		s.publish(wsID, actor, EventActivityCreated, moved.ID)
		if rebalanced {
			s.publish(wsID, actor, EventIssuePositionsChanged, "todo")
		}
	}
	return out, nil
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
