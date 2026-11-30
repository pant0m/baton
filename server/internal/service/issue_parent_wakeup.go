package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
	"baton/server/pkg/protocol"
)

type joinedChildrenTriggerContext struct {
	JoinedChildren []protocol.JoinedChildSnapshot `json:"joined_children"`
}

func (s *RunService) checkJoinedParentWakeup(ctx context.Context, wsID uuid.UUID, actor Actor, child Issue) {
	if s == nil || !child.ParentID.Valid {
		return
	}
	category, err := s.queries.GetIssueStatusCategory(ctx, db.GetIssueStatusCategoryParams{
		WorkspaceID: wsID,
		Key:         child.StatusKey,
	})
	if err != nil {
		s.logParentWakeupError(ctx, wsID, child.ParentID.Bytes, err)
		return
	}
	if category != "done" && category != "closed" {
		return
	}
	if err := s.enqueueJoinedParentWakeup(ctx, wsID, child.ParentID.Bytes, actor); err != nil {
		s.logParentWakeupError(ctx, wsID, child.ParentID.Bytes, err)
	}
}

func (s *RunService) enqueueJoinedParentWakeup(ctx context.Context, wsID, parentID uuid.UUID, actor Actor) error {
	var queued db.Run
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if err := lockIssueWorkspace(ctx, q, wsID); err != nil {
			return err
		}
		parent, err := q.LockIssueForWrite(ctx, db.LockIssueForWriteParams{WorkspaceID: wsID, ID: parentID})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("lock parent issue: %w", err)
		}
		parentCat, err := q.GetIssueStatusCategory(ctx, db.GetIssueStatusCategoryParams{
			WorkspaceID: wsID,
			Key:         parent.StatusKey,
		})
		if err != nil {
			return fmt.Errorf("read parent status category: %w", err)
		}
		if parentCat == "done" || parentCat == "closed" {
			return nil
		}
		if !parent.AssigneeID.Valid || (parent.AssigneeType.String != ActorAgent && parent.AssigneeType.String != ActorSquad) {
			return nil
		}
		children, err := q.ListIssueChildrenWithStatusCategory(ctx, db.ListIssueChildrenWithStatusCategoryParams{
			WorkspaceID: wsID,
			ParentID:    pgconv.UUID(parent.ID),
		})
		if err != nil {
			return fmt.Errorf("list parent children: %w", err)
		}
		if len(children) == 0 {
			return nil
		}
		hasDone := false
		for _, c := range children {
			if c.Category == "done" {
				hasDone = true
			} else if c.Category != "closed" {
				return nil
			}
		}
		if !hasDone {
			return nil
		}

		// Lock target squad/agent before locking runs to preserve canonical lock order.
		var targetAgentID uuid.UUID
		var squadID pgtype.UUID
		switch parent.AssigneeType.String {
		case ActorAgent:
			targetAgentID = parent.AssigneeID.Bytes
		case ActorSquad:
			squads, err := q.LockActiveSquadsForUse(ctx, db.LockActiveSquadsForUseParams{
				WorkspaceID: wsID,
				Ids:         []uuid.UUID{parent.AssigneeID.Bytes},
			})
			if err != nil {
				return fmt.Errorf("lock parent squad: %w", err)
			}
			if len(squads) == 0 {
				return nil
			}
			squadID = parent.AssigneeID
			targetAgentID = squads[0].LeaderAgentID
		}
		agent, err := q.LockAgentForRun(ctx, db.LockAgentForRunParams{WorkspaceID: wsID, ID: targetAgentID})
		if errors.Is(err, pgx.ErrNoRows) || agent.ArchivedAt.Valid {
			return nil
		}
		if err != nil {
			return fmt.Errorf("lock parent target agent: %w", err)
		}

		unfinished, err := q.LockUnfinishedIssueRuns(ctx, db.LockUnfinishedIssueRunsParams{
			WorkspaceID: wsID,
			IssueID:     pgconv.UUID(parent.ID),
		})
		if err != nil {
			return fmt.Errorf("lock unfinished parent runs: %w", err)
		}
		for _, r := range unfinished {
			if r.TriggerKind == "children_completed" {
				return nil
			}
		}

		workspace, err := issueWorkspace(ctx, q, wsID)
		if err != nil {
			return err
		}
		snapshots := make([]protocol.JoinedChildSnapshot, 0, len(children))
		for _, c := range children {
			snapshots = append(snapshots, protocol.JoinedChildSnapshot{
				ID:         c.ID,
				Identifier: FormatIssueIdentifier(workspace.IssuePrefix, c.Number),
				Title:      c.Title,
				StatusKey:  c.StatusKey,
				Category:   c.Category,
			})
		}
		payload, err := json.Marshal(joinedChildrenTriggerContext{JoinedChildren: snapshots})
		if err != nil {
			return fmt.Errorf("encode joined children context: %w", err)
		}
		if actor.ID == uuid.Nil {
			actor = Actor{Type: parent.CreatorType, ID: parent.CreatorID}
		}
		queued, err = enqueueRun(ctx, q, db.EnqueueRunParams{
			WorkspaceID:     wsID,
			IssueID:         pgconv.UUID(parent.ID),
			AgentID:         agent.ID,
			SquadID:         squadID,
			RuntimeID:       agent.RuntimeID,
			TriggerKind:     "children_completed",
			TriggerContext:  payload,
			TriggeredByType: actor.Type,
			TriggeredByID:   actor.ID,
			RunMode:         "rpc",
			Attempt:         1,
			CreatedAt:       s.now(),
		})
		return err
	})
	if err != nil {
		return err
	}
	if queued.ID != uuid.Nil {
		s.publishQueued(actor, queued)
	}
	return nil
}

func (s *RunService) logParentWakeupError(ctx context.Context, wsID, parentID uuid.UUID, err error) {
	logger := s.logger
	if logger == nil {
		logger = slog.Default()
	}
	logger.WarnContext(ctx, "check joined parent wakeup", "workspace_id", wsID, "parent_id", parentID, "error", err)
}
