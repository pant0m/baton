package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
	"baton/server/pkg/protocol"
)

var (
	ErrRunInputNotRecoverable = errors.New("run input is not recoverable")
	ErrRunInputNotFound       = errors.New("run input not found")
)

type RunInputChanged struct {
	db.RunInput
	Scope   string     `json:"scope"`
	IssueID *uuid.UUID `json:"issue_id"`
	ChatID  *uuid.UUID `json:"chat_id"`
}

func (s *RunService) publishRunInput(actor Actor, row db.Run, input db.RunInput, audience *uuid.UUID) {
	if s != nil && s.canPublishRun(row, audience) {
		s.publishScoped(row.WorkspaceID, actor, audience, EventRunInputChanged, RunInputChanged{
			RunInput: input, Scope: runScope(row), IssueID: pgconv.PtrUUID(row.IssueID), ChatID: pgconv.PtrUUID(row.ChatID),
		})
	}
}

func (s *RunService) notifySteer(run db.Run, input db.RunInput) {
	if s != nil && s.OnRunSteer != nil && run.RuntimeID.Valid {
		s.OnRunSteer(run.WorkspaceID, run.RuntimeID.Bytes, run.Generation, run.ID, input.ID, input.Body)
	}
}

func terminalizeRunInputs(ctx context.Context, q *db.Queries, run db.Run, status, reason string, now time.Time) ([]db.RunInput, error) {
	return q.TerminalizePendingRunInputs(ctx, db.TerminalizePendingRunInputsParams{
		WorkspaceID: run.WorkspaceID, RunIds: []uuid.UUID{run.ID}, Status: status, FailureReason: reason, UpdatedAt: now,
	})
}

func (s *RunService) ListInputs(ctx context.Context, ws, runID uuid.UUID) ([]db.RunInput, error) {
	if _, err := s.Get(ctx, ws, runID); err != nil {
		return nil, err
	}
	return s.queries.ListIssueRunInputs(ctx, db.ListIssueRunInputsParams{WorkspaceID: ws, RunID: runID})
}

func lockRunInput(ctx context.Context, q *db.Queries, run db.Run, id uuid.UUID) (db.RunInput, error) {
	inputs, err := q.ListRunInputs(ctx, db.ListRunInputsParams{WorkspaceID: run.WorkspaceID, RunID: run.ID})
	if err != nil {
		return db.RunInput{}, err
	}
	if !slices.ContainsFunc(inputs, func(input db.RunInput) bool { return input.ID == id }) {
		return db.RunInput{}, ErrRunInputNotFound
	}
	rows, err := q.LockRunInputs(ctx, db.LockRunInputsParams{WorkspaceID: run.WorkspaceID, Ids: []uuid.UUID{id}})
	if err != nil {
		return db.RunInput{}, err
	}
	if len(rows) == 0 {
		return db.RunInput{}, ErrRunInputNotFound
	}
	return rows[0], nil
}

