package service

import (
	"context"
	"fmt"
	"time"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

func mergeCommentWakeups(ctx context.Context, q *db.Queries, out *CreateCommentResult, effects *commentRoutingEffects, now time.Time) error {
	comment := out.Comment
	if comment.AuthorType != ActorMember || comment.IsNote || len(out.TriggeredRuns) == 0 {
		return nil
	}
	wsID := comment.WorkspaceID
	rules, err := q.ListLocalMemberCommentWakeups(ctx, db.ListLocalMemberCommentWakeupsParams{
		WorkspaceID: wsID, IssueID: pgconv.UUID(comment.IssueID), MemberID: pgconv.UUID(comment.AuthorID), Now: now,
	})
	if err != nil {
		return fmt.Errorf("list wakeups for routed comment: %w", err)
	}
	for _, rule := range rules {
		for i, run := range out.TriggeredRuns {
			if run.AgentID != rule.AgentID {
				continue
			}
			dispatch, err := wakeupDispatchBody(ctx, q, rule, now, false)
			if isWakeupUnavailable(err) {
				break
			}
			if err != nil {
				return err
			}
			if dispatch.reason != "condition_met" || dispatch.eventID.Bytes != comment.ID {
				break
			}
			original := out.RunInputs[i]
			mentions, payload, err := parseCommentMentions(dispatch.body)
			if err != nil {
				return err
			}
			note, err := q.CreateComment(ctx, db.CreateCommentParams{
				WorkspaceID: wsID, IssueID: comment.IssueID, AuthorType: rule.CreatedByType, AuthorID: rule.CreatedByID,
				RootID: original.RootID, ReplyToID: pgconv.UUID(comment.ID), Body: dispatch.body, IsNote: true, Mentions: payload, CreatedAt: now,
			})
			if err != nil {
				return fmt.Errorf("record wakeup instruction for comment run: %w", err)
			}
			input, err := q.InsertRunInput(ctx, db.InsertRunInputParams{
				WorkspaceID: wsID, RunID: run.ID, Kind: original.Kind, RootID: original.RootID, SourceCommentID: pgconv.UUID(note.ID),
				SquadID: original.SquadID, SquadRole: original.SquadRole, IsGuest: original.IsGuest,
				AuthorType: rule.CreatedByType, AuthorID: rule.CreatedByID, Body: dispatch.body, Status: "pending",
				CreatedAt: original.CreatedAt.Add(time.Duration(len(effects.wakeups)+1) * time.Microsecond),
			})
			if err != nil {
				return fmt.Errorf("append wakeup to comment run: %w", err)
			}
			if _, err := markWakeupFired(ctx, q, rule, run.ID, dispatch, now); err != nil {
				return err
			}
			effects.inputs = append(effects.inputs, routedRunInput{run, input})
			effects.wakeups = append(effects.wakeups, rule.ID)
			effects.wakeupComments = append(effects.wakeupComments, Comment{Comment: note, Mentions: mentions, Reactions: []CommentReactionSummary{}})
			break
		}
	}
	return nil
}
