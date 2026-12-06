package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

var ErrInboxItemNotFound = errors.New("inbox item not found")

// MaxInboxSnooze bounds a picked snooze time; a notification hidden longer is better archived.
const MaxInboxSnooze = 365 * 24 * time.Hour

// MaxInboxArchiveAll matches the largest inbox page a client can list.
const MaxInboxArchiveAll = 200

type InboxItemView struct {
	ID                    uuid.UUID       `json:"id"`
	WorkspaceID           uuid.UUID       `json:"workspace_id"`
	UserID                uuid.UUID       `json:"user_id"`
	IssueID               *uuid.UUID      `json:"issue_id"`
	IssueIdentifier       string          `json:"issue_identifier"`
	IssueTitle            string          `json:"issue_title"`
	OnBehalfOfUserID      *uuid.UUID      `json:"on_behalf_of_user_id,omitempty"`
	CreationAgentName     string          `json:"creation_agent_name,omitempty"`
	CreationRequesterName string          `json:"creation_requester_name,omitempty"`
	SubscribedByAgent     bool            `json:"subscribed_by_agent,omitempty"`
	Subscribed            bool            `json:"subscribed"`
	Kind                  string          `json:"kind"`
	Title                 string          `json:"title"`
	Body                  string          `json:"body"`
	ActorType             string          `json:"actor_type"`
	ActorID               *uuid.UUID      `json:"actor_id"`
	ActorName             string          `json:"actor_name"`
	Details               json.RawMessage `json:"details"`
	ReadAt                *time.Time      `json:"read_at"`
	ArchivedAt            *time.Time      `json:"archived_at"`
	SnoozedUntil          *time.Time      `json:"snoozed_until"`
	ReturnedAt            *time.Time      `json:"returned_at"`
	CreatedAt             time.Time       `json:"created_at"`
}

type InboxListResult struct {
	Items       []InboxItemView `json:"items"`
	UnreadCount int64           `json:"unread_count"`
}

type InboxCount struct {
	UnreadCount      int64      `json:"unread_count"`
	NextSnoozeWakeAt *time.Time `json:"next_snooze_wake_at"`
}

type CreateInboxItemInput struct {
	WorkspaceID       uuid.UUID
	UserID            uuid.UUID
	IssueID           *uuid.UUID
	IssueIdentifier   string
	Kind              string
	Title             string
	Body              string
	ActorType         string
	ActorID           *uuid.UUID
	Details           map[string]any
	DeliveryCommentID *uuid.UUID
	DeliveryRunID     *uuid.UUID
}

type InboxService struct {
	eventSource
	pool *pgxpool.Pool
	q    *db.Queries
	now  func() time.Time
}

func NewInboxService(pool *pgxpool.Pool, q *db.Queries, now func() time.Time) *InboxService {
	if now == nil {
		now = time.Now
	}
	return &InboxService{pool: pool, q: q, now: now}
}

type enrichedInboxFields struct {
	ID                    uuid.UUID
	WorkspaceID           uuid.UUID
	UserID                uuid.UUID
	IssueID               pgtype.UUID
	Kind                  string
	Title                 string
	Body                  string
	ActorType             string
	ActorID               pgtype.UUID
	Details               []byte
	ReadAt                pgtype.Timestamptz
	ArchivedAt            pgtype.Timestamptz
	SnoozedUntil          pgtype.Timestamptz
	ReturnedAt            pgtype.Timestamptz
	CreatedAt             time.Time
	IssueIdentifier       string
	IssueTitle            string
	OnBehalfOfUserID      pgtype.UUID
	CreationAgentName     string
	CreationRequesterName string
	SubscribedByAgent     bool
	Subscribed            bool
	ActorName             string
}

func toInboxItemView(row enrichedInboxFields) InboxItemView {
	details := json.RawMessage(row.Details)
	if len(details) == 0 {
		details = json.RawMessage("{}")
	}
	return InboxItemView{
		ID:                    row.ID,
		WorkspaceID:           row.WorkspaceID,
		UserID:                row.UserID,
		IssueID:               pgconv.PtrUUID(row.IssueID),
		IssueIdentifier:       row.IssueIdentifier,
		IssueTitle:            row.IssueTitle,
		OnBehalfOfUserID:      pgconv.PtrUUID(row.OnBehalfOfUserID),
		CreationAgentName:     row.CreationAgentName,
		CreationRequesterName: row.CreationRequesterName,
		SubscribedByAgent:     row.SubscribedByAgent,
		Subscribed:            row.Subscribed,
		Kind:                  row.Kind,
		Title:                 row.Title,
		Body:                  truncateInboxText(NeutralDocMentions(row.Body), 500),
		ActorType:             row.ActorType,
		ActorID:               pgconv.PtrUUID(row.ActorID),
		ActorName:             row.ActorName,
		Details:               details,
		ReadAt:                pgconv.PtrTimestamptz(row.ReadAt),
		ArchivedAt:            pgconv.PtrTimestamptz(row.ArchivedAt),
		SnoozedUntil:          pgconv.PtrTimestamptz(row.SnoozedUntil),
		ReturnedAt:            pgconv.PtrTimestamptz(row.ReturnedAt),
		CreatedAt:             row.CreatedAt,
	}
}