func (s *RunService) AckRunInput(ctx context.Context, ws, owner, runID, inputID uuid.UUID, req protocol.AckRunInputRequest) (protocol.AckRunInputResponse, error) {
	switch req.Status {
	case "delivered", "failed", "uncertain":
	default:
		return protocol.AckRunInputResponse{}, ErrValidation{Field: "status", Message: "unsupported input acknowledgement status"}
	}
	if len(req.FailureReason) > 1024 || !utf8.ValidString(req.FailureReason) || strings.ContainsRune(req.FailureReason, 0) {
		return protocol.AckRunInputResponse{}, ErrValidation{Field: "failure_reason", Message: "invalid failure reason"}
	}
	initial, err := s.getRunScope(ctx, ws, runID)
	if err != nil {
		return protocol.AckRunInputResponse{}, err
	}
	var run, queued db.Run
	var input db.RunInput
	var audience *uuid.UUID
	var changed bool
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		var chat db.Chat
		var agent db.Agent
		var err error
		fallback := initial.ChatID.Valid && req.Status == "failed"
		if fallback {
			chat, err = q.LockChatInternal(ctx, db.LockChatInternalParams{WorkspaceID: ws, ID: initial.ChatID.Bytes})
			if err != nil {
				return runLookupError(err)
			}
		}
		runtime, err := q.LockRuntimeForRun(ctx, db.LockRuntimeForRunParams{WorkspaceID: ws, ID: req.RuntimeID})
		if err := verifyRunRuntime(runtime, err, owner, req.Generation); err != nil {
			return err
		}
		if fallback {
			agent, err = q.LockAgentForWrite(ctx, db.LockAgentForWriteParams{WorkspaceID: ws, ID: initial.AgentID})
			if err != nil {
				return agentWriteError("lock chat agent for input acknowledgement", err)
			}
		}
		run, err = q.LockRun(ctx, db.LockRunParams{WorkspaceID: ws, ID: runID})
		if err != nil {
			return runLookupError(err)
		}
		if err := checkRunIdentity(run, req.RuntimeID, req.Generation); err != nil {
			return err
		}
		if !activeRun(run.Status) {
			return ErrRunNotActive
		}
		input, err = lockRunInput(ctx, q, run, inputID)
		if err != nil {
			return err
		}
		if input.Kind != "steer_chat" && input.Kind != "steer_comment" {
			return ErrRunInputNotRecoverable
		}
		if input.Status == req.Status || input.Status == "fallback_queued" && req.Status == "failed" {
			return nil
		}
		if input.Status != "pending" {
			return ErrRunInputNotRecoverable
		}
		now := s.now()
		input, err = q.AckRunInput(ctx, db.AckRunInputParams{WorkspaceID: ws, RunID: runID, ID: inputID, Status: req.Status, FailureReason: req.FailureReason, UpdatedAt: now})
		if err != nil {
			return err
		}
		changed = true
		if fallback && !chat.ArchivedAt.Valid && !agent.ArchivedAt.Valid {
			input, queued, err = fallbackChatInput(ctx, q, chat, agent, input, now)
			if err != nil {
				return err
			}
		}
		audience, err = runAudience(ctx, q, run)
		return err
	})
	if err != nil {
		return protocol.AckRunInputResponse{}, err
	}
	if changed {
		actor := Actor{Type: ActorAgent, ID: run.AgentID}
		s.publishRunInput(actor, run, input, audience)
		s.publishQueued(actor, queued, audience)
	}
	return protocol.AckRunInputResponse{InputID: input.ID, Status: input.Status, FallbackRunID: pgconv.PtrUUID(input.FallbackRunID)}, nil
}

func fallbackChatInput(ctx context.Context, q *db.Queries, chat db.Chat, agent db.Agent, input db.RunInput, now time.Time) (db.RunInput, db.Run, error) {
	msg, err := q.GetChatMessageInternal(ctx, db.GetChatMessageInternalParams{WorkspaceID: chat.WorkspaceID, ChatID: chat.ID, ID: input.SourceChatMessageID.Bytes})
	if err != nil {
		return db.RunInput{}, db.Run{}, fmt.Errorf("load steered chat message for fallback: %w", err)
	}
	author := Actor{Type: msg.AuthorType, ID: msg.AuthorID}
	if agent.Visibility == AgentVisibilityMembers {
		allowed, err := canAccessAgent(ctx, q, agent, agentRequester(ctx, author))
		if err != nil || !allowed {
			return input, db.Run{}, err
		}
	}
	queued, err := enqueueChatMessage(ctx, q, chat, agent, msg, "followup", now, "", nil, author)
	if err != nil {
		return db.RunInput{}, db.Run{}, err
	}
	input, err = q.MarkRunInputFallbackQueued(ctx, db.MarkRunInputFallbackQueuedParams{
		WorkspaceID: input.WorkspaceID, RunID: input.RunID, ID: input.ID, FallbackRunID: pgconv.UUID(queued.ID), UpdatedAt: now,
	})
	return input, queued, err
}

type FallbackRunInputResult struct {
	Input db.RunInput
	Run   db.Run
}

