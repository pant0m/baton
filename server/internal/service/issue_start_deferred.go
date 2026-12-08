package service

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	db "baton/server/pkg/db/generated"
)

func setIssueStartDeferred(ctx context.Context, q *db.Queries, issue *db.Issue, deferred bool) error {
	if err := q.SetIssueStartDeferred(ctx, db.SetIssueStartDeferredParams{WorkspaceID: issue.WorkspaceID, ID: issue.ID, Deferred: deferred}); err != nil {
		return fmt.Errorf("set issue start deferral: %w", err)
	}
	issue.StartDeferred = deferred
	if deferred {
		issue.DependencyStartHeld = false
	}
	return nil
}

func (s *IssueService) StartDeferred(ctx context.Context, wsID uuid.UUID, ref string) (Issue, error) {
	actor, err := ActorFromContext(ctx)
	if err != nil {
		return Issue{}, err
	}
	if actor.Type != ActorMember {
		return Issue{}, ErrRunForbidden
	}
	var result Issue
	var queued []db.Run
	var started bool
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if err := lockIssueWorkspaceShare(ctx, q, wsID); err != nil {
			return err
		}
		ws, err := issueWorkspace(ctx, q, wsID)
		if err != nil {
			return err
		}
		row, err := LoadIssue(ctx, q, ws, ref)
		if err != nil {
			return err
		}
		row, err = q.LockIssueForWrite(ctx, db.LockIssueForWriteParams{WorkspaceID: wsID, ID: row.ID})
		if err != nil {
			return issueLookupError("lock issue for deferred start", err)
		}
		if row.StartDeferred {
			workflowID, err := applicableIssueWorkflowID(ctx, q, wsID, row.ProjectID, row.IssueTypeKey)
			if err != nil {
				return err
			}
			steps, err := issueWorkflowSteps(ctx, q, wsID, workflowID)
			if err != nil {
				return err
			}
			step, ok := findIssueStep(steps, row.StatusKey)
			if !ok || row.StatusKey == "backlog" || step.Category == "done" || step.Category == "closed" {
				return ErrValidation{Field: "status_key", Message: "issue status does not allow a start"}
			}
			rounds, err := q.ListIssueReviews(ctx, db.ListIssueReviewsParams{WorkspaceID: wsID, IssueID: row.ID})
			if err != nil {
				return fmt.Errorf("read reviews before deferred start: %w", err)
			}
			if step.RequiresReview {
				return ErrReviewRequired
			}
			if err := checkReviewPosition(steps, step, workflowID, rounds); err != nil {
				return err
			}
			before := row
			trigger, err := resolveIssueRunTrigger(ctx, q, actor, &before, &row, step, issueTriggerOptions{startDeferred: true}, s.now)
			if err != nil {
				return err
			}
			if len(trigger.enqueues) == 0 {
				return ErrValidation{Field: "assignee", Message: "an active agent or squad is required to start"}
			}
			if err := setIssueStartDeferred(ctx, q, &row, false); err != nil {
				return err
			}
			now := s.now()
			for i := range trigger.enqueues {
				trigger.enqueues[i].CreatedAt = now
			}
			queued, err = trigger.persist(ctx, q, &row)
			if err != nil {
				return err
			}
			started = true
		}
		result, err = readIssueDetailWithAttachments(ctx, q, ws.IssuePrefix, row)
		return err
	})
	if err == nil && started {
		s.publish(wsID, actor, EventIssueUpdated, result)
		for _, run := range queued {
			s.Runs.publishQueued(actor, run)
		}
	}
	return result, err
}
