package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
	"baton/server/pkg/protocol"
)

var ErrEventSequenceConflict = errors.New("event sequence already has different content")

type RunEventCreated struct {
	RunID   uuid.UUID  `json:"run_id"`
	IssueID *uuid.UUID `json:"-"`
	ChatID  *uuid.UUID `json:"chat_id"`
	Seq     int64      `json:"seq"`
}

type RunEventPage struct {
	Events       []protocol.RunEventItem `json:"events"`
	HasMore      bool                    `json:"has_more"`
	NextAfterSeq int64                   `json:"next_after_seq"`
}

func (s *RunService) withActiveDaemonRun(ctx context.Context, wsID, owner, runID, runtimeID uuid.UUID, generation int64, write func(*db.Queries, db.Run) error) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		run, err := lockDaemonRun(ctx, q, wsID, owner, runID, runtimeID, generation)
		if err != nil {
			return err
		}
		if !activeRun(run.Status) {
			return ErrRunNotActive
		}
		return write(q, run)
	})
}

func (s *RunService) IngestEvents(ctx context.Context, wsID, owner, runID uuid.UUID, req protocol.EventsBatchRequest) (protocol.EventsBatchResponse, error) {
	if len(req.Events) < 1 || len(req.Events) > 200 {
		return protocol.EventsBatchResponse{}, ErrValidation{Field: "events", Message: "expected 1 to 200 events"}
	}
	for _, event := range req.Events {
		if event.Seq <= 0 || !json.Valid(event.Payload) {
			return protocol.EventsBatchResponse{}, ErrValidation{Field: "events", Message: "each event needs a positive sequence and a JSON payload"}
		}
		switch event.Kind {
		case "message", "thinking", "tool_start", "tool_update", "tool_end", "status", "error", "other":
		default:
			return protocol.EventsBatchResponse{}, ErrValidation{Field: "events", Message: "unknown run event kind"}
		}
	}

	var inserted []int64
	var ack int64
	var row db.Run
	var audience *uuid.UUID
	err := s.withActiveDaemonRun(ctx, wsID, owner, runID, req.RuntimeID, req.Generation, func(q *db.Queries, run db.Run) error {
		row = run
		var err error
		audience, err = runAudience(ctx, q, run)
		if err != nil {
			return err
		}
		now := s.now()
		seqs := make([]int64, len(req.Events))
		kinds := make([]string, len(req.Events))
		payloads := make([]string, len(req.Events))
		createdAts := make([]time.Time, len(req.Events))
		for i, event := range req.Events {
			created := event.CreatedAt
			if created.IsZero() {
				created = now
			}
			seqs[i] = event.Seq
			kinds[i] = event.Kind
			payloads[i] = string(event.Payload)
			createdAts[i] = created
		}
		inserted, err = q.InsertRunEventsBatch(ctx, db.InsertRunEventsBatchParams{
			WorkspaceID: wsID,
			RunID:       runID,
			Seqs:        seqs,
			Kinds:       kinds,
			Payloads:    payloads,
			CreatedAts:  createdAts,
		})
		if err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && strings.HasPrefix(pgErr.Code, "22") {
				return ErrValidation{Field: "events", Message: "event payload cannot be stored as JSON"}
			}
			return fmt.Errorf("insert run events batch: %w", err)
		}
		if len(inserted) < len(req.Events) {
			conflict, err := q.HasConflictingRunEvents(ctx, db.HasConflictingRunEventsParams{
				WorkspaceID: wsID,
				RunID:       runID,
				Seqs:        seqs,
				Kinds:       kinds,
				Payloads:    payloads,
			})
			if err != nil {
				return fmt.Errorf("compare replayed run events: %w", err)
			}
			if conflict {
				return ErrEventSequenceConflict
			}
		}
		ack = run.AckedSeq
		if slices.Contains(inserted, ack+1) {
			ack, err = q.AdvanceRunEventAck(ctx, db.AdvanceRunEventAckParams{
				WorkspaceID: wsID, RunID: runID, AfterSeq: ack,
			})
			if err != nil {
				return fmt.Errorf("advance contiguous run event acknowledgement: %w", err)
			}
		}
		return nil
	})
	if err != nil {
		return protocol.EventsBatchResponse{}, err
	}
	if len(inserted) > 0 && s.canPublishRun(row, audience) {
		s.publishScoped(wsID, Actor{Type: ActorMember, ID: owner}, audience, EventRunEventCreated, RunEventCreated{
			RunID: runID, IssueID: pgconv.PtrUUID(row.IssueID), ChatID: pgconv.PtrUUID(row.ChatID), Seq: slices.Max(inserted),
		})
	}
	return protocol.EventsBatchResponse{Inserted: len(inserted), AckedSeq: ack}, nil
}