func (s *RunService) FallbackFailedInput(ctx context.Context, ws, runID, inputID uuid.UUID) (FallbackRunInputResult, error) {
	actor, err := ActorFromContext(ctx)
	if err != nil {
		return FallbackRunInputResult{}, err
	}
	if actor.Type != ActorMember {
		return FallbackRunInputResult{}, ErrRunForbidden
	}
	initial, err := s.Get(ctx, ws, runID)
	if err != nil {
		return FallbackRunInputResult{}, err
	}
	var out FallbackRunInputResult
	var copied db.RunInput
	var replayed bool
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		issue, err := q.LockIssueForWrite(ctx, db.LockIssueForWriteParams{WorkspaceID: ws, ID: initial.IssueID.Bytes})
		if err != nil {
			return issueLookupError("lock issue for fallback", err)
		}
		if issue.StatusKey == "backlog" {
			return ErrRunInputNotRecoverable
		}
		if initial.SquadID.Valid {
			squads, err := q.LockActiveSquadsForUse(ctx, db.LockActiveSquadsForUseParams{WorkspaceID: ws, Ids: []uuid.UUID{initial.SquadID.Bytes}})
			if err != nil {
				return err
			}
			if len(squads) == 0 {
				return ErrRunInputNotRecoverable
			}
			members, err := q.ListSquadMembers(ctx, db.ListSquadMembersParams{WorkspaceID: ws, SquadIds: []uuid.UUID{squads[0].ID}})
			if err != nil {
				return err
			}
			if !squadHasAgent(squads[0], members, initial.AgentID) {
				return ErrRunInputNotRecoverable
			}
		}
		agent, err := q.LockAgentForWrite(ctx, db.LockAgentForWriteParams{WorkspaceID: ws, ID: initial.AgentID})
		if err != nil {
			return agentWriteError("lock agent for fallback", err)
		}
		if err := requireAgentAccess(ctx, q, agent, agentRequester(ctx, actor), ErrRunNotFound); err != nil {
			return err
		}
		if agent.ArchivedAt.Valid {
			return ErrAgentAlreadyArchived
		}
		run, err := q.LockIssueRun(ctx, db.LockIssueRunParams{WorkspaceID: ws, ID: runID})
		if err != nil {
			return runLookupError(err)
		}
		input, err := lockRunInput(ctx, q, run, inputID)
		if err != nil {
			return err
		}
		if input.Status == "fallback_queued" {
			out.Input = input
			out.Run, err = q.GetRun(ctx, db.GetRunParams{WorkspaceID: ws, ID: input.FallbackRunID.Bytes})
			replayed = true
			return err
		}
		if input.Kind != "steer_comment" || (input.Status != "failed" && input.Status != "uncertain") || input.SquadID != run.SquadID {
			return ErrRunInputNotRecoverable
		}
		now := s.now()
		out.Run, err = enqueueRun(ctx, q, db.EnqueueRunParams{WorkspaceID: ws, IssueID: run.IssueID, AgentID: agent.ID, RuntimeID: agent.RuntimeID,
			SquadID: input.SquadID, IsGuest: input.IsGuest, TriggerKind: "followup", TriggeredByType: actor.Type, TriggeredByID: actor.ID, RunMode: "rpc", TriggerContext: []byte("{}"), Attempt: 1, CreatedAt: now})
		if err != nil {
			return err
		}
		copied, err = copyRunCommentInput(ctx, q, out.Run, input, "followup_comment", now)
		if err != nil {
			return err
		}
		out.Input, err = q.MarkRunInputFallbackQueued(ctx, db.MarkRunInputFallbackQueuedParams{
			WorkspaceID: ws, RunID: runID, ID: inputID, FallbackRunID: pgconv.UUID(out.Run.ID), UpdatedAt: now,
		})
		return err
	})
	if err != nil {
		return FallbackRunInputResult{}, err
	}
	if !replayed {
		s.publishRunInput(actor, initial, out.Input, nil)
		s.publishQueued(actor, out.Run)
		s.publishRunInput(actor, out.Run, copied, nil)
	}
	return out, nil
}

func copyRunCommentInput(ctx context.Context, q *db.Queries, run db.Run, input db.RunInput, kind string, now time.Time) (db.RunInput, error) {
	return q.InsertRunInput(ctx, db.InsertRunInputParams{
		WorkspaceID: run.WorkspaceID, RunID: run.ID, Kind: kind, SourceCommentID: input.SourceCommentID, SourceRunID: input.SourceRunID,
		RootID: input.RootID, SquadID: input.SquadID, SquadRole: input.SquadRole, IsGuest: input.IsGuest,
		AuthorType: input.AuthorType, AuthorID: input.AuthorID, Body: input.Body, Status: "pending", CreatedAt: now,
	})
}

func squadHasAgent(squad db.Squad, members []db.SquadMember, agent uuid.UUID) bool {
	if squad.LeaderAgentID == agent {
		return true
	}
	for _, m := range members {
		if m.SquadID == squad.ID && m.MemberType == ActorAgent && m.MemberID == agent {
			return true
		}
	}
	return false
}
