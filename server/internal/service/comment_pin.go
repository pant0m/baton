package service

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

// MaxPinnedCommentsPerIssue keeps the pinned area short enough to read before the timeline.
const MaxPinnedCommentsPerIssue = 3

var ErrPinnedCommentLimit = fmt.Errorf("an issue can have at most %d pinned comments", MaxPinnedCommentsPerIssue)

// Pin pins or unpins a comment. Repeating either request changes nothing, so a re-pin keeps the
// first pinner and time. The issue row lock serializes pins on one issue so the limit holds.
func (s *CommentService) Pin(ctx context.Context, wsID uuid.UUID, ref string, id uuid.UUID, actor Actor, pinned bool) (Comment, error) {
	if err := DenyChatRunPrincipal(ctx); err != nil {
		return Comment{}, err
	}
	if actor.Type == "" || actor.ID == uuid.Nil {
		return Comment{}, errMissingActor
	}
	if actor.Type != ActorMember && actor.Type != ActorAgent {
		return Comment{}, ErrCommentForbidden
	}
	var out Comment
	var changed bool
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		ws, err := issueWorkspace(ctx, q, wsID)
		if err != nil {
			return err
		}
		issue, err := LoadIssue(ctx, q, ws, ref)
		if err != nil {
			return err
		}
		if principal, fromRun := RunPrincipalFrom(ctx); fromRun {
			if wsID != principal.WorkspaceID {
				return runWorkspaceForbidden(principal.WorkspaceID)
			}
			if actor.Type != ActorAgent || actor.ID != principal.AgentID || principal.IsGuest {
				return RunForbidden("guest or mismatched run token cannot pin or unpin comments")
			}
			if !principal.IsChiefOfStaff && issue.ID != principal.IssueID {
				return runOtherIssueForbidden(ctx, q, ws, principal, issue, "pin comments on")
			}
		} else if actor.Type != ActorMember {
			return ErrCommentForbidden
		}
		if _, err := q.LockIssueForWrite(ctx, db.LockIssueForWriteParams{WorkspaceID: wsID, ID: issue.ID}); err != nil {
			return issueLookupError("lock issue to pin comment", err)
		}
		row, err := lockComment(ctx, q, wsID, id)
		if err != nil {
			return err
		}
		if row.IssueID != issue.ID {
			return ErrCommentNotFound
		}
		if row.DeletedAt.Valid {
			return ErrCommentDeleted
		}
		if pinned != row.PinnedAt.Valid {
			if pinned {
				count, err := q.CountIssuePinnedComments(ctx, db.CountIssuePinnedCommentsParams{WorkspaceID: wsID, IssueID: issue.ID})
				if err != nil {
					return fmt.Errorf("count pinned comments: %w", err)
				}
				if count >= MaxPinnedCommentsPerIssue {
					return ErrPinnedCommentLimit
				}
			}
			row, err = q.SetCommentPinned(ctx, db.SetCommentPinnedParams{
				WorkspaceID:  wsID,
				ID:           id,
				PinnedAt:     pgconv.TimestamptzIf(s.now(), pinned),
				PinnedByType: pgtype.Text{String: actor.Type, Valid: pinned},
				PinnedByID:   pgconv.UUIDIf(actor.ID, pinned),
			})
			if err != nil {
				return fmt.Errorf("pin comment: %w", err)
			}
			changed = true
		}
		out, err = commentWithMentions(row)
		if err != nil {
			return err
		}
		out.Attachments, err = listCommentAttachments(ctx, q, wsID, []uuid.UUID{id})
		if err != nil {
			return err
		}
		reactions, err := listCommentReactionSummaries(ctx, q, wsID, []uuid.UUID{id})
		if err != nil {
			return err
		}
		out.Reactions = reactions[id]
		if out.Reactions == nil {
			out.Reactions = []CommentReactionSummary{}
		}
		return nil
	})
	if err != nil {
		return Comment{}, err
	}
	if changed {
		s.publish(wsID, actor, EventCommentUpdated, out)
	}
	projected := []Comment{out}
	if err := projectCommentsForViewer(ctx, s.queries, wsID, projected); err != nil {
		return Comment{}, err
	}
	return projected[0], nil
}
