package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

const (
	maxCheckpointBodyBytes  = 64 * 1024
	maxContinuationHops     = 10
	checkpointCommentPrefix = "[Checkpoint] "
)

type CreateIssueCheckpointInput struct {
	Body         string `json:"body"`
	Continue     *bool  `json:"continue"`
	FreshSession *bool  `json:"fresh_session"`
}

type IssueCheckpointResult struct {
	CommentID    uuid.UUID `json:"comment_id"`
	RunID        uuid.UUID `json:"run_id"`
	Continue     bool      `json:"continue"`
	FreshSession bool      `json:"fresh_session"`
	NextHop      int       `json:"next_hop"`
}

func (s *IssueService) CreateCheckpoint(ctx context.Context, wsID uuid.UUID, ref string, in CreateIssueCheckpointInput) (IssueCheckpointResult, error) {
	if s.Runs == nil {
		return IssueCheckpointResult{}, errors.New("run service unavailable")
	}
	return s.Runs.CreateCheckpoint(ctx, wsID, ref, in)
}

func (s *RunService) CreateCheckpoint(ctx context.Context, wsID uuid.UUID, ref string, in CreateIssueCheckpointInput) (IssueCheckpointResult, error) {
	principal, ok := RunPrincipalFrom(ctx)
	if !ok {
		return IssueCheckpointResult{}, RunForbidden("checkpoints require an active issue run token")
	}
	if principal.WorkspaceID != wsID {
		return IssueCheckpointResult{}, runWorkspaceForbidden(principal.WorkspaceID)
	}
	if principal.Scope != "issue" || principal.AgentID == uuid.Nil {
		return IssueCheckpointResult{}, RunForbidden("checkpoints require an issue-scoped run token; chat runs cannot create issue checkpoints")
	}
	trimmedBody := strings.TrimSpace(strings.ReplaceAll(in.Body, "\x00", ""))
	if trimmedBody == "" || !utf8.ValidString(trimmedBody) || len(trimmedBody) > maxCheckpointBodyBytes {
		return IssueCheckpointResult{}, ErrValidation{Field: "body", Message: "body must be 1 to 65536 bytes of valid UTF-8 text"}
	}
	if utf8.RuneCountInString(checkpointCommentPrefix+trimmedBody) > CommentBodyMaxChars {
		return IssueCheckpointResult{}, ErrValidation{Field: "body", Message: fmt.Sprintf("body must fit in a comment of at most %d characters", CommentBodyMaxChars)}
	}
	continueRun := true
	if in.Continue != nil {
		continueRun = *in.Continue
	}
	freshSession := true
	if in.FreshSession != nil {
		freshSession = *in.FreshSession
	}

	actor := Actor{Type: ActorAgent, ID: principal.AgentID}
	var out IssueCheckpointResult
	var commentView Comment

	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		ws, err := issueWorkspace(ctx, q, wsID)
		if err != nil {
			return err
		}
		initial, err := LoadIssue(ctx, q, ws, ref)
		if err != nil {
			return err
		}
		if initial.ID != principal.IssueID {
			return runOtherIssueForbidden(ctx, q, ws, principal, initial, "create a checkpoint on")
		}

		// Rank 5: issues
		issue, err := q.LockIssueForWrite(ctx, db.LockIssueForWriteParams{WorkspaceID: wsID, ID: initial.ID})
		if err != nil {
			return issueLookupError("lock issue for checkpoint", err)
		}
		if issue.ID != principal.IssueID {
			return runOtherIssueForbidden(ctx, q, ws, principal, issue, "create a checkpoint on")
		}

		sourcePreview, err := q.GetRunInternal(ctx, db.GetRunInternalParams{WorkspaceID: wsID, ID: principal.RunID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrRunTokenRevoked
		}
		if err != nil {
			return fmt.Errorf("read run for checkpoint: %w", err)
		}

		now := s.now()
		commentBody := checkpointCommentPrefix + trimmedBody
		mentions, mentionsPayload, err := parseCommentMentions(commentBody)
		if err != nil {
			return err
		}

		// CreateComment updates issues (rank 5, already held) and inserts comments.
		commentRow, err := q.CreateComment(ctx, db.CreateCommentParams{
			WorkspaceID:   wsID,
			IssueID:       issue.ID,
			AuthorType:    ActorAgent,
			AuthorID:      principal.AgentID,
			Body:          commentBody,
			IsNote:        false,
			Mentions:      mentionsPayload,
			AuthorSquadID: sourcePreview.SquadID,
			AuthorIsGuest: sourcePreview.IsGuest,
			CreatedAt:     now,
			SourceRunID:   pgconv.UUID(principal.RunID),
		})
		if err != nil {
			return fmt.Errorf("create checkpoint comment: %w", err)
		}
		commentView = Comment{Comment: commentRow, Mentions: mentions, Reactions: []CommentReactionSummary{}}

		// Rank 13: runs
		lockedRuns, err := q.LockRunsByID(ctx, db.LockRunsByIDParams{
			WorkspaceID: wsID,
			Ids:         []uuid.UUID{principal.RunID},
		})
		if err != nil {
			return fmt.Errorf("lock source run for checkpoint: %w", err)
		}
		var sourceRun db.Run
		if len(lockedRuns) > 0 {
			sourceRun = lockedRuns[0]
		}
		if err := fenceLockedRunWrite(ctx, q, sourceRun, s.now); err != nil {
			return err
		}
		if err := q.MarkRunDelivery(ctx, db.MarkRunDeliveryParams{
			WorkspaceID: wsID,
			IssueID:     pgconv.UUID(issue.ID),
			ID:          principal.RunID,
			ReceivedAt:  pgconv.Timestamptz(now),
		}); err != nil {
			return fmt.Errorf("mark checkpoint run delivery: %w", err)
		}

		if continueRun {
			if sourceRun.ContinuationHop >= maxContinuationHops {
				return ErrValidation{Field: "continue", Message: "maximum automatic continuation hops (10) reached"}
			}
			sourceRun, err = q.SetRunContinuation(ctx, db.SetRunContinuationParams{
				WorkspaceID:              wsID,
				ID:                       sourceRun.ID,
				ContinuationSummary:      trimmedBody,
				ContinuationFreshSession: freshSession,
				UpdatedAt:                now,
			})
			if err != nil {
				return fmt.Errorf("set run continuation: %w", err)
			}
		} else if sourceRun.ContinuationSummary != "" || sourceRun.ContinuationFreshSession {
			sourceRun, err = q.SetRunContinuation(ctx, db.SetRunContinuationParams{
				WorkspaceID:              wsID,
				ID:                       sourceRun.ID,
				ContinuationSummary:      "",
				ContinuationFreshSession: false,
				UpdatedAt:                now,
			})
			if err != nil {
				return fmt.Errorf("clear run continuation: %w", err)
			}
		}

		out = IssueCheckpointResult{
			CommentID:    commentRow.ID,
			RunID:        sourceRun.ID,
			Continue:     continueRun,
			FreshSession: freshSession,
			NextHop:      int(sourceRun.ContinuationHop) + 1,
		}
		return nil
	})
	if err != nil {
		return IssueCheckpointResult{}, err
	}
	s.publish(wsID, actor, EventCommentCreated, commentView)
	return out, nil
}