func truncateInboxText(s string, maxRunes int) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\x00", ""))
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "")
	}
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:maxRunes])
}

func (s *InboxService) publishInboxChanged(wsID, userID uuid.UUID, actor Actor) {
	if s == nil {
		return
	}
	uid := userID
	s.publishScoped(wsID, actor, &uid, EventInboxChanged, nil)
}

func (s *InboxService) CreateInboxItem(ctx context.Context, in CreateInboxItemInput) (db.InboxItem, error) {
	params, err := inboxItemParams(ctx, s.q, in, s.now())
	if err != nil {
		return db.InboxItem{}, err
	}
	kind := params.Kind
	var row db.InboxItem
	if in.IssueID != nil && (in.DeliveryCommentID != nil || in.DeliveryRunID != nil) && s.pool != nil {
		err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			q := s.q.WithTx(tx)
			if _, err := q.LockPinMember(ctx, db.LockPinMemberParams{WorkspaceID: in.WorkspaceID, UserID: in.UserID}); err != nil {
				return err
			}
			match := db.HasMatchingReviewRequestParams{
				WorkspaceID: in.WorkspaceID, UserID: in.UserID, IssueID: pgconv.UUID(*in.IssueID),
				CommentID: pgconv.UUIDPtr(in.DeliveryCommentID), SourceRunID: pgconv.UUIDPtr(in.DeliveryRunID),
			}
			if kind == "review_requested" {
				if err := q.DeletePassiveDeliveryNotices(ctx, db.DeletePassiveDeliveryNoticesParams(match)); err != nil {
					return err
				}
			} else {
				exists, err := q.HasMatchingReviewRequest(ctx, match)
				if err != nil || exists {
					return err
				}
			}
			var createErr error
			row, createErr = q.CreateInboxItem(ctx, params)
			return createErr
		})
	} else {
		row, err = s.q.CreateInboxItem(ctx, params)
	}
	if err != nil {
		return db.InboxItem{}, fmt.Errorf("create inbox item: %w", err)
	}
	if row.ID == uuid.Nil {
		return row, nil
	}
	var actor Actor
	if in.ActorID != nil {
		actor = Actor{Type: params.ActorType, ID: *in.ActorID}
	}
	s.publishInboxChanged(in.WorkspaceID, in.UserID, actor)
	return row, nil
}

// inboxItemParams localizes and bounds an inbox item for its recipient.
func inboxItemParams(ctx context.Context, q *db.Queries, in CreateInboxItemInput, now time.Time) (db.CreateInboxItemParams, error) {
	if in.WorkspaceID == uuid.Nil || in.UserID == uuid.Nil {
		return db.CreateInboxItemParams{}, ErrValidation{Field: "user_id", Message: "workspace_id and user_id are required"}
	}
	kind := strings.TrimSpace(in.Kind)
	if kind == "" {
		return db.CreateInboxItemParams{}, ErrValidation{Field: "kind", Message: "kind is required"}
	}
	if in.IssueIdentifier != "" {
		preference, err := memberInterfaceLanguage(ctx, q, in.WorkspaceID, in.UserID)
		if err != nil {
			return db.CreateInboxItemParams{}, err
		}
		in.Title = inboxIssueTitle(preference, kind, in.IssueIdentifier, in.Title)
		if kind == "run_failed" {
			in.Body = localizedRunFailure(preference, in.Body)
		}
	}
	title := truncateInboxText(in.Title, 200)
	if title == "" {
		title = kind
	}
	body := truncateInboxText(NeutralDocMentions(in.Body), 500)
	actorType := strings.TrimSpace(in.ActorType)
	if actorType == "" {
		actorType = "system"
	}
	details := []byte("{}")
	if len(in.Details) > 0 {
		if encoded, err := json.Marshal(in.Details); err == nil {
			details = encoded
		}
	}
	return db.CreateInboxItemParams{
		WorkspaceID: in.WorkspaceID,
		UserID:      in.UserID,
		IssueID:     pgconv.UUIDPtr(in.IssueID),
		Kind:        kind,
		Title:       title,
		Body:        body,
		ActorType:   actorType,
		ActorID:     pgconv.UUIDPtr(in.ActorID),
		Details:     details,
		CreatedAt:   now,
	}, nil
}

