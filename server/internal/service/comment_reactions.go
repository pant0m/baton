package service

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

const maxReactionEmojiRunes = 16

type CommentReactionSummary struct {
	Emoji       string      `json:"emoji"`
	Count       int         `json:"count"`
	UserIDs     []uuid.UUID `json:"user_ids"`
	ReactedByMe bool        `json:"reacted_by_me"`
}

func validateReactionEmoji(raw string) (string, error) {
	if !utf8.ValidString(raw) || strings.ContainsFunc(raw, unicode.IsControl) {
		return "", ErrValidation{Field: "emoji", Message: "emoji must be 1 to 16 valid characters without control characters"}
	}
	emoji := strings.TrimSpace(raw)
	if emoji == "" || utf8.RuneCountInString(emoji) > maxReactionEmojiRunes {
		return "", ErrValidation{Field: "emoji", Message: "emoji must be 1 to 16 valid characters without control characters"}
	}
	return emoji, nil
}

func listCommentReactionSummaries(ctx context.Context, q *db.Queries, wsID uuid.UUID, ids []uuid.UUID) (map[uuid.UUID][]CommentReactionSummary, error) {
	out := make(map[uuid.UUID][]CommentReactionSummary, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	var viewerID uuid.UUID
	if actor, err := ActorFromContext(ctx); err == nil && actor.Type == ActorMember {
		viewerID = actor.ID
	}
	rows, err := q.ListCommentReactionsByComments(ctx, db.ListCommentReactionsByCommentsParams{
		WorkspaceID: wsID,
		CommentIds:  ids,
	})
	if err != nil {
		return nil, fmt.Errorf("list comment reactions: %w", err)
	}
	indexByCommentEmoji := make(map[uuid.UUID]map[string]int)
	for _, row := range rows {
		emojiMap := indexByCommentEmoji[row.CommentID]
		if emojiMap == nil {
			emojiMap = make(map[string]int)
			indexByCommentEmoji[row.CommentID] = emojiMap
		}
		idx, exists := emojiMap[row.Emoji]
		if !exists {
			idx = len(out[row.CommentID])
			emojiMap[row.Emoji] = idx
			out[row.CommentID] = append(out[row.CommentID], CommentReactionSummary{
				Emoji:   row.Emoji,
				UserIDs: []uuid.UUID{},
			})
		}
		entry := &out[row.CommentID][idx]
		if !slices.Contains(entry.UserIDs, row.UserID) {
			entry.UserIDs = append(entry.UserIDs, row.UserID)
			entry.Count = len(entry.UserIDs)
			if viewerID != uuid.Nil && row.UserID == viewerID {
				entry.ReactedByMe = true
			}
		}
	}
	return out, nil
}

func (s *CommentService) Resolve(ctx context.Context, wsID uuid.UUID, ref string, id uuid.UUID, actor Actor, resolved bool) (Comment, error) {
	if err := DenyChatRunPrincipal(ctx); err != nil {
		return Comment{}, err
	}
	if actor.Type == "" || actor.ID == uuid.Nil {
		return Comment{}, errMissingActor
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
			if actor.Type != ActorAgent || actor.ID != principal.AgentID {
				return RunForbidden("run token can only react to comments as its own agent")
			}
			if !principal.IsChiefOfStaff && issue.ID != principal.IssueID {
				return runOtherIssueForbidden(ctx, q, ws, principal, issue, "react to comments on")
			}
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
		if row.RootID.Valid {
			return ErrValidation{Field: "id", Message: "only top-level comments can be resolved"}
		}
		now := s.now()
		if resolved != row.ResolvedAt.Valid {
			row, err = q.SetCommentResolved(ctx, db.SetCommentResolvedParams{
				WorkspaceID: wsID,
				ID:          id,
				ResolvedAt:  pgconv.TimestamptzIf(now, resolved),
				ResolvedBy:  pgconv.UUIDIf(actor.ID, resolved),
				UpdatedAt:   now,
			})
			if err != nil {
				return fmt.Errorf("resolve comment: %w", err)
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
		reactionsByComment, err := listCommentReactionSummaries(ctx, q, wsID, []uuid.UUID{id})
		if err != nil {
			return err
		}
		out.Reactions = reactionsByComment[id]
		if out.Reactions == nil {
			out.Reactions = []CommentReactionSummary{}
		}
		return nil
	})
	if err == nil && changed {
		s.publish(wsID, actor, EventCommentUpdated, out)
	}
	if err == nil {
		projected := []Comment{out}
		if projErr := projectCommentsForViewer(ctx, s.queries, wsID, projected); projErr != nil {
			return Comment{}, projErr
		}
		out = projected[0]
	}
	return out, err
}

func (s *CommentService) ToggleReaction(ctx context.Context, wsID uuid.UUID, ref string, commentID, userID uuid.UUID, rawEmoji string) ([]CommentReactionSummary, error) {
	emoji, err := validateReactionEmoji(rawEmoji)
	if err != nil {
		return nil, err
	}
	if userID == uuid.Nil {
		return nil, errMissingActor
	}
	var out []CommentReactionSummary
	var issueID uuid.UUID
	viewerCtx := WithMemberActor(ctx, userID)
	err = pgx.BeginFunc(viewerCtx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		ws, err := issueWorkspace(viewerCtx, q, wsID)
		if err != nil {
			return err
		}
		issue, err := LoadIssue(viewerCtx, q, ws, ref)
		if err != nil {
			return err
		}
		issueID = issue.ID
		row, err := lockComment(viewerCtx, q, wsID, commentID)
		if err != nil {
			return err
		}
		if row.IssueID != issue.ID {
			return ErrCommentNotFound
		}
		if row.DeletedAt.Valid {
			return ErrCommentDeleted
		}
		deleted, err := q.DeleteCommentReaction(viewerCtx, db.DeleteCommentReactionParams{
			WorkspaceID: wsID,
			CommentID:   commentID,
			UserID:      userID,
			Emoji:       emoji,
		})
		if err != nil {
			return fmt.Errorf("delete comment reaction: %w", err)
		}
		if deleted == 0 {
			if err := q.InsertCommentReaction(viewerCtx, db.InsertCommentReactionParams{
				WorkspaceID: wsID,
				IssueID:     issue.ID,
				CommentID:   commentID,
				UserID:      userID,
				Emoji:       emoji,
				CreatedAt:   s.now(),
			}); err != nil {
				return fmt.Errorf("insert comment reaction: %w", err)
			}
		}
		byComment, err := listCommentReactionSummaries(viewerCtx, q, wsID, []uuid.UUID{commentID})
		if err != nil {
			return err
		}
		out = byComment[commentID]
		if out == nil {
			out = []CommentReactionSummary{}
		}
		return nil
	})
	if err == nil {
		s.publish(wsID, Actor{Type: ActorMember, ID: userID}, EventCommentReactionChanged, CommentReactionChanged{
			IssueID:   issueID,
			CommentID: commentID,
		})
	}
	return out, err
}

func (s *CommentService) RemoveReaction(ctx context.Context, wsID uuid.UUID, ref string, commentID, userID uuid.UUID, rawEmoji string) ([]CommentReactionSummary, error) {
	emoji, err := validateReactionEmoji(rawEmoji)
	if err != nil {
		return nil, err
	}
	if userID == uuid.Nil {
		return nil, errMissingActor
	}
	var out []CommentReactionSummary
	var issueID uuid.UUID
	var deleted int64
	viewerCtx := WithMemberActor(ctx, userID)
	err = pgx.BeginFunc(viewerCtx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		ws, err := issueWorkspace(viewerCtx, q, wsID)
		if err != nil {
			return err
		}
		issue, err := LoadIssue(viewerCtx, q, ws, ref)
		if err != nil {
			return err
		}
		issueID = issue.ID
		row, err := lockComment(viewerCtx, q, wsID, commentID)
		if err != nil {
			return err
		}
		if row.IssueID != issue.ID {
			return ErrCommentNotFound
		}
		if row.DeletedAt.Valid {
			return ErrCommentDeleted
		}
		deleted, err = q.DeleteCommentReaction(viewerCtx, db.DeleteCommentReactionParams{
			WorkspaceID: wsID,
			CommentID:   commentID,
			UserID:      userID,
			Emoji:       emoji,
		})
		if err != nil {
			return fmt.Errorf("remove comment reaction: %w", err)
		}
		byComment, err := listCommentReactionSummaries(viewerCtx, q, wsID, []uuid.UUID{commentID})
		if err != nil {
			return err
		}
		out = byComment[commentID]
		if out == nil {
			out = []CommentReactionSummary{}
		}
		return nil
	})
	if err == nil && deleted > 0 {
		s.publish(wsID, Actor{Type: ActorMember, ID: userID}, EventCommentReactionChanged, CommentReactionChanged{
			IssueID:   issueID,
			CommentID: commentID,
		})
	}
	return out, err
}
