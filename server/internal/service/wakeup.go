package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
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
	maxPendingWakeupsPerTarget  = 10
	maxPendingWakeupsPerCreator = 50
	maxWakeupPromptRunes        = 10_000
	maxWakeupSummaryRunes       = 160
	defaultWakeupTickInterval   = 10 * time.Second
)

var (
	ErrWakeupNotFound    = errors.New("wakeup not found")
	ErrWakeupNotPending  = errors.New("wakeup is no longer pending")
	ErrWakeupUnavailable = errors.New("wakeup is no longer available")
)

func wakeupNotPendingError(id uuid.UUID, status string) error {
	return wrapSentinelReason(ErrWakeupNotPending, fmt.Sprintf("wakeup %s has status %q and is no longer pending; list current wakeups or create a new wakeup if needed", id, status))
}

type Wakeup struct {
	ID             uuid.UUID        `json:"id"`
	Kind           string           `json:"kind"`
	Condition      *WakeupCondition `json:"condition"`
	Mode           string           `json:"mode"`
	MaxFires       int32            `json:"max_fires"`
	FireCount      int32            `json:"fire_count"`
	DeadlineAction string           `json:"deadline_action"`
	NextFireAt     *time.Time       `json:"next_fire_at"`
	FiredReason    string           `json:"fired_reason"`
	Observed       string           `json:"observed"`
	CreatedRunID   *uuid.UUID       `json:"created_run_id"`
	WorkspaceID    uuid.UUID        `json:"workspace_id"`
	IssueID        *uuid.UUID       `json:"issue_id"`
	ChatID         *uuid.UUID       `json:"chat_id"`
	AgentID        uuid.UUID        `json:"agent_id"`
	CreatedByType  string           `json:"created_by_type"`
	CreatedByID    uuid.UUID        `json:"created_by_id"`
	Prompt         string           `json:"prompt"`
	Summary        string           `json:"summary"`
	FireAt         time.Time        `json:"fire_at"`
	Status         string           `json:"status"`
	FiredRunID      *uuid.UUID `json:"fired_run_id"`
	FailureReason   string     `json:"failure_reason"`
	LastCheckinAt   *time.Time `json:"last_checkin_at,omitempty"`
	LastCheckinNote string     `json:"last_checkin_note,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
}

type WakeupCheckinResult struct {
	WakeupID    uuid.UUID `json:"wakeup_id"`
	RunID       uuid.UUID `json:"run_id"`
	CheckedInAt time.Time `json:"checked_in_at"`
	Note        string    `json:"note,omitempty"`
	Silent      bool      `json:"silent"`
}

type CreateIssueWakeupInput struct {
	FireAt         *time.Time            `json:"fire_at"`
	DelayMinutes   *int                  `json:"delay_minutes"`
	Prompt         string                `json:"prompt"`
	Summary        string                `json:"summary"`
	AgentID        *uuid.UUID            `json:"agent_id"`
	Condition      *WakeupConditionInput `json:"condition"`
	Mode           string                `json:"mode"`
	MaxFires       *int                  `json:"max_fires"`
	DeadlineAction string                `json:"deadline_action"`
}

type CreateChatWakeupInput = CreateIssueWakeupInput

type UpdateWakeupInput struct {
	FireAt       *time.Time `json:"fire_at"`
	DelayMinutes *int       `json:"delay_minutes"`
	Prompt       *string    `json:"prompt"`
	Status       *string    `json:"status"`
	WakeNow      bool       `json:"wake_now"`
	// IntervalMinutes changes how often an interval-based periodic wakeup checks.
	IntervalMinutes *int `json:"interval_minutes"`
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
		Kind:           row.Kind,
		Condition:      wakeupCondition(row),
		Mode:           row.Mode,
		MaxFires:       row.MaxFires,
		FireCount:      row.FireCount,
		DeadlineAction: row.DeadlineAction,
		NextFireAt:     pgconv.PtrTimestamptz(row.NextFireAt),
		FiredReason:    row.FiredReason,
		Observed:       row.Observed,
		CreatedRunID:   pgconv.PtrUUID(row.CreatedRunID),
		ID:             row.ID,
		WorkspaceID:    row.WorkspaceID,
		IssueID:        pgconv.PtrUUID(row.IssueID),
		ChatID:         pgconv.PtrUUID(row.ChatID),
		AgentID:        row.AgentID,
		CreatedByType:  row.CreatedByType,
		CreatedByID:    row.CreatedByID,
		Prompt:         row.Prompt,
		Summary:        row.Summary,
		FireAt:         row.FireAt,
		Status:         row.Status,
		FiredRunID:      pgconv.PtrUUID(row.FiredRunID),
		FailureReason:   row.FailureReason,
		LastCheckinAt:   pgconv.PtrTimestamptz(row.LastCheckinAt),
		LastCheckinNote: row.LastCheckinNote,
		CreatedAt:       row.CreatedAt,
		UpdatedAt:       row.UpdatedAt,
	}
}

// Checkin records a silent check-in for the active run fired by wakeupID.
// When the run completes, a silent check-in suppresses visible chat wakeup clutter.
func (s *WakeupService) Checkin(ctx context.Context, wsID, wakeupID uuid.UUID, note string) (WakeupCheckinResult, error) {
	principal, fromRun := RunPrincipalFrom(ctx)
	if !fromRun {
		return WakeupCheckinResult{}, RunForbidden("wakeup check-in requires an active run token triggered by a wakeup")
	}
	if principal.WorkspaceID != wsID {
		return WakeupCheckinResult{}, runWorkspaceForbidden(principal.WorkspaceID)
	}
	if wakeupID == uuid.Nil {
		wakeupID = principal.WakeupID
	}
	if principal.WakeupID == uuid.Nil {
		return WakeupCheckinResult{}, RunForbidden(fmt.Sprintf("run %s was not triggered by a wakeup and cannot record a wakeup check-in", principal.RunID))
	}
	if principal.WakeupID != wakeupID {
		return WakeupCheckinResult{}, RunForbidden(fmt.Sprintf("run token is bound to wakeup %s, not %s; omit wakeup_id or pass %s", principal.WakeupID, wakeupID, principal.WakeupID))
	}
	cleanedNote := strings.TrimSpace(strings.ReplaceAll(note, "\x00", ""))
	if !utf8.ValidString(cleanedNote) || utf8.RuneCountInString(cleanedNote) > 1000 {
		return WakeupCheckinResult{}, ErrValidation{Field: "note", Message: "note must be at most 1000 characters"}
	}
	auth, ok := ctx.Value(runPrincipalContextKey{}).(runAuthentication)
	if !ok {
		return WakeupCheckinResult{}, ErrRunForbidden
	}
	var out WakeupCheckinResult
	var wakeupRow db.Wakeup
	var audience *uuid.UUID
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		// Lock order: runs (13) -> wakeups.
		runRow, err := q.LockRun(ctx, db.LockRunParams{WorkspaceID: wsID, ID: principal.RunID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrRunTokenRevoked
		}
		if err != nil {
			return fmt.Errorf("lock wakeup checkin run: %w", err)
		}
		if !activeRun(runRow.Status) {
			return ErrRunTokenRevoked
		}
		if !runRow.WakeupID.Valid || runRow.WakeupID.Bytes != wakeupID {
			return ErrRunForbidden
		}
		if err := checkRunWriteToken(ctx, q, principal, auth.tokenHash, s.now); err != nil {
			return err
		}
		now := s.now()
		w, err := q.LockWakeupForUpdate(ctx, db.LockWakeupForUpdateParams{WorkspaceID: wsID, ID: wakeupID})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("lock wakeup for checkin: %w", err)
		}
		if err == nil && w.FiredReason == "deadline" && w.Status != "pending" {
			return ErrValidation{Field: "wakeup_id", Message: "cannot silently check in on an expired deadline wakeup; report the current state to the user"}
		}
		if _, err := q.RecordRunSilentCheckin(ctx, db.RecordRunSilentCheckinParams{
			WorkspaceID: wsID,
			ID:          runRow.ID,
			CheckedInAt: pgconv.Timestamptz(now),
			Note:        cleanedNote,
		}); err != nil {
			return fmt.Errorf("record run silent checkin: %w", err)
		}
		if err == nil {
			w, err = q.RecordWakeupSilentCheckin(ctx, db.RecordWakeupSilentCheckinParams{
				WorkspaceID: wsID,
				ID:          wakeupID,
				CheckedInAt: pgconv.Timestamptz(now),
				Note:        cleanedNote,
			})
			if err != nil {
				return fmt.Errorf("record wakeup silent checkin: %w", err)
			}
			wakeupRow = w
			if w.ChatID.Valid {
				if chat, cErr := q.GetChatInternal(ctx, db.GetChatInternalParams{WorkspaceID: wsID, ID: w.ChatID.Bytes}); cErr == nil {
					audience = chatAudience(chat)
				}
			}
		}
		out = WakeupCheckinResult{
			WakeupID:    wakeupID,
			RunID:       runRow.ID,
			CheckedInAt: now,
			Note:        cleanedNote,
			Silent:      true,
		}
		return nil
	})
	if err != nil {
		return WakeupCheckinResult{}, err
	}
	if wakeupRow.ID != uuid.Nil {
		s.publishScoped(wsID, Actor{Type: ActorAgent, ID: principal.AgentID}, audience, EventWakeupChanged, WakeupChanged{
			ID:      wakeupRow.ID,
			IssueID: pgconv.PtrUUID(wakeupRow.IssueID),
			ChatID:  pgconv.PtrUUID(wakeupRow.ChatID),
		})
	}
	return out, nil
}

func validateWakeupPrompt(raw string) (string, error) {
	cleaned := strings.TrimSpace(strings.ReplaceAll(raw, "\x00", ""))
	if cleaned == "" || !utf8.ValidString(cleaned) || utf8.RuneCountInString(cleaned) > maxWakeupPromptRunes {
		return "", ErrValidation{Field: "prompt", Message: "prompt must be 1 to 10000 characters"}
	}
	return cleaned, nil
}

func resolveWakeupFireAt(now time.Time, fireAt *time.Time, delayMinutes *int, condition bool) (time.Time, error) {
	days := 30
	if condition {
		days = 7
	}
	maximum := now.Add(time.Duration(days) * 24 * time.Hour)
	horizonMessage := fmt.Sprintf("wakeup may be scheduled at most %d days ahead", days)
	if fireAt != nil && !fireAt.IsZero() {
		if fireAt.After(maximum) {
			return time.Time{}, ErrValidation{Field: "fire_at", Message: horizonMessage}
		}
		return fireAt.UTC(), nil
	}
	if delayMinutes != nil {
		if *delayMinutes <= 0 {
			return time.Time{}, ErrValidation{Field: "delay_minutes", Message: "delay_minutes must be a positive integer"}
		}
		if *delayMinutes > days*24*60 {
			return time.Time{}, ErrValidation{Field: "delay_minutes", Message: horizonMessage}
		}
		return now.Add(time.Duration(*delayMinutes) * time.Minute).UTC(), nil
	}
	if condition {
		return now.Add(24 * time.Hour).UTC(), nil
	}
	return time.Time{}, ErrValidation{Field: "fire_at", Message: "fire_at or delay_minutes is required"}
}

func checkWakeupLimits(ctx context.Context, q *db.Queries, wsID uuid.UUID, issueID, chatID pgtype.UUID, creator Actor) error {
	var count int64
	var err error
	target := "issue"
	if chatID.Valid {
		target = "chat"
		count, err = q.CountPendingChatWakeups(ctx, db.CountPendingChatWakeupsParams{WorkspaceID: wsID, ChatID: chatID.Bytes})
	} else {
		count, err = q.CountPendingIssueWakeups(ctx, db.CountPendingIssueWakeupsParams{WorkspaceID: wsID, IssueID: issueID.Bytes})
	}
	if err != nil {
		return fmt.Errorf("count pending %s wakeups: %w", target, err)
	}
	if count >= maxPendingWakeupsPerTarget {
		return ErrValidation{Field: "wakeups", Message: fmt.Sprintf("at most %d pending wakeups are allowed per %s", maxPendingWakeupsPerTarget, target)}
	}
	count, err = q.CountPendingCreatorWakeups(ctx, db.CountPendingCreatorWakeupsParams{
		WorkspaceID: wsID, CreatedByType: creator.Type, CreatedByID: creator.ID,
	})
	if err != nil {
		return fmt.Errorf("count creator's pending wakeups: %w", err)
	}
	if count >= maxPendingWakeupsPerCreator {
		return ErrValidation{Field: "wakeups", Message: "at most 50 pending wakeups are allowed per creator per workspace"}
	}
	return nil
}

func defaultWakeupTimeZone(ctx context.Context, q *db.Queries) (string, error) {
	run, ok := RunPrincipalFrom(ctx)
	originID := run.ActiveOriginUserID()
	if !ok || !run.IsChiefOfStaff || originID == uuid.Nil {
		return "UTC", nil
	}
	user, err := q.GetUserByID(ctx, originID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "UTC", nil
	}
	if err != nil {
		return "", fmt.Errorf("read wakeup default member timezone: %w", err)
	}
	if user.Timezone.Valid {
		if tz := strings.TrimSpace(user.Timezone.String); tz != "" {
			return tz, nil
		}
	}
	return "UTC", nil
}

func createWakeup(ctx context.Context, q *db.Queries, p db.CreateWakeupParams, in CreateIssueWakeupInput) (db.Wakeup, error) {
	p.Summary = strings.Join(strings.Fields(strings.ReplaceAll(in.Summary, "\x00", "")), " ")
	if !utf8.ValidString(p.Summary) || utf8.RuneCountInString(p.Summary) > maxWakeupSummaryRunes {
		return db.Wakeup{}, ErrValidation{Field: "summary", Message: "summary must be at most 160 characters"}
	}
	defaultZone := "UTC"
	if in.Condition != nil && in.Condition.Type == "periodic" && in.Condition.DailyTime != "" && in.Condition.TimeZone == "" {
		var err error
		defaultZone, err = defaultWakeupTimeZone(ctx, q)
		if err != nil {
			return db.Wakeup{}, err
		}
	}
	if err := prepareWakeupOptions(&p, in, defaultZone); err != nil {
		return db.Wakeup{}, err
	}
	if err := prepareWakeup(ctx, q, &p, in.Condition, p.IssueID.Bytes); err != nil {
		return db.Wakeup{}, err
	}
	actor := Actor{Type: p.CreatedByType, ID: p.CreatedByID}
	if p.ChatID.Valid && p.Kind == "condition" {
		row, err := rescheduleMatchingChatWakeup(ctx, q, p, actor)
		if err != nil || row.ID != uuid.Nil {
			return row, err
		}
	}
	if err := checkWakeupLimits(ctx, q, p.WorkspaceID, p.IssueID, p.ChatID, actor); err != nil {
		return db.Wakeup{}, err
	}
	row, err := q.CreateWakeup(ctx, p)
	if err != nil {
		return db.Wakeup{}, fmt.Errorf("create wakeup: %w", err)
	}
	return row, nil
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
			return runWorkspaceForbidden(principal.WorkspaceID)
		}
		if !principal.IsChiefOfStaff && (principal.Scope == "chat" || principal.IssueID != issueID) {
			if principal.Scope == "chat" {
				return RunForbidden(fmt.Sprintf("run token is scoped to chat %s and cannot manage wakeups on issue %s", principal.ChatID, issueID))
			}
			return RunForbidden(fmt.Sprintf("run token is bound to issue %s and cannot manage wakeups on issue %s", principal.IssueID, issueID))
		}
	}
	return nil
}

func loadAccessibleWakeupChat(ctx context.Context, q *db.Queries, wsID, chatID uuid.UUID, lock bool) (db.Chat, error) {
	if principal, fromRun := RunPrincipalFrom(ctx); fromRun {
		if principal.WorkspaceID != wsID {
			return db.Chat{}, runWorkspaceForbidden(principal.WorkspaceID)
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
		return db.Chat{}, RunForbidden(fmt.Sprintf("run token cannot access wakeups for chat %s; only a run on that chat or a member-triggered Chief of Staff run may do so", chatID))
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
	fireAt, err := resolveWakeupFireAt(now, in.FireAt, in.DelayMinutes, in.Condition != nil)
	if err != nil {
		return Wakeup{}, err
	}

	var out Wakeup
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if actor.Type == ActorMember {
			if err := lockActiveMember(ctx, q, wsID, actor.ID); err != nil {
				return err
			}
		}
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

		if err := checkIssueVisible(ctx, q, wsID, issue); err != nil {
			return err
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
		if err := requireAgentAccess(ctx, q, agent, agentRequester(ctx, actor), ErrValidation{Field: "agent_id", Message: "agent must be active in this workspace"}); err != nil {
			return err
		}

		if _, err := s.lockWakeupRuns(ctx, q, wsID, nil); err != nil {
			return err
		}
		row, err := createWakeup(ctx, q, db.CreateWakeupParams{
			WorkspaceID:   wsID,
			IssueID:       pgconv.UUID(issue.ID),
			AgentID:       agent.ID,
			CreatedByType: actor.Type,
			CreatedByID:   actor.ID,
			Prompt:        prompt,
			FireAt:        fireAt,
			Now:           now,
		}, in)
		if err != nil {
			return err
		}
		out = toWakeup(row)
		return recordWakeupActivity(ctx, q, row, actor, "wakeup_added", now)
	})
	if err == nil {
		s.publish(wsID, actor, EventActivityCreated, *out.IssueID)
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
	fireAt, err := resolveWakeupFireAt(now, in.FireAt, in.DelayMinutes, in.Condition != nil)
	if err != nil {
		return Wakeup{}, err
	}

	var out Wakeup
	var audience *uuid.UUID
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if actor.Type == ActorMember {
			if err := lockActiveMember(ctx, q, wsID, actor.ID); err != nil {
				return err
			}
		}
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
		if err := requireAgentAccess(ctx, q, agent, agentRequester(ctx, actor), ErrChatForbidden); err != nil {
			return err
		}

		if _, err := s.lockWakeupRuns(ctx, q, wsID, nil); err != nil {
			return err
		}
		row, err := createWakeup(ctx, q, db.CreateWakeupParams{
			WorkspaceID:   wsID,
			ChatID:        pgconv.UUID(chat.ID),
			AgentID:       agent.ID,
			CreatedByType: actor.Type,
			CreatedByID:   actor.ID,
			Prompt:        prompt,
			FireAt:        fireAt,
			Now:           now,
		}, in)
		if err != nil {
			return err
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
	now := s.now()
	rows, err := s.queries.ListWakeupCandidates(ctx, now)
	if err != nil {
		if ctx.Err() == nil {
			s.logger.WarnContext(ctx, "list wakeup candidates", "error", err)
		}
		return
	}
	processed := 0
	for _, w := range rows {
		if ctx.Err() != nil || processed == maxPerTick {
			return
		}
		if w.FireAt.After(now) {
			// Avoid locking a destination merely to check a condition still waiting.
			dispatch, err := wakeupDispatchBody(ctx, s.queries, w, now, false)
			if err != nil && !isWakeupUnavailable(err) {
				s.logger.WarnContext(ctx, "evaluate pending wakeup", "wakeup_id", w.ID, "error", err)
				continue
			}
			if err == nil && dispatch.reason == "" && (w.Mode != "repeat" || slices.Equal(w.MatchedKeys, dispatch.matchedKeys)) {
				continue
			}
		}
		eff, err := s.processWakeupCandidate(ctx, w, now, nil)
		if err != nil {
			if ctx.Err() == nil {
				s.logger.WarnContext(ctx, "process wakeup", "wakeup_id", w.ID, "error", err)
			}
			continue
		}
		if eff.wakeup.ID == uuid.Nil {
			continue
		}
		processed++

		s.publishWakeupFire(eff)
	}
}

func (s *WakeupService) publishWakeupFire(eff wakeupFireEffect) {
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

type wakeupUnavailable string

func (e wakeupUnavailable) Error() string { return string(e) }

func isWakeupUnavailable(err error) bool {
	var unavailable wakeupUnavailable
	return errors.As(err, &unavailable)
}

type wakeupDestination struct {
	issue db.Issue
	chat  db.Chat
}

func lockWakeupDestination(ctx context.Context, q *db.Queries, w db.Wakeup) (wakeupDestination, error) {
	if w.IssueID.Valid {
		issue, err := q.LockIssueForWrite(ctx, db.LockIssueForWriteParams{WorkspaceID: w.WorkspaceID, ID: w.IssueID.Bytes})
		if errors.Is(err, pgx.ErrNoRows) {
			return wakeupDestination{}, wakeupUnavailable("target issue was deleted")
		}
		if err != nil {
			return wakeupDestination{}, fmt.Errorf("lock wakeup issue: %w", err)
		}
		return wakeupDestination{issue: issue}, nil
	}
	chat, err := q.LockChatInternal(ctx, db.LockChatInternalParams{WorkspaceID: w.WorkspaceID, ID: w.ChatID.Bytes})
	if errors.Is(err, pgx.ErrNoRows) {
		return wakeupDestination{}, wakeupUnavailable("target chat was deleted")
	}
	if err != nil {
		return wakeupDestination{}, fmt.Errorf("lock wakeup chat: %w", err)
	}
	if chat.ArchivedAt.Valid {
		return wakeupDestination{chat: chat}, wakeupUnavailable("target chat is archived")
	}
	if w.AgentID != chat.AgentID {
		return wakeupDestination{chat: chat}, wakeupUnavailable("target agent no longer owns the chat")
	}
	return wakeupDestination{chat: chat}, nil
}

func (s *WakeupService) processWakeupCandidate(ctx context.Context, candidate db.Wakeup, now time.Time, manual *Actor) (wakeupFireEffect, error) {
	var eff wakeupFireEffect
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if _, err := q.LockActiveWorkspaceForShare(ctx, candidate.WorkspaceID); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				if manual != nil {
					return ErrWakeupNotFound
				}
				return nil
			}
			return fmt.Errorf("lock wakeup workspace: %w", err)
		}
		dest, failure := lockWakeupDestination(ctx, q, candidate)
		if manual != nil {
			if err := checkWakeupEditor(ctx, q, candidate, dest, *manual); err != nil {
				return err
			}
			if failure != nil {
				if isWakeupUnavailable(failure) {
					return ErrWakeupUnavailable
				}
				return failure
			}
		}
		if failure != nil && !isWakeupUnavailable(failure) {
			return failure
		}
		var agent db.Agent
		if failure == nil {
			var err error
			agent, err = q.LockAgentForRun(ctx, db.LockAgentForRunParams{WorkspaceID: candidate.WorkspaceID, ID: candidate.AgentID})
			switch {
			case errors.Is(err, pgx.ErrNoRows), err == nil && agent.ArchivedAt.Valid:
				failure = wakeupUnavailable("target agent is archived or deleted")
			case err != nil:
				return fmt.Errorf("lock wakeup agent: %w", err)
			}
		}
		if manual != nil {
			if _, err := s.lockWakeupRuns(ctx, q, candidate.WorkspaceID, nil); err != nil {
				return err
			}
		}
		w, err := q.LockWakeupForUpdate(ctx, db.LockWakeupForUpdateParams{WorkspaceID: candidate.WorkspaceID, ID: candidate.ID})
		if errors.Is(err, pgx.ErrNoRows) {
			if manual != nil {
				return ErrWakeupNotFound
			}
			return nil
		}
		if err != nil {
			return fmt.Errorf("lock pending wakeup: %w", err)
		}
		if w.Status != "pending" {
			if manual != nil {
				return wakeupNotPendingError(w.ID, w.Status)
			}
			return nil
		}
		if failure == nil {
			visible, err := canAccessAgent(ctx, q, agent, w.CreatorUserID.Bytes)
			if err != nil {
				return err
			}
			if !visible {
				failure = wakeupUnavailable("target agent is unavailable")
			}
		}
		if failure == nil && w.IssueID.Valid {
			creatorUserID := w.CreatorUserID.Bytes
			if !w.CreatorUserID.Valid && w.CreatedByType == ActorMember {
				creatorUserID = w.CreatedByID
			}
			if creatorUserID != uuid.Nil {
				member, err := q.GetMember(ctx, db.GetMemberParams{WorkspaceID: w.WorkspaceID, UserID: creatorUserID})
				switch {
				case errors.Is(err, pgx.ErrNoRows):
					failure = wakeupUnavailable("wakeup creator is no longer a workspace member")
				case err != nil:
					return fmt.Errorf("read wakeup creator member: %w", err)
				case dest.issue.ProjectID.Valid:
					if member.Role != RoleOwner {
						proj, err := q.GetProject(ctx, db.GetProjectParams{WorkspaceID: w.WorkspaceID, ID: dest.issue.ProjectID.Bytes})
						if err != nil && !errors.Is(err, pgx.ErrNoRows) {
							return fmt.Errorf("read wakeup issue project: %w", err)
						}
						if err == nil {
							if member.Role == RoleGuest {
								if _, pmErr := q.GetProjectMemberRole(ctx, db.GetProjectMemberRoleParams{
									WorkspaceID: w.WorkspaceID, ProjectID: proj.ID, UserID: creatorUserID,
								}); errors.Is(pmErr, pgx.ErrNoRows) {
									failure = wakeupUnavailable("target issue is no longer accessible")
								} else if pmErr != nil {
									return fmt.Errorf("check wakeup guest project access: %w", pmErr)
								}
							} else {
								visible, visErr := isProjectVisibleToUser(ctx, q, proj, creatorUserID)
								if visErr != nil {
									return visErr
								}
								if !visible {
									failure = wakeupUnavailable("target issue is no longer accessible")
								}
							}
						}
					}
				case member.Role == RoleGuest:
					failure = wakeupUnavailable("target issue is no longer accessible")
				}
			}
		}

		if failure == nil {
			d, err := wakeupDispatchBody(ctx, q, w, now, manual != nil)
			if err != nil && !isWakeupUnavailable(err) {
				return err
			}
			failure = err
			if err == nil {
				switch {
				case d.reason == "":
					if w.Mode == "repeat" && !slices.Equal(w.MatchedKeys, d.matchedKeys) {
						if err := q.SetWakeupMatches(ctx, db.SetWakeupMatchesParams{
							WorkspaceID: w.WorkspaceID, ID: w.ID, MatchedKeys: append([]string{}, d.matchedKeys...),
						}); err != nil {
							return fmt.Errorf("refresh wakeup condition snapshot: %w", err)
						}
					}
					return nil
				case d.reason == "deadline" && w.DeadlineAction == "end":
					expired, err := q.ExpireWakeup(ctx, db.ExpireWakeupParams{WorkspaceID: w.WorkspaceID, ID: w.ID, Observed: d.seen, UpdatedAt: now})
					if err != nil {
						return fmt.Errorf("expire wakeup: %w", err)
					}
					eff = wakeupFireEffect{wakeup: toWakeup(expired), actor: Actor{Type: w.CreatedByType, ID: w.CreatedByID}}
					if dest.chat.ID != uuid.Nil {
						eff.audience = chatAudience(dest.chat)
					}
					return nil
				default:
					failure = pgx.BeginFunc(ctx, tx, func(subTx pgx.Tx) error {
						var err error
						eff, err = s.dispatchDueWakeupTx(ctx, s.queries.WithTx(subTx), w, dest, agent, d, now)
						return err
					})
				}
			}
		}
		if failure == nil {
			return nil
		}
		if manual != nil {
			if isWakeupUnavailable(failure) {
				return ErrWakeupUnavailable
			}
			return failure
		}
		s.logger.WarnContext(ctx, "dispatch scheduled wakeup failed, marking failed", "wakeup_id", w.ID, "error", failure)
		failed, err := q.MarkWakeupFailed(ctx, db.MarkWakeupFailedParams{
			WorkspaceID: w.WorkspaceID, ID: w.ID, FailureReason: truncateInboxText(failure.Error(), 200), UpdatedAt: now,
		})
		if err != nil {
			return fmt.Errorf("mark wakeup failed: %w", err)
		}
		eff = wakeupFireEffect{
			wakeup: toWakeup(failed), actor: Actor{Type: w.CreatedByType, ID: w.CreatedByID},
			suppressWakeup: w.ChatID.Valid && dest.chat.ID == uuid.Nil,
		}
		if dest.chat.ID != uuid.Nil {
			eff.audience = chatAudience(dest.chat)
		}
		return nil
	})
	return eff, err
}

func (s *WakeupService) dispatchDueWakeupTx(ctx context.Context, q *db.Queries, w db.Wakeup, dest wakeupDestination, agent db.Agent, d wakeupDispatch, now time.Time) (wakeupFireEffect, error) {
	actor := Actor{Type: w.CreatedByType, ID: w.CreatedByID}
	ctx = withAppActor(ctx, actor)
	var originUserID pgtype.UUID
	var createdRun db.Run
	var hasCreatedRun bool
	switch {
	case w.CreatedRunID.Valid:
		row, err := q.GetRunInternal(ctx, db.GetRunInternalParams{WorkspaceID: w.WorkspaceID, ID: w.CreatedRunID.Bytes})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return wakeupFireEffect{}, fmt.Errorf("read wakeup creator run: %w", err)
		}
		if err == nil {
			createdRun = row
			hasCreatedRun = true
			originUserID = runRowOriginUserID(createdRun)
		} else {
			originUserID = w.CreatorUserID
		}
	case w.CreatedByType == ActorMember && w.CreatedByID != uuid.Nil:
		originUserID = pgconv.UUID(w.CreatedByID)
	default:
		originUserID = w.CreatorUserID
	}
	ctx = withExplicitRunOrigin(ctx, originUserID)
	trigger := actor
	if w.CreatorUserID.Valid {
		if w.CreatedByType == ActorMember {
			trigger = Actor{Type: ActorMember, ID: w.CreatorUserID.Bytes}
		} else if w.CreatedByType == ActorAgent && w.AgentID == w.CreatedByID &&
			hasCreatedRun && createdRun.TriggeredByType == ActorMember && createdRun.TriggeredByID == w.CreatorUserID.Bytes {
			// Only a self-wakeup scheduled during a directly member-triggered run
			// keeps that member as its direct trigger; cross-agent and chained
			// wakeups stay agent-triggered and inherit visibility via OriginUserID only.
			_, err := q.GetMember(ctx, db.GetMemberParams{WorkspaceID: w.WorkspaceID, UserID: w.CreatorUserID.Bytes})
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return wakeupFireEffect{}, fmt.Errorf("read wakeup creator membership: %w", err)
			}
			if err == nil {
				trigger = Actor{Type: ActorMember, ID: w.CreatorUserID.Bytes}
			}
		}
	}

	if w.IssueID.Valid {
		issue := dest.issue
		mentions, mentionsPayload, err := parseCommentMentions(d.body)
		if err != nil {
			return wakeupFireEffect{}, err
		}
		commentRow, err := q.CreateComment(ctx, db.CreateCommentParams{
			WorkspaceID: w.WorkspaceID,
			IssueID:     issue.ID,
			AuthorType:  w.CreatedByType,
			AuthorID:    w.CreatedByID,
			Body:        d.body,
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
			WakeupID:        pgconv.UUID(w.ID),
			ParentRunID:     w.CreatedRunID,
			OriginUserID:    originUserID,
			TriggeredByType: trigger.Type,
			TriggeredByID:   trigger.ID,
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
			Body:            d.body,
			Status:          "pending",
			CreatedAt:       now,
		})
		if err != nil {
			return wakeupFireEffect{}, fmt.Errorf("insert wakeup run input: %w", err)
		}
		fired, err := markWakeupFired(ctx, q, w, run.ID, d, now)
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
		chat := dest.chat
		audience := chatAudience(chat)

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
			Body:        d.body,
			Status:      "committed",
			CreatedAt:   now,
			WakeupID:    pgconv.UUID(w.ID),
		})
		if err != nil {
			return wakeupFireEffect{}, fmt.Errorf("insert wakeup chat message: %w", err)
		}
		run, err := enqueueChatMessage(ctx, q, chat, agent, msg, "wakeup", now, "", nil, trigger)
		if err != nil {
			return wakeupFireEffect{}, fmt.Errorf("enqueue wakeup chat run: %w", err)
		}
		msg.RunID = pgconv.UUID(run.ID)
		fired, err := markWakeupFired(ctx, q, w, run.ID, d, now)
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