// NotifyBestEffort creates an inbox item without failing the caller's operation.
func (s *InboxService) NotifyBestEffort(ctx context.Context, in CreateInboxItemInput) {
	if s == nil || s.q == nil || in.WorkspaceID == uuid.Nil || in.UserID == uuid.Nil {
		return
	}
	notifyCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	if _, err := s.CreateInboxItem(notifyCtx, in); err != nil && s.logger != nil {
		s.logger.WarnContext(notifyCtx, "create inbox item", "workspace_id", in.WorkspaceID, "user_id", in.UserID, "kind", in.Kind, "error", err)
	}
}

func (s *InboxService) List(ctx context.Context, wsID, userID uuid.UUID, tab string, limit int32) (InboxListResult, error) {
	tab = strings.TrimSpace(tab)
	if tab == "" {
		tab = "inbox"
	}
	switch tab {
	case "inbox", "snoozed", "archived":
	default:
		return InboxListResult{}, ErrValidation{Field: "tab", Message: "tab must be inbox, snoozed or archived"}
	}
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	var out InboxListResult
	now := s.now()
	nowTS := pgconv.Timestamptz(now)
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		var items []InboxItemView
		switch tab {
		case "inbox":
			rows, err := q.ListInboxItems(ctx, db.ListInboxItemsParams{WorkspaceID: wsID, UserID: userID, Now: nowTS, PageSize: limit})
			if err != nil {
				return fmt.Errorf("list inbox items: %w", err)
			}
			items = make([]InboxItemView, 0, len(rows))
			for _, r := range rows {
				items = append(items, toInboxItemView(enrichedInboxFields(r)))
			}
		case "snoozed":
			rows, err := q.ListSnoozedInboxItems(ctx, db.ListSnoozedInboxItemsParams{WorkspaceID: wsID, UserID: userID, Now: nowTS, PageSize: limit})
			if err != nil {
				return fmt.Errorf("list inbox items: %w", err)
			}
			items = make([]InboxItemView, 0, len(rows))
			for _, r := range rows {
				items = append(items, toInboxItemView(enrichedInboxFields(r)))
			}
		case "archived":
			rows, err := q.ListArchivedInboxItems(ctx, db.ListArchivedInboxItemsParams{WorkspaceID: wsID, UserID: userID, PageSize: limit})
			if err != nil {
				return fmt.Errorf("list inbox items: %w", err)
			}
			items = make([]InboxItemView, 0, len(rows))
			for _, r := range rows {
				items = append(items, toInboxItemView(enrichedInboxFields(r)))
			}
		}
		count, err := q.GetInboxCount(ctx, db.GetInboxCountParams{WorkspaceID: wsID, UserID: userID, Now: nowTS})
		if err != nil {
			return fmt.Errorf("count unread inbox items: %w", err)
		}
		out = InboxListResult{Items: items, UnreadCount: count.UnreadCount}
		return nil
	})
	return out, err
}

func (s *InboxService) mutateItem(ctx context.Context, wsID, userID, id uuid.UUID, mutate func(*db.Queries, time.Time) (int64, error)) (InboxItemView, error) {
	var item InboxItemView
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		affected, err := mutate(q, s.now())
		if err != nil {
			return err
		}
		if affected == 0 {
			return ErrInboxItemNotFound
		}
		row, err := q.GetInboxItemEnriched(ctx, db.GetInboxItemEnrichedParams{WorkspaceID: wsID, UserID: userID, ID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrInboxItemNotFound
		}
		if err != nil {
			return fmt.Errorf("read inbox item: %w", err)
		}
		item = toInboxItemView(enrichedInboxFields(row))
		return nil
	})
	if err == nil {
		s.publishInboxChanged(wsID, userID, Actor{Type: ActorMember, ID: userID})
	}
	return item, err
}

func (s *InboxService) Count(ctx context.Context, wsID, userID uuid.UUID) (InboxCount, error) {
	row, err := s.q.GetInboxCount(ctx, db.GetInboxCountParams{WorkspaceID: wsID, UserID: userID, Now: pgconv.Timestamptz(s.now())})
	if err != nil {
		return InboxCount{}, fmt.Errorf("count unread inbox items: %w", err)
	}
	return InboxCount{UnreadCount: row.UnreadCount, NextSnoozeWakeAt: pgconv.PtrTimestamptz(row.NextSnoozeWakeAt)}, nil
}