func (s *RunService) ListEvents(ctx context.Context, wsID, runID uuid.UUID, after int64, limit int32) (RunEventPage, error) {
	if err := validateRunEventPage(after, limit); err != nil {
		return RunEventPage{}, err
	}
	run, err := s.Get(ctx, wsID, runID)
	if err != nil {
		return RunEventPage{}, err
	}
	rows, err := s.queries.ListRunEventsAfter(ctx, db.ListRunEventsAfterParams{
		WorkspaceID: wsID, RunID: runID, AfterSeq: after, PageSize: limit + 1,
	})
	if err != nil {
		return RunEventPage{}, fmt.Errorf("list run events: %w", err)
	}
	items := make([]protocol.RunEventItem, 0, len(rows))
	for _, row := range rows {
		items = append(items, protocol.RunEventItem{Seq: row.Seq, Kind: row.Kind, Payload: row.Payload, CreatedAt: row.CreatedAt})
	}
	page := contiguousRunEvents(items, after, limit)
	if len(page.Events) > 0 {
		view, err := loadRunEventView(ctx, s.queries, run, s.masterKey)
		if err != nil {
			return RunEventPage{}, err
		}
		page.Events = view.items(page.Events)
	}
	return page, nil
}

func validateRunEventPage(after int64, limit int32) error {
	if after < 0 {
		return ErrValidation{Field: "after_seq", Message: "expected a nonnegative sequence"}
	}
	if limit < 1 || limit > 500 {
		return ErrValidation{Field: "limit", Message: "expected a limit from 1 to 500"}
	}
	return nil
}

func contiguousRunEvents(rows []protocol.RunEventItem, after int64, limit int32) RunEventPage {
	page := RunEventPage{Events: make([]protocol.RunEventItem, 0, len(rows)), NextAfterSeq: after}
	for i, row := range rows {
		if row.Seq-page.NextAfterSeq != 1 {
			break
		}
		if i == int(limit) {
			page.HasMore = true
			break
		}
		page.Events = append(page.Events, row)
		page.NextAfterSeq = row.Seq
	}
	return page
}

func (s *RunService) ReportUsage(ctx context.Context, wsID, owner, runID uuid.UUID, req protocol.UsageReportRequest) error {
	for _, usage := range req.Usage {
		if strings.TrimSpace(usage.Provider) == "" || strings.TrimSpace(usage.Model) == "" ||
			strings.ContainsRune(usage.Provider, 0) || strings.ContainsRune(usage.Model, 0) {
			return ErrValidation{Field: "usage", Message: "provider and model are required without NUL bytes"}
		}
		if usage.ObservationSeq < 0 || usage.InputTokens < 0 || usage.OutputTokens < 0 ||
			usage.CacheReadTokens < 0 || usage.CacheWriteTokens < 0 || usage.TotalTokens < 0 ||
			(usage.CostUSD != nil && (*usage.CostUSD < 0 || math.IsNaN(*usage.CostUSD) || math.IsInf(*usage.CostUSD, 0))) {
			return ErrValidation{Field: "usage", Message: "expected nonnegative usage measurements"}
		}
	}
	var row db.Run
	var audience *uuid.UUID
	err := s.withActiveDaemonRun(ctx, wsID, owner, runID, req.RuntimeID, req.Generation, func(q *db.Queries, run db.Run) error {
		row = run
		var err error
		audience, err = runAudience(ctx, q, run)
		if err != nil {
			return err
		}
		now := s.now()
		for _, usage := range req.Usage {
			var cost pgtype.Float8
			if usage.CostUSD != nil {
				cost = pgconv.Float8(*usage.CostUSD)
			}
			if err := q.UpsertRunUsage(ctx, db.UpsertRunUsageParams{
				WorkspaceID: wsID, RunID: runID, Provider: usage.Provider, Model: usage.Model,
				InputTokens: usage.InputTokens, OutputTokens: usage.OutputTokens,
				CacheReadTokens: usage.CacheReadTokens, CacheWriteTokens: usage.CacheWriteTokens,
				TotalTokens: usage.TotalTokens, CostUsd: cost, ObservationSeq: usage.ObservationSeq, UpdatedAt: now,
			}); err != nil {
				return fmt.Errorf("upsert run usage snapshot: %w", err)
			}
		}
		return nil
	})
	if err == nil && len(req.Usage) != 0 {
		s.publishRun(Actor{Type: ActorMember, ID: owner}, row, audience)
	}
	return err
}

