package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

const (
	maxPendingWakeupsPerTarget = 10
	maxWakeupPromptRunes       = 10_000
	defaultWakeupTickInterval  = 10 * time.Second
)

var (
	ErrWakeupNotFound   = errors.New("wakeup not found")
	ErrWakeupNotPending = errors.New("wakeup is no longer pending")
)

type Wakeup struct {
	ID            uuid.UUID  `json:"id"`
	WorkspaceID   uuid.UUID  `json:"workspace_id"`
	IssueID       *uuid.UUID `json:"issue_id"`
	ChatID        *uuid.UUID `json:"chat_id"`
	AgentID       uuid.UUID  `json:"agent_id"`
	CreatedByType string     `json:"created_by_type"`
	CreatedByID   uuid.UUID  `json:"created_by_id"`
	Prompt        string     `json:"prompt"`
	FireAt        time.Time  `json:"fire_at"`
	Status        string     `json:"status"`
	FiredRunID    *uuid.UUID `json:"fired_run_id"`
	FailureReason string     `json:"failure_reason"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
}

type CreateIssueWakeupInput struct {
	FireAt       *time.Time `json:"fire_at"`
	DelayMinutes *int       `json:"delay_minutes"`
	Prompt       string     `json:"prompt"`
	AgentID      *uuid.UUID `json:"agent_id"`
}

type CreateChatWakeupInput struct {
	FireAt       *time.Time `json:"fire_at"`
	DelayMinutes *int       `json:"delay_minutes"`
	Prompt       string     `json:"prompt"`
	AgentID      *uuid.UUID `json:"agent_id"`
}

type UpdateWakeupInput struct {
	FireAt       *time.Time `json:"fire_at"`
	DelayMinutes *int       `json:"delay_minutes"`
	Prompt       *string    `json:"prompt"`
	Status       *string    `json:"status"`
}

type WakeupService struct {
	eventSource
	pool         *pgxpool.Pool
	queries      *db.Queries
	runs         *RunService
	now          func() time.Time
	logger       *slog.Logger
	TickInterval time.Duration

	mu     sync.Mutex
	stopCh chan struct{}
	closed bool
}

func NewWakeupService(pool *pgxpool.Pool, queries *db.Queries, runs *RunService, now func() time.Time, logger *slog.Logger) *WakeupService {
	if now == nil {
		now = time.Now
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &WakeupService{
		pool:         pool,
		queries:      queries,
		runs:         runs,
		now:          now,
		logger:       logger,
		TickInterval: defaultWakeupTickInterval,
		stopCh:       make(chan struct{}),
	}
}

func toWakeup(row db.Wakeup) Wakeup {
	return Wakeup{
		ID:            row.ID,
		WorkspaceID:   row.WorkspaceID,
		IssueID:       pgconv.PtrUUID(row.IssueID),
		ChatID:        pgconv.PtrUUID(row.ChatID),
		AgentID:       row.AgentID,
		CreatedByType: row.CreatedByType,
		CreatedByID:   row.CreatedByID,
		Prompt:        row.Prompt,
		FireAt:        row.FireAt,
		Status:        row.Status,
		FiredRunID:    pgconv.PtrUUID(row.FiredRunID),
		FailureReason: row.FailureReason,
		CreatedAt:     row.CreatedAt,
		UpdatedAt:     row.UpdatedAt,
	}
}

func validateWakeupPrompt(raw string) (string, error) {
	cleaned := strings.TrimSpace(strings.ReplaceAll(raw, "\x00", ""))
	if cleaned == "" || !utf8.ValidString(cleaned) || utf8.RuneCountInString(cleaned) > maxWakeupPromptRunes {
		return "", ErrValidation{Field: "prompt", Message: "prompt must be 1 to 10000 characters"}
	}
	return cleaned, nil
}

func resolveWakeupFireAt(now time.Time, fireAt *time.Time, delayMinutes *int) (time.Time, error) {
	if fireAt != nil && !fireAt.IsZero() {
		return fireAt.UTC(), nil
	}
	if delayMinutes != nil {
		if *delayMinutes <= 0 {
			return time.Time{}, ErrValidation{Field: "delay_minutes", Message: "delay_minutes must be a positive integer"}
		}
		return now.Add(time.Duration(*delayMinutes) * time.Minute).UTC(), nil
	}
	return time.Time{}, ErrValidation{Field: "fire_at", Message: "fire_at or delay_minutes is required"}
}

func (s *WakeupService) Start(ctx context.Context) <-chan struct{} {
	done := make(chan struct{})
	interval := s.TickInterval
	if interval <= 0 {
		interval = defaultWakeupTickInterval
	}
	ticker := time.NewTicker(interval)
	go func() {
		defer close(done)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-s.stopCh:
				return
			case <-ticker.C:
				s.RunDueOnce(ctx)
			}
		}
	}()
	return done
}

func (s *WakeupService) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.closed {
		s.closed = true
		close(s.stopCh)
	}
}

func checkIssueWakeupAccess(ctx context.Context, wsID, issueID uuid.UUID) error {
	if principal, fromRun := RunPrincipalFrom(ctx); fromRun {
		if principal.WorkspaceID != wsID {
			return ErrRunForbidden
		}
		if !principal.IsChiefOfStaff && (principal.Scope == "chat" || principal.IssueID != issueID) {
			return ErrRunForbidden
		}
	}
	return nil
}

func loadAccessibleWakeupChat(ctx context.Context, q *db.Queries, wsID, chatID uuid.UUID, lock bool) (db.Chat, error) {
	if principal, fromRun := RunPrincipalFrom(ctx); fromRun {
		if principal.WorkspaceID != wsID {
			return db.Chat{}, ErrRunForbidden
		}
		if principal.Scope == "chat" && principal.ChatID == chatID {
			if lock {
				chat, err := q.LockChatInternal(ctx, db.LockChatInternalParams{WorkspaceID: wsID, ID: chatID})
				if chat.DocID.Valid {
					return db.Chat{}, ErrChatForbidden
				}
				return chat, chatLookupError(err)
			}
			chat, err := q.GetChatInternal(ctx, db.GetChatInternalParams{WorkspaceID: wsID, ID: chatID})
			if chat.DocID.Valid {
				return db.Chat{}, ErrChatForbidden
			}
			return chat, chatLookupError(err)
		}
		if principal.IsChiefOfStaff && principal.TriggerUserID != uuid.Nil {
			if lock {
				chat, err := q.LockChat(ctx, db.LockChatParams{WorkspaceID: wsID, OwnerUserID: principal.TriggerUserID, ID: chatID})
				if chat.DocID.Valid {
					return db.Chat{}, ErrChatForbidden
				}
				return chat, chatLookupError(err)
			}
			chat, err := q.GetChat(ctx, db.GetChatParams{WorkspaceID: wsID, OwnerUserID: principal.TriggerUserID, ID: chatID})
			if chat.DocID.Valid {
				return db.Chat{}, ErrChatForbidden
			}
			return chat, chatLookupError(err)
		}
		return db.Chat{}, ErrRunForbidden
	}

	actor, err := ActorFromContext(ctx)
	if err != nil || actor.Type != ActorMember || actor.ID == uuid.Nil {
		return db.Chat{}, errMissingActor
	}
	if _, err := chatMember(ctx, q, wsID, actor.ID); err != nil {
		return db.Chat{}, err
	}
	if lock {
		chat, err := q.LockChat(ctx, db.LockChatParams{WorkspaceID: wsID, OwnerUserID: actor.ID, ID: chatID})
		if chat.DocID.Valid {
			return db.Chat{}, ErrChatForbidden
		}
		return chat, chatLookupError(err)
	}
	chat, err := q.GetChat(ctx, db.GetChatParams{WorkspaceID: wsID, OwnerUserID: actor.ID, ID: chatID})
	if chat.DocID.Valid {
		return db.Chat{}, ErrChatForbidden
	}
	return chat, chatLookupError(err)
}

func (s *WakeupService) ListForIssue(ctx context.Context, wsID uuid.UUID, ref string) ([]Wakeup, error) {
	var out []Wakeup
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		workspace, err := issueWorkspace(ctx, q, wsID)
		if err != nil {
			return err
		}
		issue, err := LoadIssue(ctx, q, workspace, ref)
		if err != nil {
			return err
		}
		if err := checkIssueWakeupAccess(ctx, wsID, issue.ID); err != nil {
			return err
		}
		rows, err := q.ListIssueWakeups(ctx, db.ListIssueWakeupsParams{
			WorkspaceID: wsID,
			IssueID:     issue.ID,
		})
		if err != nil {
			return fmt.Errorf("list issue wakeups: %w", err)
		}
		out = make([]Wakeup, 0, len(rows))
		for _, r := range rows {
			out = append(out, toWakeup(r))
		}
		return nil
	})
	return out, err
}

func (s *WakeupService) CreateForIssue(ctx context.Context, wsID uuid.UUID, ref string, actor Actor, in CreateIssueWakeupInput) (Wakeup, error) {
	if actor.Type == "" || actor.ID == uuid.Nil {
		return Wakeup{}, errMissingActor
	}
	prompt, err := validateWakeupPrompt(in.Prompt)
	if err != nil {
		return Wakeup{}, err
	}
	now := s.now()
	fireAt, err := resolveWakeupFireAt(now, in.FireAt, in.DelayMinutes)
	if err != nil {
		return Wakeup{}, err
	}

	var out Wakeup
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		workspace, err := issueWorkspace(ctx, q, wsID)
		if err != nil {
			return err
		}
		initial, err := LoadIssue(ctx, q, workspace, ref)
		if err != nil {
			return err
		}
		if err := checkIssueWakeupAccess(ctx, wsID, initial.ID); err != nil {
			return err
		}
		issue, err := q.LockIssueForWrite(ctx, db.LockIssueForWriteParams{WorkspaceID: wsID, ID: initial.ID})
		if err != nil {
			return issueLookupError("lock issue for wakeup", err)
		}

		var agentID uuid.UUID
		if in.AgentID != nil {
			if *in.AgentID == uuid.Nil {
				return ErrValidation{Field: "agent_id", Message: "agent_id must be a valid UUID"}
			}
			agentID = *in.AgentID
		} else if issue.AssigneeType.String == ActorAgent && issue.AssigneeID.Valid {
			agentID = issue.AssigneeID.Bytes
		} else if issue.AssigneeType.String == ActorSquad && issue.AssigneeID.Valid {
			sq, sqErr := q.GetSquad(ctx, db.GetSquadParams{WorkspaceID: wsID, ID: issue.AssigneeID.Bytes})
			if sqErr == nil && !sq.ArchivedAt.Valid {
				agentID = sq.LeaderAgentID
			}
		}
		if agentID == uuid.Nil {
			if principal, fromRun := RunPrincipalFrom(ctx); fromRun && principal.AgentID != uuid.Nil {
				agentID = principal.AgentID
			}
		}
		if agentID == uuid.Nil {
			return ErrValidation{Field: "agent_id", Message: "agent_id is required when the issue has no assigned agent or squad"}
		}

		agent, err := q.LockAgentForRun(ctx, db.LockAgentForRunParams{WorkspaceID: wsID, ID: agentID})
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && agent.ArchivedAt.Valid) {
			return ErrValidation{Field: "agent_id", Message: "agent must be active in this workspace"}
		}
		if err != nil {
			return fmt.Errorf("lock wakeup agent: %w", err)
		}

		pendingCount, err := q.CountPendingIssueWakeups(ctx, db.CountPendingIssueWakeupsParams{
			WorkspaceID: wsID,
			IssueID:     issue.ID,
		})
		if err != nil {
			return fmt.Errorf("count pending issue wakeups: %w", err)
		}
		if pendingCount >= maxPendingWakeupsPerTarget {
			return ErrValidation{Field: "wakeups", Message: "at most 10 pending wakeups are allowed per issue"}
		}

		row, err := q.CreateWakeup(ctx, db.CreateWakeupParams{
			WorkspaceID:   wsID,
			IssueID:       pgconv.UUID(issue.ID),
			AgentID:       agent.ID,
			CreatedByType: actor.Type,
			CreatedByID:   actor.ID,
			Prompt:        prompt,
			FireAt:        fireAt,
			Now:           now,
		})
		if err != nil {
			return fmt.Errorf("create issue wakeup: %w", err)
		}
		out = toWakeup(row)
		return nil
	})
	if err == nil {
		s.publish(wsID, actor, EventWakeupChanged, WakeupChanged{
			ID:      out.ID,
			IssueID: out.IssueID,
		})
	}
	return out, err
}

func (s *WakeupService) ListForChat(ctx context.Context, wsID, chatID uuid.UUID) ([]Wakeup, error) {
	var out []Wakeup
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		chat, err := loadAccessibleWakeupChat(ctx, q, wsID, chatID, false)
		if err != nil {
			return err
		}
		rows, err := q.ListChatWakeups(ctx, db.ListChatWakeupsParams{
			WorkspaceID: wsID,
			ChatID:      chat.ID,
		})
		if err != nil {
			return fmt.Errorf("list chat wakeups: %w", err)
		}
		out = make([]Wakeup, 0, len(rows))
		for _, r := range rows {
			out = append(out, toWakeup(r))
		}
		return nil
	})
	return out, err
}

func (s *WakeupService) CreateForChat(ctx context.Context, wsID, chatID uuid.UUID, actor Actor, in CreateChatWakeupInput) (Wakeup, error) {
	if actor.Type == "" || actor.ID == uuid.Nil {
		return Wakeup{}, errMissingActor
	}
	prompt, err := validateWakeupPrompt(in.Prompt)
	if err != nil {
		return Wakeup{}, err
	}
	now := s.now()
	fireAt, err := resolveWakeupFireAt(now, in.FireAt, in.DelayMinutes)
	if err != nil {
		return Wakeup{}, err
	}

	var out Wakeup
	var audience *uuid.UUID
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		chat, err := loadAccessibleWakeupChat(ctx, q, wsID, chatID, true)
		if err != nil {
			return err
		}
		if chat.ArchivedAt.Valid {
			return ErrChatArchived
		}
		if in.AgentID != nil && *in.AgentID != chat.AgentID {
			return ErrValidation{Field: "agent_id", Message: "chat wakeup must target the chat agent"}
		}
		agent, err := q.LockAgentForRun(ctx, db.LockAgentForRunParams{WorkspaceID: wsID, ID: chat.AgentID})
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && agent.ArchivedAt.Valid) {
			if in.AgentID != nil && errors.Is(err, pgx.ErrNoRows) {
				return ErrValidation{Field: "agent_id", Message: "agent must be active in this workspace"}
			}
			return ErrAgentAlreadyArchived
		}
		if err != nil {
			return fmt.Errorf("lock chat wakeup agent: %w", err)
		}

		pendingCount, err := q.CountPendingChatWakeups(ctx, db.CountPendingChatWakeupsParams{
			WorkspaceID: wsID,
			ChatID:      chat.ID,
		})
		if err != nil {
			return fmt.Errorf("count pending chat wakeups: %w", err)
		}
		if pendingCount >= maxPendingWakeupsPerTarget {
			return ErrValidation{Field: "wakeups", Message: "at most 10 pending wakeups are allowed per chat"}
		}

		row, err := q.CreateWakeup(ctx, db.CreateWakeupParams{
			WorkspaceID:   wsID,
			ChatID:        pgconv.UUID(chat.ID),
			AgentID:       agent.ID,
			CreatedByType: actor.Type,
			CreatedByID:   actor.ID,
			Prompt:        prompt,
			FireAt:        fireAt,
			Now:           now,
		})
		if err != nil {
			return fmt.Errorf("create chat wakeup: %w", err)
		}
		audience = chatAudience(chat)
		out = toWakeup(row)
		return nil
	})
	if err == nil {
		s.publishScoped(wsID, actor, audience, EventWakeupChanged, WakeupChanged{
			ID:     out.ID,
			ChatID: out.ChatID,
		})
	}
	return out, err
}

func (s *WakeupService) Update(ctx context.Context, wsID, id uuid.UUID, actor Actor, in UpdateWakeupInput) (Wakeup, error) {
	if actor.Type == "" || actor.ID == uuid.Nil {
		return Wakeup{}, errMissingActor
	}
	if (in.FireAt == nil || in.FireAt.IsZero()) && in.DelayMinutes == nil && in.Prompt == nil && in.Status == nil {
		return Wakeup{}, ErrValidation{Field: "wakeup", Message: "provide fire_at, delay_minutes, prompt, or status"}
	}
	var nextPrompt *string
	if in.Prompt != nil {
		p, err := validateWakeupPrompt(*in.Prompt)
		if err != nil {
			return Wakeup{}, err
		}
		nextPrompt = &p
	}
	var nextStatus *string
	if in.Status != nil {
		st := strings.TrimSpace(*in.Status)
		if st != "cancelled" && st != "pending" {
			return Wakeup{}, ErrValidation{Field: "status", Message: "status can only be set to cancelled"}
		}
		nextStatus = &st
	}
	now := s.now()
	var nextFireAt *time.Time
	if (in.FireAt != nil && !in.FireAt.IsZero()) || in.DelayMinutes != nil {
		fa, err := resolveWakeupFireAt(now, in.FireAt, in.DelayMinutes)
		if err != nil {
			return Wakeup{}, err
		}
		nextFireAt = &fa
	}

	var out Wakeup
	var audience *uuid.UUID
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		row, err := q.LockWakeupForUpdate(ctx, db.LockWakeupForUpdateParams{WorkspaceID: wsID, ID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrWakeupNotFound
		}
		if err != nil {
			return fmt.Errorf("lock wakeup: %w", err)
		}
		if row.ChatID.Valid {
			chat, chatErr := loadAccessibleWakeupChat(ctx, q, wsID, row.ChatID.Bytes, false)
			if errors.Is(chatErr, ErrChatNotFound) {
				return ErrWakeupNotFound
			}
			if chatErr != nil {
				return chatErr
			}
			audience = chatAudience(chat)
		} else if row.IssueID.Valid {
			if err := checkIssueWakeupAccess(ctx, wsID, row.IssueID.Bytes); err != nil {
				return err
			}
		}
		if row.Status != "pending" {
			return ErrWakeupNotPending
		}

		fireAt := row.FireAt
		if nextFireAt != nil {
			fireAt = *nextFireAt
		}
		prompt := row.Prompt
		if nextPrompt != nil {
			prompt = *nextPrompt
		}
		status := row.Status
		if nextStatus != nil {
			status = *nextStatus
		}

		updated, err := q.UpdatePendingWakeup(ctx, db.UpdatePendingWakeupParams{
			WorkspaceID: wsID,
			ID:          id,
			FireAt:      fireAt,
			Prompt:      prompt,
			Status:      status,
			UpdatedAt:   now,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrWakeupNotPending
		}
		if err != nil {
			return fmt.Errorf("update wakeup: %w", err)
		}
		out = toWakeup(updated)
		return nil
	})
	if err == nil {
		s.publishScoped(wsID, actor, audience, EventWakeupChanged, WakeupChanged{
			ID:      out.ID,
			IssueID: out.IssueID,
			ChatID:  out.ChatID,
		})
	}
	return out, err
}

func (s *WakeupService) Delete(ctx context.Context, wsID, id uuid.UUID, actor Actor) error {
	if actor.Type == "" || actor.ID == uuid.Nil {
		return errMissingActor
	}
	var row db.Wakeup
	var audience *uuid.UUID
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		var err error
		row, err = q.LockWakeupForUpdate(ctx, db.LockWakeupForUpdateParams{WorkspaceID: wsID, ID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrWakeupNotFound
		}
		if err != nil {
			return fmt.Errorf("lock wakeup for delete: %w", err)
		}
		if row.ChatID.Valid {
			chat, chatErr := loadAccessibleWakeupChat(ctx, q, wsID, row.ChatID.Bytes, false)
			if errors.Is(chatErr, ErrChatNotFound) {
				return ErrWakeupNotFound
			}
			if chatErr != nil {
				return chatErr
			}
			audience = chatAudience(chat)
		} else if row.IssueID.Valid {
			if err := checkIssueWakeupAccess(ctx, wsID, row.IssueID.Bytes); err != nil {
				return err
			}
		}
		if _, err := q.DeleteWakeup(ctx, db.DeleteWakeupParams{WorkspaceID: wsID, ID: id}); err != nil {
			return fmt.Errorf("delete wakeup: %w", err)
		}
		return nil
	})
	if err == nil {
		s.publishScoped(wsID, actor, audience, EventWakeupChanged, WakeupChanged{
			ID:      row.ID,
			IssueID: pgconv.PtrUUID(row.IssueID),
			ChatID:  pgconv.PtrUUID(row.ChatID),
		})
	}
	return err
}

type wakeupFireEffect struct {
	wakeup         Wakeup
	actor          Actor
	audience       *uuid.UUID
	suppressWakeup bool
	comment        *Comment
	chat           *db.Chat
	chatMessage    *db.ChatMessage
	queuedRun      *db.Run
	queuedRunInput *db.RunInput
}

func (s *WakeupService) RunDueOnce(ctx context.Context) {
	const maxPerTick = 20
	for range maxPerTick {
		if ctx.Err() != nil {
			return
		}
		now := s.now()
		var (
			eff     wakeupFireEffect
			hasWork bool
		)
		err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			q := s.queries.WithTx(tx)
			w, err := q.LockNextDueWakeup(ctx, now)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			if err != nil {
				return fmt.Errorf("lock due wakeup: %w", err)
			}
			hasWork = true
			subErr := pgx.BeginFunc(ctx, tx, func(subTx pgx.Tx) error {
				var dispatchErr error
				eff, dispatchErr = s.dispatchDueWakeupTx(ctx, s.queries.WithTx(subTx), w, now)
				return dispatchErr
			})
			if subErr != nil {
				s.logger.WarnContext(ctx, "dispatch scheduled wakeup failed, marking failed", "wakeup_id", w.ID, "error", subErr)
				failedRow, markErr := q.MarkWakeupFailed(ctx, db.MarkWakeupFailedParams{
					WorkspaceID:   w.WorkspaceID,
					ID:            w.ID,
					FailureReason: truncateInboxText(subErr.Error(), 200),
					UpdatedAt:     now,
				})
				if markErr != nil {
					return markErr
				}
				var aud *uuid.UUID
				suppress := false
				if w.ChatID.Valid {
					if ch, chErr := q.GetChatInternal(ctx, db.GetChatInternalParams{WorkspaceID: w.WorkspaceID, ID: w.ChatID.Bytes}); chErr == nil {
						aud = chatAudience(ch)
					} else {
						suppress = true
					}
				}
				eff = wakeupFireEffect{
					wakeup:         toWakeup(failedRow),
					actor:          Actor{Type: w.CreatedByType, ID: w.CreatedByID},
					audience:       aud,
					suppressWakeup: suppress,
				}
			}
			return nil
		})
		if err != nil {
			if ctx.Err() == nil {
				s.logger.WarnContext(ctx, "run due wakeup", "error", err)
			}
			return
		}
		if !hasWork {
			return
		}

		wsID := eff.wakeup.WorkspaceID
		if eff.comment != nil {
			s.publish(wsID, eff.actor, EventCommentCreated, *eff.comment)
		}
		if eff.chat != nil {
			s.publishScoped(wsID, eff.actor, eff.audience, EventChatChanged, *eff.chat)
		}
		if eff.chatMessage != nil {
			s.publishScoped(wsID, eff.actor, eff.audience, EventChatMessageChanged, *eff.chatMessage)
		}
		if s.runs != nil && eff.queuedRun != nil {
			s.runs.publishQueued(eff.actor, *eff.queuedRun, eff.audience)
			if eff.queuedRunInput != nil {
				s.runs.publishRunInput(eff.actor, *eff.queuedRun, *eff.queuedRunInput, eff.audience)
			}
		}
		if !eff.suppressWakeup {
			s.publishScoped(wsID, eff.actor, eff.audience, EventWakeupChanged, WakeupChanged{
				ID:      eff.wakeup.ID,
				IssueID: eff.wakeup.IssueID,
				ChatID:  eff.wakeup.ChatID,
			})
		}
	}
}

func (s *WakeupService) dispatchDueWakeupTx(ctx context.Context, q *db.Queries, w db.Wakeup, now time.Time) (wakeupFireEffect, error) {
	actor := Actor{Type: w.CreatedByType, ID: w.CreatedByID}
	body := "[Scheduled Wakeup] " + w.Prompt

	if w.IssueID.Valid {
		issue, err := q.LockIssueForWrite(ctx, db.LockIssueForWriteParams{
			WorkspaceID: w.WorkspaceID,
			ID:          w.IssueID.Bytes,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			failed, markErr := q.MarkWakeupFailed(ctx, db.MarkWakeupFailedParams{
				WorkspaceID:   w.WorkspaceID,
				ID:            w.ID,
				FailureReason: "target issue was deleted",
				UpdatedAt:     now,
			})
			if markErr != nil {
				return wakeupFireEffect{}, markErr
			}
			return wakeupFireEffect{wakeup: toWakeup(failed), actor: actor}, nil
		}
		if err != nil {
			return wakeupFireEffect{}, fmt.Errorf("lock wakeup issue: %w", err)
		}

		agent, err := q.LockAgentForRun(ctx, db.LockAgentForRunParams{
			WorkspaceID: w.WorkspaceID,
			ID:          w.AgentID,
		})
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && agent.ArchivedAt.Valid) {
			failed, markErr := q.MarkWakeupFailed(ctx, db.MarkWakeupFailedParams{
				WorkspaceID:   w.WorkspaceID,
				ID:            w.ID,
				FailureReason: "target agent is archived or deleted",
				UpdatedAt:     now,
			})
			if markErr != nil {
				return wakeupFireEffect{}, markErr
			}
			return wakeupFireEffect{wakeup: toWakeup(failed), actor: actor}, nil
		}
		if err != nil {
			return wakeupFireEffect{}, fmt.Errorf("lock wakeup agent: %w", err)
		}

		mentions, mentionsPayload, err := parseCommentMentions(body)
		if err != nil {
			return wakeupFireEffect{}, err
		}
		commentRow, err := q.CreateComment(ctx, db.CreateCommentParams{
			WorkspaceID: w.WorkspaceID,
			IssueID:     issue.ID,
			AuthorType:  w.CreatedByType,
			AuthorID:    w.CreatedByID,
			Body:        body,
			IsNote:      false,
			Mentions:    mentionsPayload,
			CreatedAt:   now,
		})
		if err != nil {
			return wakeupFireEffect{}, fmt.Errorf("create wakeup comment: %w", err)
		}
		comment := Comment{Comment: commentRow, Mentions: mentions, Reactions: []CommentReactionSummary{}}

		var squadID pgtype.UUID
		if issue.AssigneeType.String == ActorSquad && issue.AssigneeID.Valid {
			squadID = issue.AssigneeID
		}
		runParams := db.EnqueueRunParams{
			WorkspaceID:     w.WorkspaceID,
			IssueID:         pgconv.UUID(issue.ID),
			SquadID:         squadID,
			AgentID:         agent.ID,
			RuntimeID:       agent.RuntimeID,
			TriggerKind:     "wakeup",
			TriggeredByType: w.CreatedByType,
			TriggeredByID:   w.CreatedByID,
			Attempt:         1,
			CreatedAt:       now,
			RunMode:         "rpc",
			TriggerContext:  []byte("{}"),
		}
		if hasWf, wfErr := issueHasScopedWorkflow(ctx, q, issue); wfErr == nil && hasWf {
			if steps, stepErr := ApplicableIssueSteps(ctx, q, w.WorkspaceID, issue.ProjectID, issue.IssueTypeKey); stepErr == nil {
				if step, ok := findIssueStep(steps, issue.StatusKey); ok {
					_ = setIssueWorkflowRunContext(ctx, q, issue, step, &runParams)
				}
			}
		}
		run, err := enqueueRun(ctx, q, runParams)
		if err != nil {
			return wakeupFireEffect{}, err
		}
		inp, err := q.InsertRunInput(ctx, db.InsertRunInputParams{
			WorkspaceID:     w.WorkspaceID,
			RunID:           run.ID,
			Kind:            "initial_comment",
			SourceCommentID: pgconv.UUID(commentRow.ID),
			SquadID:         squadID,
			AuthorType:      w.CreatedByType,
			AuthorID:        w.CreatedByID,
			Body:            body,
			Status:          "pending",
			CreatedAt:       now,
		})
		if err != nil {
			return wakeupFireEffect{}, fmt.Errorf("insert wakeup run input: %w", err)
		}
		fired, err := q.MarkWakeupFired(ctx, db.MarkWakeupFiredParams{
			WorkspaceID: w.WorkspaceID,
			ID:          w.ID,
			FiredRunID:  run.ID,
			UpdatedAt:   now,
		})
		if err != nil {
			return wakeupFireEffect{}, fmt.Errorf("mark issue wakeup fired: %w", err)
		}
		return wakeupFireEffect{
			wakeup:         toWakeup(fired),
			actor:          actor,
			comment:        &comment,
			queuedRun:      &run,
			queuedRunInput: &inp,
		}, nil
	}

	if w.ChatID.Valid {
		chat, err := q.LockChatInternal(ctx, db.LockChatInternalParams{
			WorkspaceID: w.WorkspaceID,
			ID:          w.ChatID.Bytes,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			failed, markErr := q.MarkWakeupFailed(ctx, db.MarkWakeupFailedParams{
				WorkspaceID:   w.WorkspaceID,
				ID:            w.ID,
				FailureReason: "target chat was deleted",
				UpdatedAt:     now,
			})
			if markErr != nil {
				return wakeupFireEffect{}, markErr
			}
			return wakeupFireEffect{wakeup: toWakeup(failed), actor: actor, suppressWakeup: true}, nil
		}
		if err != nil {
			return wakeupFireEffect{}, fmt.Errorf("lock wakeup chat: %w", err)
		}
		audience := chatAudience(chat)
		if chat.ArchivedAt.Valid || w.AgentID != chat.AgentID {
			reason := "target chat is archived"
			if w.AgentID != chat.AgentID {
				reason = "target agent no longer owns the chat"
			}
			failed, markErr := q.MarkWakeupFailed(ctx, db.MarkWakeupFailedParams{
				WorkspaceID:   w.WorkspaceID,
				ID:            w.ID,
				FailureReason: reason,
				UpdatedAt:     now,
			})
			if markErr != nil {
				return wakeupFireEffect{}, markErr
			}
			return wakeupFireEffect{wakeup: toWakeup(failed), actor: actor, audience: audience}, nil
		}

		agent, err := q.LockAgentForRun(ctx, db.LockAgentForRunParams{
			WorkspaceID: w.WorkspaceID,
			ID:          w.AgentID,
		})
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && agent.ArchivedAt.Valid) {
			failed, markErr := q.MarkWakeupFailed(ctx, db.MarkWakeupFailedParams{
				WorkspaceID:   w.WorkspaceID,
				ID:            w.ID,
				FailureReason: "target agent is archived or deleted",
				UpdatedAt:     now,
			})
			if markErr != nil {
				return wakeupFireEffect{}, markErr
			}
			return wakeupFireEffect{wakeup: toWakeup(failed), actor: actor, audience: audience}, nil
		}
		if err != nil {
			return wakeupFireEffect{}, fmt.Errorf("lock wakeup chat agent: %w", err)
		}

		seq, err := q.NextChatTurnSeq(ctx, db.NextChatTurnSeqParams{
			WorkspaceID: w.WorkspaceID,
			OwnerUserID: chat.OwnerUserID,
			ID:          chat.ID,
			UpdatedAt:   now,
		})
		if err != nil {
			return wakeupFireEffect{}, fmt.Errorf("advance wakeup chat turn seq: %w", err)
		}
		chat.NextTurnSeq = seq
		chat.UpdatedAt = now
		msg, err := q.InsertChatMessage(ctx, db.InsertChatMessageParams{
			WorkspaceID: w.WorkspaceID,
			ChatID:      chat.ID,
			TurnSeq:     seq,
			Role:        "user",
			AuthorType:  w.CreatedByType,
			AuthorID:    w.CreatedByID,
			Body:        body,
			Status:      "committed",
			CreatedAt:   now,
		})
		if err != nil {
			return wakeupFireEffect{}, fmt.Errorf("insert wakeup chat message: %w", err)
		}
		run, err := enqueueChatMessage(ctx, q, chat, agent, msg, "wakeup", now, "", nil)
		if err != nil {
			return wakeupFireEffect{}, fmt.Errorf("enqueue wakeup chat run: %w", err)
		}
		msg.RunID = pgconv.UUID(run.ID)
		fired, err := q.MarkWakeupFired(ctx, db.MarkWakeupFiredParams{
			WorkspaceID: w.WorkspaceID,
			ID:          w.ID,
			FiredRunID:  run.ID,
			UpdatedAt:   now,
		})
		if err != nil {
			return wakeupFireEffect{}, fmt.Errorf("mark chat wakeup fired: %w", err)
		}
		return wakeupFireEffect{
			wakeup:      toWakeup(fired),
			actor:       actor,
			audience:    audience,
			chat:        &chat,
			chatMessage: &msg,
			queuedRun:   &run,
		}, nil
	}

	return wakeupFireEffect{}, errors.New("wakeup has neither issue_id nor chat_id")
}