func (s *InboxService) MarkRead(ctx context.Context, wsID, userID, id uuid.UUID) (InboxItemView, error) {
	return s.mutateItem(ctx, wsID, userID, id, func(q *db.Queries, now time.Time) (int64, error) {
		return q.MarkInboxItemRead(ctx, db.MarkInboxItemReadParams{Now: pgconv.Timestamptz(now), WorkspaceID: wsID, UserID: userID, ID: id})
	})
}

func (s *InboxService) MarkUnread(ctx context.Context, wsID, userID, id uuid.UUID) (InboxItemView, error) {
	return s.mutateItem(ctx, wsID, userID, id, func(q *db.Queries, _ time.Time) (int64, error) {
		return q.MarkInboxItemUnread(ctx, db.MarkInboxItemUnreadParams{WorkspaceID: wsID, UserID: userID, ID: id})
	})
}

func (s *InboxService) Archive(ctx context.Context, wsID, userID, id uuid.UUID) (InboxItemView, error) {
	return s.mutateItem(ctx, wsID, userID, id, func(q *db.Queries, now time.Time) (int64, error) {
		return q.ArchiveInboxItem(ctx, db.ArchiveInboxItemParams{Now: pgconv.Timestamptz(now), WorkspaceID: wsID, UserID: userID, ID: id})
	})
}

func (s *InboxService) Unarchive(ctx context.Context, wsID, userID, id uuid.UUID) (InboxItemView, error) {
	return s.mutateItem(ctx, wsID, userID, id, func(q *db.Queries, _ time.Time) (int64, error) {
		return q.UnarchiveInboxItem(ctx, db.UnarchiveInboxItemParams{WorkspaceID: wsID, UserID: userID, ID: id})
	})
}

func (s *InboxService) Snooze(ctx context.Context, wsID, userID, id uuid.UUID, until time.Time) (InboxItemView, error) {
	now := s.now()
	if !until.After(now) {
		return InboxItemView{}, ErrValidation{Field: "until", Message: "until must be a future timestamp"}
	}
	if until.Sub(now) > MaxInboxSnooze {
		return InboxItemView{}, ErrValidation{Field: "until", Message: "until must be within one year"}
	}
	return s.mutateItem(ctx, wsID, userID, id, func(q *db.Queries, _ time.Time) (int64, error) {
		return q.SnoozeInboxItem(ctx, db.SnoozeInboxItemParams{Until: pgconv.Timestamptz(until.UTC()), WorkspaceID: wsID, UserID: userID, ID: id})
	})
}

func (s *InboxService) Unsnooze(ctx context.Context, wsID, userID, id uuid.UUID) (InboxItemView, error) {
	return s.mutateItem(ctx, wsID, userID, id, func(q *db.Queries, now time.Time) (int64, error) {
		return q.UnsnoozeInboxItem(ctx, db.UnsnoozeInboxItemParams{Now: pgconv.Timestamptz(now), WorkspaceID: wsID, UserID: userID, ID: id})
	})
}

func (s *InboxService) MarkAllRead(ctx context.Context, wsID, userID uuid.UUID) (int64, error) {
	marked, err := s.q.MarkAllInboxItemsRead(ctx, db.MarkAllInboxItemsReadParams{
		Now:         pgconv.Timestamptz(s.now()),
		WorkspaceID: wsID,
		UserID:      userID,
	})
	if err != nil {
		return 0, fmt.Errorf("mark all inbox items read: %w", err)
	}
	if marked > 0 {
		s.publishInboxChanged(wsID, userID, Actor{Type: ActorMember, ID: userID})
	}
	return marked, nil
}

// ArchiveAll archives the listed items that are still the caller's and still in the given tab,
// so the count a member confirmed is an upper bound on what changes.
func (s *InboxService) ArchiveAll(ctx context.Context, wsID, userID uuid.UUID, tab string, ids []uuid.UUID) (int64, error) {
	if tab != "inbox" && tab != "snoozed" {
		return 0, ErrValidation{Field: "tab", Message: "tab must be inbox or snoozed"}
	}
	if len(ids) > MaxInboxArchiveAll {
		return 0, ErrValidation{Field: "ids", Message: fmt.Sprintf("ids must contain at most %d items", MaxInboxArchiveAll)}
	}
	if len(ids) == 0 {
		return 0, nil
	}
	archived, err := s.q.ArchiveInboxItems(ctx, db.ArchiveInboxItemsParams{
		Now:         pgconv.Timestamptz(s.now()),
		WorkspaceID: wsID,
		UserID:      userID,
		Ids:         ids,
		Snoozed:     tab == "snoozed",
	})
	if err != nil {
		return 0, fmt.Errorf("archive inbox items: %w", err)
	}
	if archived > 0 {
		s.publishInboxChanged(wsID, userID, Actor{Type: ActorMember, ID: userID})
	}
	return archived, nil
}