func (s *RunService) ListUsage(ctx context.Context, wsID, runID uuid.UUID) ([]protocol.UsageSnapshot, error) {
	if _, err := s.Get(ctx, wsID, runID); err != nil {
		return nil, err
	}
	rows, err := s.queries.ListRunUsage(ctx, db.ListRunUsageParams{WorkspaceID: wsID, RunID: runID})
	if err != nil {
		return nil, fmt.Errorf("list run usage: %w", err)
	}
	usage := make([]protocol.UsageSnapshot, 0, len(rows))
	for _, row := range rows {
		cost := pgconv.PtrFloat8(row.CostUsd)
		usage = append(usage, protocol.UsageSnapshot{
			Provider: row.Provider, Model: row.Model, InputTokens: row.InputTokens, OutputTokens: row.OutputTokens,
			CacheReadTokens: row.CacheReadTokens, CacheWriteTokens: row.CacheWriteTokens,
			TotalTokens: row.TotalTokens, CostUSD: cost, ObservationSeq: row.ObservationSeq,
		})
	}
	return usage, nil
}

func (s *RunService) UpdateSession(ctx context.Context, wsID, owner, runID uuid.UUID, req protocol.SessionUpdateRequest) error {
	if req.SessionID == "" || len(req.SessionID) > 256 || !utf8.ValidString(req.SessionID) ||
		strings.ContainsFunc(req.SessionID, unicode.IsControl) {
		return ErrValidation{Field: "session_id", Message: "expected 1 to 256 UTF-8 bytes without control characters"}
	}
	return s.withActiveDaemonRun(ctx, wsID, owner, runID, req.RuntimeID, req.Generation, func(q *db.Queries, run db.Run) error {
		if req.MainTurn != nil && !*req.MainTurn {
			return nil
		}
		now := s.now()
		var existing db.AgentIssueSession
		if run.IssueID.Valid {
			var err error
			existing, err = q.GetAgentIssueSession(ctx, db.GetAgentIssueSessionParams{WorkspaceID: wsID, AgentID: run.AgentID, IssueID: run.IssueID.Bytes, RuntimeID: req.RuntimeID})
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			if existing.SessionID != req.SessionID {
				// Older daemons also publish verification-only sessions here.
				if existing.SessionID != "" && req.MainTurn == nil {
					return nil
				}
				existing = db.AgentIssueSession{}
			}
		}
		if err := q.SetRunSession(ctx, db.SetRunSessionParams{WorkspaceID: wsID, ID: runID, SessionID: req.SessionID, UpdatedAt: now}); err != nil {
			return fmt.Errorf("update run session: %w", err)
		}
		if run.ChatID.Valid {
			chat, err := q.GetChatInternal(ctx, db.GetChatInternalParams{WorkspaceID: wsID, ID: run.ChatID.Bytes})
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrRunNotFound
			}
			if err != nil {
				return fmt.Errorf("load chat for session: %w", err)
			}
			return q.UpsertAgentChatSession(ctx, db.UpsertAgentChatSessionParams{
				WorkspaceID: wsID, ChatID: chat.ID, OwnerUserID: chat.OwnerUserID, AgentID: run.AgentID,
				RuntimeID: req.RuntimeID, SessionID: req.SessionID, SyncedTurnSeq: 0, UpdatedAt: now,
			})
		}
		if err := q.UpsertAgentIssueSession(ctx, db.UpsertAgentIssueSessionParams{
			WorkspaceID: wsID, AgentID: run.AgentID, IssueID: run.IssueID.Bytes,
			RuntimeID: req.RuntimeID, SessionID: req.SessionID,
			SyncedIssueSeq: existing.SyncedIssueSeq, SyncedStatusKey: existing.SyncedStatusKey, SyncedDescriptionSha: existing.SyncedDescriptionSha,
			UpdatedAt: now,
		}); err != nil {
			return fmt.Errorf("save session continuation: %w", err)
		}
		return nil
	})
}

// CloseAgentSessions closes the parked processes of agents whose run
// configuration changed outside the agent itself, such as app credentials.
func (s *RunService) CloseAgentSessions(ws uuid.UUID, agents []uuid.UUID) {
	for _, agent := range agents {
		s.CloseParkedSessions(Event{Type: EventAgentChanged, WorkspaceID: ws, Value: agent})
	}
}

func (s *RunService) CloseParkedSessions(event Event) {
	if s.OnCloseSession == nil {
		return
	}
	params := db.ListWarmSessionsToCloseParams{WorkspaceID: event.WorkspaceID}
	switch event.Type {
	case EventIssueUpdated:
		issue, ok := event.Value.(Issue)
		if !ok {
			return
		}
		params.IssueID = pgconv.UUID(issue.ID)
	case EventAgentChanged:
		id, ok := event.Value.(uuid.UUID)
		if !ok {
			return
		}
		params.AgentID = pgconv.UUID(id)
	default:
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	rows, err := s.queries.ListWarmSessionsToClose(ctx, params)
	if err != nil {
		slog.Warn("resolve parked sessions", "error", err)
		return
	}
	for _, row := range rows {
		s.OnCloseSession(event.WorkspaceID, row.RuntimeID, row.SessionID)
	}
}
