package service

import (
	"context"
	"fmt"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	db "baton/server/pkg/db/generated"
)

type IssueReactionSummary struct {
	Emoji       string  `json:"emoji"`
	Count       int     `json:"count"`
	Actors      []Actor `json:"actors"`
	ReactedByMe bool    `json:"reacted_by_me"`
}

func PersonalizeIssueReactions(reactions []IssueReactionSummary, userID uuid.UUID) []IssueReactionSummary {
	if len(reactions) == 0 {
		return []IssueReactionSummary{}
	}
	out := make([]IssueReactionSummary, len(reactions))
	for i, reaction := range reactions {
		cloned := reaction
		cloned.Actors = slices.Clone(reaction.Actors)
		if cloned.Actors == nil {
			cloned.Actors = []Actor{}
		}
		cloned.ReactedByMe = userID != uuid.Nil && slices.Contains(cloned.Actors, Actor{Type: ActorMember, ID: userID})
		out[i] = cloned
	}
	return out
}

func listIssueReactionSummaries(ctx context.Context, q *db.Queries, wsID uuid.UUID, ids []uuid.UUID) (map[uuid.UUID][]IssueReactionSummary, error) {
	out := make(map[uuid.UUID][]IssueReactionSummary, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	viewer, viewerErr := ActorFromContext(ctx)
	rows, err := q.ListIssueReactionsByIssues(ctx, db.ListIssueReactionsByIssuesParams{
		WorkspaceID: wsID,
		IssueIds:    ids,
	})
	if err != nil {
		return nil, fmt.Errorf("list issue reactions: %w", err)
	}
	indexByIssueEmoji := make(map[uuid.UUID]map[string]int)
	for _, row := range rows {
		emojiMap := indexByIssueEmoji[row.IssueID]
		if emojiMap == nil {
			emojiMap = make(map[string]int)
			indexByIssueEmoji[row.IssueID] = emojiMap
		}
		idx, exists := emojiMap[row.Emoji]
		if !exists {
			idx = len(out[row.IssueID])
			emojiMap[row.Emoji] = idx
			out[row.IssueID] = append(out[row.IssueID], IssueReactionSummary{
				Emoji:  row.Emoji,
				Actors: []Actor{},
			})
		}
		entry := &out[row.IssueID][idx]
		actor := Actor{Type: row.ActorType, ID: row.ActorID}
		if !slices.Contains(entry.Actors, actor) {
			entry.Actors = append(entry.Actors, actor)
			entry.Count = len(entry.Actors)
			if viewerErr == nil && actor == viewer {
				entry.ReactedByMe = true
			}
		}
	}
	return out, nil
}

func (s *IssueService) ToggleReaction(ctx context.Context, wsID uuid.UUID, ref, rawEmoji string) ([]IssueReactionSummary, error) {
	return s.mutateReaction(ctx, wsID, ref, rawEmoji, true)
}

func (s *IssueService) RemoveReaction(ctx context.Context, wsID uuid.UUID, ref, rawEmoji string) ([]IssueReactionSummary, error) {
	return s.mutateReaction(ctx, wsID, ref, rawEmoji, false)
}

func (s *IssueService) mutateReaction(ctx context.Context, wsID uuid.UUID, ref, rawEmoji string, toggle bool) ([]IssueReactionSummary, error) {
	if err := DenyChatRunPrincipal(ctx); err != nil {
		return nil, err
	}
	emoji, err := validateReactionEmoji(rawEmoji)
	if err != nil {
		return nil, err
	}
	actor, err := ActorFromContext(ctx)
	if err != nil {
		return nil, err
	}
	if actor.Type != ActorMember && actor.Type != ActorAgent {
		return nil, ErrRunForbidden
	}

	var updated Issue
	var changed bool
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		workspace, err := issueWorkspace(ctx, q, wsID)
		if err != nil {
			return err
		}
		issue, err := LoadIssue(ctx, q, workspace, ref)
		if err != nil {
			return err
		}
		principal, fromRun := RunPrincipalFrom(ctx)
		if fromRun {
			if wsID != principal.WorkspaceID {
				return runWorkspaceForbidden(principal.WorkspaceID)
			}
			if principal.IssueCreation || actor.Type != ActorAgent || actor.ID != principal.AgentID {
				return RunForbidden("delegated issue-creation or mismatched run token cannot react to issues")
			}
			if !principal.IsChiefOfStaff && (principal.Scope != "issue" || issue.ID != principal.IssueID) {
				return runOtherIssueForbidden(ctx, q, workspace, principal, issue, "react to")
			}
		} else {
			if actor.Type != ActorMember {
				return ErrRunForbidden
			}
			ok, err := isIssueMember(ctx, q, wsID, actor.ID)
			if err != nil {
				return err
			}
			if !ok {
				return ErrNotMember
			}
		}
		locked, err := q.LockIssueForWrite(ctx, db.LockIssueForWriteParams{WorkspaceID: wsID, ID: issue.ID})
		if err != nil {
			return issueLookupError("lock issue for reaction", err)
		}
		if fromRun {
			if err := fenceRunWrite(ctx, q, wsID, s.now); err != nil {
				return err
			}
		}
		deleted, err := q.DeleteIssueReaction(ctx, db.DeleteIssueReactionParams{
			WorkspaceID: wsID,
			IssueID:     locked.ID,
			ActorType:   actor.Type,
			ActorID:     actor.ID,
			Emoji:       emoji,
		})
		if err != nil {
			return fmt.Errorf("delete issue reaction: %w", err)
		}
		if deleted > 0 {
			changed = true
		} else if toggle {
			if err := q.InsertIssueReaction(ctx, db.InsertIssueReactionParams{
				WorkspaceID: wsID,
				IssueID:     locked.ID,
				ActorType:   actor.Type,
				ActorID:     actor.ID,
				Emoji:       emoji,
				CreatedAt:   s.now(),
			}); err != nil {
				return fmt.Errorf("insert issue reaction: %w", err)
			}
			changed = true
		}
		updated, err = readIssueDetailWithAttachments(ctx, q, workspace.IssuePrefix, locked)
		return err
	})
	if err != nil {
		return nil, err
	}
	if changed {
		s.publishNoWebhook(wsID, actor, EventIssueUpdated, updated)
	}
	if updated.Reactions == nil {
		return []IssueReactionSummary{}, nil
	}
	return updated.Reactions, nil
}
