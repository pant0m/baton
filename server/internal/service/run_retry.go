package service

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

var (
	ErrRunNotRetryable       = errors.New("run is not retryable")
	ErrIssueRunAlreadyActive = errors.New("issue already has an unfinished run")
	ErrRunAlreadyRetried     = errors.New("run already has a retry")
	ErrAgentArchived         = ErrAgentAlreadyArchived
	ErrAgentUnbound          = errors.New("agent is not bound to a runtime")
)

func (s *RunService) RetryRun(ctx context.Context, wsID uuid.UUID, actor Actor, runID uuid.UUID) (db.Run, error) {
	initial, err := s.getRunScope(ctx, wsID, runID)
	if err != nil {
		return db.Run{}, err
	}
	if !initial.IssueID.Valid {
		return db.Run{}, ErrRunNotFound
	}

	var retry db.Run
	var inputs []db.RunInput
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if err := lockIssueWorkspaceShare(ctx, q, wsID); err != nil {
			return err
		}
		lockedIssue, err := q.LockIssueForWrite(ctx, db.LockIssueForWriteParams{WorkspaceID: wsID, ID: initial.IssueID.Bytes})
		if err != nil {
			return issueLookupError("lock issue for retry", err)
		}
		if err := checkIssueVisible(ctx, q, wsID, lockedIssue); err != nil {
			if errors.Is(err, ErrIssueNotFound) {
				return ErrRunNotFound
			}
			return err
		}
		if initial.SquadID.Valid {
			if _, err := q.LockSquadsForWrite(ctx, db.LockSquadsForWriteParams{WorkspaceID: wsID, Ids: []uuid.UUID{initial.SquadID.Bytes}}); err != nil {
				return fmt.Errorf("lock squad for retry: %w", err)
			}
		}
		agent, agentErr := q.LockAgentForRun(ctx, db.LockAgentForRunParams{WorkspaceID: wsID, ID: initial.AgentID})
		row, err := q.LockIssueRun(ctx, db.LockIssueRunParams{WorkspaceID: wsID, ID: runID})
		if err != nil {
			return runLookupError(err)
		}
		if row.Status != "failed" && row.Status != "cancelled" {
			if row.Status == "queued" || activeRun(row.Status) {
				return wrapSentinelReason(ErrRunNotRetryable, fmt.Sprintf("run %s is %s and not retryable; only failed or cancelled runs can be retried (wait for it to finish or run \"baton run cancel %s\" first)", row.ID, row.Status, row.ID))
			}
			return wrapSentinelReason(ErrRunNotRetryable, fmt.Sprintf("run %s has status %q and is not retryable; only failed or cancelled runs can be retried", row.ID, row.Status))
		}
		existingRetryID, err := q.GetRunRetry(ctx, db.GetRunRetryParams{WorkspaceID: wsID, RetryOfRunID: pgconv.UUID(runID)})
		if err == nil {
			return wrapSentinelReason(ErrRunAlreadyRetried, fmt.Sprintf("run %s already has retry run %s; inspect or wait for it with \"baton run show %s\"", runID, existingRetryID, existingRetryID))
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("read existing run retry: %w", err)
		}
		active, err := q.HasUnfinishedIssueRun(ctx, db.HasUnfinishedIssueRunParams{WorkspaceID: wsID, IssueID: row.IssueID})
		if err != nil {
			return fmt.Errorf("check unfinished issue runs: %w", err)
		}
		if active {
			if runs, listErr := q.ListRuns(ctx, db.ListRunsParams{WorkspaceID: wsID, IssueID: row.IssueID, PageSize: 20}); listErr == nil {
				for _, r := range runs {
					if r.Status == "queued" || activeRun(r.Status) {
						return wrapSentinelReason(ErrIssueRunAlreadyActive, fmt.Sprintf("issue already has an unfinished run %s (status %q); wait for it to finish or run \"baton run cancel %s\" before retrying", r.ID, r.Status, r.ID))
					}
				}
			}
			return wrapSentinelReason(ErrIssueRunAlreadyActive, "issue already has an unfinished run; wait for it to finish or cancel it with \"baton run cancel <id>\" before retrying")
		}
		if agentErr != nil {
			return agentWriteError("lock agent for retry", agentErr)
		}
		if err := requireAgentAccess(ctx, q, agent, agentRequester(ctx, actor), ErrRunNotFound); err != nil {
			return err
		}
		if agent.ArchivedAt.Valid {
			return ErrAgentArchived
		}
		if !agent.RuntimeID.Valid {
			return ErrAgentUnbound
		}
		retry, err = enqueueRunRetry(ctx, q, row, agent, actor, s.now())
		if err != nil {
			return err
		}
		inputs, err = copyRetryInputs(ctx, q, row, retry)
		return err
	})
	if err != nil {
		return db.Run{}, err
	}
	s.publishQueued(actor, retry)
	for _, input := range inputs {
		s.publishRunInput(actor, retry, input, nil)
	}
	return retry, nil
}

func copyRetryInputs(ctx context.Context, q *db.Queries, original, retry db.Run) ([]db.RunInput, error) {
	inputs, err := q.ListRunInputs(ctx, db.ListRunInputsParams{WorkspaceID: original.WorkspaceID, RunID: original.ID})
	if err != nil {
		return nil, err
	}
	var copies []db.RunInput
	for _, input := range inputs {
		if !input.SourceCommentID.Valid || input.Kind == "steer_comment" {
			continue
		}
		copied, err := copyRunCommentInput(ctx, q, retry, input, input.Kind, input.CreatedAt)
		if err != nil {
			return nil, err
		}
		copies = append(copies, copied)
	}
	return copies, nil
}
