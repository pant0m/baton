package service

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	db "baton/server/pkg/db/generated"
)

const MaxChatPinnedAgents = 8

var ErrChatPinnedAgentLimit = errors.New("at most 8 chat agents can be pinned")

func (s *ChatService) ListPinnedAgents(ctx context.Context, wsID, userID uuid.UUID) ([]db.ChatPinnedAgent, error) {
	if _, err := s.queries.GetMember(ctx, db.GetMemberParams{WorkspaceID: wsID, UserID: userID}); errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotMember
	} else if err != nil {
		return nil, fmt.Errorf("check pinned agent member: %w", err)
	}
	rows, err := s.queries.ListChatPinnedAgents(ctx, db.ListChatPinnedAgentsParams{WorkspaceID: wsID, UserID: userID})
	if err != nil {
		return nil, fmt.Errorf("list pinned chat agents: %w", err)
	}
	return rows, nil
}

func (s *ChatService) PinAgent(ctx context.Context, wsID, userID, agentID uuid.UUID) (db.ChatPinnedAgent, bool, error) {
	var pin db.ChatPinnedAgent
	var created bool
	err := s.withPinnedAgentWrite(ctx, wsID, userID, func(q *db.Queries) error {
		target, err := q.LockChatPinAgentTarget(ctx, db.LockChatPinAgentTargetParams{WorkspaceID: wsID, AgentID: agentID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrAgentNotFound
		}
		if err != nil {
			return fmt.Errorf("lock pinned chat agent target: %w", err)
		}
		if target.ArchivedAt.Valid {
			return ErrAgentNotFound
		}
		agent := db.Agent{WorkspaceID: wsID, ID: target.ID, Visibility: target.Visibility, CreatedBy: target.CreatedBy}
		if err := requireAgentAccess(ctx, q, agent, userID, ErrAgentNotFound); err != nil {
			return err
		}
		existing, err := q.GetChatPinnedAgent(ctx, db.GetChatPinnedAgentParams{
			WorkspaceID: wsID, UserID: userID, AgentID: agentID,
		})
		if err == nil {
			pin = existing
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("load existing pinned chat agent: %w", err)
		}
		state, err := q.GetChatPinnedAgentWriteState(ctx, db.GetChatPinnedAgentWriteStateParams{
			WorkspaceID: wsID, UserID: userID,
		})
		if err != nil {
			return fmt.Errorf("load pinned chat agent write state: %w", err)
		}
		if state.PinCount >= MaxChatPinnedAgents {
			return ErrChatPinnedAgentLimit
		}
		pin, err = q.CreateChatPinnedAgent(ctx, db.CreateChatPinnedAgentParams{
			WorkspaceID: wsID, UserID: userID, AgentID: agentID,
			Position: state.NextPosition, CreatedAt: s.now(),
		})
		if errors.Is(err, pgx.ErrNoRows) {
			existing, getErr := q.GetChatPinnedAgent(ctx, db.GetChatPinnedAgentParams{
				WorkspaceID: wsID, UserID: userID, AgentID: agentID,
			})
			if getErr != nil {
				return fmt.Errorf("reload pinned chat agent after conflict: %w", getErr)
			}
			pin = existing
			return nil
		}
		if err != nil {
			return fmt.Errorf("create pinned chat agent: %w", err)
		}
		created = true
		return nil
	})
	if err == nil && created {
		s.publishChatPinnedAgents(wsID, userID)
	}
	return pin, created, err
}

func (s *ChatService) UnpinAgent(ctx context.Context, wsID, userID, agentID uuid.UUID) error {
	var affected int64
	err := s.withPinnedAgentWrite(ctx, wsID, userID, func(q *db.Queries) error {
		var err error
		affected, err = q.DeleteChatPinnedAgent(ctx, db.DeleteChatPinnedAgentParams{
			WorkspaceID: wsID, UserID: userID, AgentID: agentID,
		})
		if err != nil {
			return fmt.Errorf("delete pinned chat agent: %w", err)
		}
		return nil
	})
	if err == nil && affected > 0 {
		s.publishChatPinnedAgents(wsID, userID)
	}
	return err
}

func (s *ChatService) ReorderPinnedAgents(ctx context.Context, wsID, userID uuid.UUID, agentIDs []uuid.UUID) ([]db.ChatPinnedAgent, error) {
	var pins []db.ChatPinnedAgent
	var changed bool
	err := s.withPinnedAgentWrite(ctx, wsID, userID, func(q *db.Queries) error {
		invalid := ErrValidation{Field: "agent_ids", Message: "agent_ids must contain each currently pinned agent exactly once"}
		current, err := q.ListChatPinnedAgentIDs(ctx, db.ListChatPinnedAgentIDsParams{WorkspaceID: wsID, UserID: userID})
		if err != nil {
			return fmt.Errorf("load pinned chat agent ids for reorder: %w", err)
		}
		if len(current) != len(agentIDs) {
			return invalid
		}
		remaining := make(map[uuid.UUID]int32, len(current))
		for _, row := range current {
			remaining[row.AgentID] = row.Position
		}
		for i, id := range agentIDs {
			position, ok := remaining[id]
			if !ok {
				return invalid
			}
			changed = changed || position != int32(i)
			delete(remaining, id)
		}
		if len(agentIDs) > 0 {
			affected, err := q.ReorderChatPinnedAgents(ctx, db.ReorderChatPinnedAgentsParams{
				WorkspaceID: wsID, UserID: userID, AgentIds: agentIDs,
			})
			if err != nil {
				return fmt.Errorf("reorder pinned chat agents: %w", err)
			}
			// Archiving or privatizing an agent can remove pins without locking the member row.
			if affected != int64(len(agentIDs)) {
				return invalid
			}
		}
		pins, err = q.ListChatPinnedAgents(ctx, db.ListChatPinnedAgentsParams{WorkspaceID: wsID, UserID: userID})
		if err != nil {
			return fmt.Errorf("list reordered pinned chat agents: %w", err)
		}
		return nil
	})
	if err == nil && changed {
		s.publishChatPinnedAgents(wsID, userID)
	}
	return pins, err
}

func (s *ChatService) withPinnedAgentWrite(ctx context.Context, wsID, userID uuid.UUID, write func(*db.Queries) error) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		_, err := q.LockPinMember(ctx, db.LockPinMemberParams{WorkspaceID: wsID, UserID: userID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotMember
		}
		if err != nil {
			return fmt.Errorf("lock pinned chat agent member: %w", err)
		}
		return write(q)
	})
}
