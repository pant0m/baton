package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	db "baton/server/pkg/db/generated"
)

// maybeAdvanceIssueOnRunStart moves a todo issue to in_progress in a separate
// transaction after StartRun commits so StartRun never locks issues (rank 5)
// after runtimes (rank 9) or runs (rank 13).
func (s *RunService) maybeAdvanceIssueOnRunStart(ctx context.Context, wsID uuid.UUID, row db.Run, actor Actor) {
	if s == nil || !row.IssueID.Valid || row.IsGuest || row.WorkflowStep != "" {
		return
	}
	issueID := row.IssueID.Bytes
	initial, err := s.queries.GetIssue(ctx, db.GetIssueParams{WorkspaceID: wsID, ID: issueID})
	if errors.Is(err, pgx.ErrNoRows) {
		return
	}
	if err != nil {
		s.logRunStartAutoAdvanceError(ctx, wsID, issueID, row.ID, err)
		return
	}
	if initial.StatusKey != "todo" {
		return
	}

	var moved *Issue
	var rebalanced bool
	ctx, inboxHints := WithInboxHints(ctx)
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if err := lockIssueWorkspaceShare(ctx, q, wsID); err != nil {
			return err
		}
		if _, err := q.LockActiveIssueStatusForUse(ctx, db.LockActiveIssueStatusForUseParams{WorkspaceID: wsID, Key: "in_progress"}); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			return fmt.Errorf("lock in_progress status for run start: %w", err)
		}
		issue, err := q.GetIssue(ctx, db.GetIssueParams{WorkspaceID: wsID, ID: issueID})
		if errors.Is(err, pgx.ErrNoRows) || err == nil && issue.StatusKey != "todo" {
			return nil
		}
		if err != nil {
			return issueLookupError("read issue for run start", err)
		}
		steps, err := ApplicableIssueSteps(ctx, q, wsID, issue.ProjectID, issue.IssueTypeKey)
		if errors.Is(err, ErrWorkflowNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		step, found := findIssueStep(steps, "in_progress")
		if !found || step.RequiresReview || step.Handler.Type != "none" {
			return nil
		}
		if checkReviewPosition(steps, step, uuid.Nil, nil) != nil {
			return nil
		}

		var position float64
		var rebalanceColumn []db.IssueColumnPositionsRow
		top, err := q.GetIssueColumnTopPosition(ctx, db.GetIssueColumnTopPositionParams{WorkspaceID: wsID, StatusKey: "in_progress"})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("read in_progress column top for run start: %w", err)
		}
		if err == nil {
			var fits bool
			position, fits = Between(nil, &top)
			if !fits {
				rebalanceColumn, err = q.IssueColumnPositions(ctx, db.IssueColumnPositionsParams{WorkspaceID: wsID, StatusKey: "in_progress"})
				if err != nil {
					return fmt.Errorf("read in_progress column for run start rebalance: %w", err)
				}
			}
		}

		var lockedIssue db.Issue
		if rebalanceColumn != nil {
			ids := make([]uuid.UUID, 1, len(rebalanceColumn)+1)
			ids[0] = issueID
			for _, card := range rebalanceColumn {
				ids = append(ids, card.ID)
			}
			if _, err := q.LockIssueSet(ctx, db.LockIssueSetParams{WorkspaceID: wsID, Ids: ids}); err != nil {
				return fmt.Errorf("lock issues for run start: %w", err)
			}
			lockedIssue, err = q.GetIssue(ctx, db.GetIssueParams{WorkspaceID: wsID, ID: issueID})
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			if err != nil {
				return issueLookupError("read locked issue for run start", err)
			}
		} else {
			lockedIssue, err = q.LockIssueForWrite(ctx, db.LockIssueForWriteParams{WorkspaceID: wsID, ID: issueID})
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			if err != nil {
				return issueLookupError("lock issue for run start", err)
			}
		}
		if lockedIssue.StatusKey != "todo" {
			return nil
		}

		currentRun, err := q.GetRunInternal(ctx, db.GetRunInternalParams{WorkspaceID: wsID, ID: row.ID})
		if errors.Is(err, pgx.ErrNoRows) || err == nil && currentRun.Status != "running" {
			return nil
		}
		if err != nil {
			return fmt.Errorf("recheck run status for run start: %w", err)
		}

		if rebalanceColumn != nil {
			position, err = rebalanceIssueColumn(ctx, q, wsID, "in_progress", rebalanceColumn, lockedIssue.ID, 0)
			if err != nil {
				return err
			}
			rebalanced = true
		}

		now := s.now()
		updated, err := q.MoveIssue(ctx, db.MoveIssueParams{
			WorkspaceID:  wsID,
			ID:           lockedIssue.ID,
			StatusKey:    "in_progress",
			Position:     position,
			AssigneeType: lockedIssue.AssigneeType,
			AssigneeID:   lockedIssue.AssigneeID,
			UpdatedAt:    now,
		})
		if err != nil {
			return fmt.Errorf("move issue on run start: %w", err)
		}
		if err := RecordIssueActivities(ctx, q, actor, &lockedIssue, updated, IssueActivityContext{StatusReason: IssueActivityReasonRunStarted, RunID: &row.ID, SourceRunID: row.ID}); err != nil {
			return err
		}
		workspace, err := issueWorkspace(ctx, q, wsID)
		if err != nil {
			return err
		}
		detail, err := readIssueDetailWithAttachments(ctx, q, workspace.IssuePrefix, updated)
		if err != nil {
			return err
		}
		moved = &detail
		return nil
	})
	if err != nil {
		s.logRunStartAutoAdvanceError(ctx, wsID, issueID, row.ID, err)
		return
	}
	if moved != nil {
		s.publish(wsID, actor, EventIssueUpdated, *moved)
		s.publish(wsID, actor, EventActivityCreated, moved.ID)
		s.publishInboxHints(actor, inboxHints)
		if rebalanced {
			s.publish(wsID, actor, EventIssuePositionsChanged, "in_progress")
		}
	}
}

func (s *RunService) logRunStartAutoAdvanceError(ctx context.Context, wsID, issueID, runID uuid.UUID, err error) {
	logger := s.logger
	if logger == nil {
		logger = slog.Default()
	}
	logger.WarnContext(ctx, "auto-advance issue on run start", "workspace_id", wsID, "issue_id", issueID, "run_id", runID, "error", err)
}
