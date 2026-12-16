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
	// A listed row stands for the member's notifications on one issue in one tab. Its other fields
	// describe the latest of them, so a client that shows one row per notification still works.
	ItemsCount     int64  `json:"items_count,omitempty"`
	Unread         bool   `json:"unread"`
	SnoozeArrivals int64  `json:"snooze_arrivals,omitempty"`
	IssueStatusKey string `json:"issue_status_key,omitempty"`
	AssignedToMe   bool   `json:"assigned_to_me,omitempty"`
}

// InboxActionResult is the notification an action named and how many notifications it changed.
type InboxActionResult struct {
	InboxItemView
	Changed int64 `json:"changed"`
}

type IssueSnoozeResult struct {
	IssueID      uuid.UUID  `json:"issue_id"`
	SnoozedUntil *time.Time `json:"snoozed_until"`
	Changed      int64      `json:"changed"`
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
		Unread:                !row.ReadAt.Valid,
	}
}

func toInboxRowView(row db.ListInboxRowsRow) InboxItemView {
	view := toInboxItemView(enrichedInboxFields{
		ID: row.ID, WorkspaceID: row.WorkspaceID, UserID: row.UserID, IssueID: row.IssueID, Kind: row.Kind,
		Title: row.Title, Body: row.Body, ActorType: row.ActorType, ActorID: row.ActorID, Details: row.Details,
		ReadAt: row.ReadAt, ArchivedAt: row.ArchivedAt, SnoozedUntil: row.SnoozedUntil, ReturnedAt: row.ReturnedAt,
		CreatedAt: row.CreatedAt, IssueIdentifier: row.IssueIdentifier, IssueTitle: row.IssueTitle,
		OnBehalfOfUserID: row.OnBehalfOfUserID, CreationAgentName: row.CreationAgentName,
		CreationRequesterName: row.CreationRequesterName, SubscribedByAgent: row.SubscribedByAgent,
		Subscribed: row.Subscribed, ActorName: row.ActorName,
	})
	view.ItemsCount = row.ItemsCount
	view.Unread = row.Unread
	view.SnoozeArrivals = row.SnoozeArrivals
	view.IssueStatusKey = row.IssueStatusKey
	view.AssignedToMe = row.AssignedToMe
	// Older clients read the row's unread state from read_at.
	if row.Unread {
		view.ReadAt = nil
	}
	return view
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
	if in.IssueID != nil && s.pool != nil {
		err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			q := s.q.WithTx(tx)
			if in.DeliveryCommentID != nil || in.DeliveryRunID != nil {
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
			}
			var createErr error
			row, createErr = q.CreateInboxItem(ctx, params)
			if createErr != nil {
				return createErr
			}
			return applyInboxSnooze(ctx, q, row, params.CreatedAt)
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

type issueHandling int

const (
	handledByFinishing issueHandling = iota
	handledByStartingAgent
)

// archiveHandledIssueInboxTx archives the notifications a member has about an issue they handled, when their
// auto-archive setting covers that way of handling it, and everyone's failed-run notices when failedRuns is set.
func archiveHandledIssueInboxTx(ctx context.Context, q *db.Queries, wsID, issueID uuid.UUID, member *uuid.UUID, how issueHandling, failedRuns bool, now time.Time) error {
	if member != nil {
		user, err := q.GetUserByID(ctx, *member)
		if err != nil {
			return fmt.Errorf("read auto-archive setting: %w", err)
		}
		level := decodeNotificationPreferences(user.NotificationPreferences).AutoArchive
		if level == AutoArchiveNever || (level == AutoArchiveDone && how != handledByFinishing) {
			member = nil
		}
	}
	if member == nil && !failedRuns {
		return nil
	}
	users, err := q.ArchiveHandledIssueInboxItems(ctx, db.ArchiveHandledIssueInboxItemsParams{
		WorkspaceID: wsID, IssueID: pgconv.UUID(issueID), Now: pgconv.Timestamptz(now),
		ActingUserID: pgconv.UUIDPtr(member), FailedRuns: failedRuns,
	})
	if err != nil {
		return fmt.Errorf("archive handled issue inbox items: %w", err)
	}
	for _, userID := range users {
		noteInboxHint(ctx, wsID, userID)
	}
	return nil
}

// memberStartedRunKinds are the runs a member starts directly on an issue: a comment or quick action that
// addresses an agent, an assignment to an agent or squad, and a rerun.
var memberStartedRunKinds = map[string]bool{
	"assign": true, "mention": true, "reply": true, "squad_dispatch": true, "retry": true, "restart": true,
}

// inboxWakeKinds end a member's snooze on the issue: each asks the member to act now.
var inboxWakeKinds = map[string]bool{"issue_assigned": true, "review_requested": true, "run_failed": true}

func inboxWakesSnoozedIssue(kind string, details []byte) bool {
	if inboxWakeKinds[kind] {
		return true
	}
	if kind != "comment_mention" {
		return false
	}
	var flags struct {
		Mentioned bool `json:"mentioned"`
	}
	return json.Unmarshal(details, &flags) == nil && flags.Mentioned
}

// applyInboxSnooze keeps a new notification with its snoozed issue, or brings the issue back early.
func applyInboxSnooze(ctx context.Context, q *db.Queries, row db.InboxItem, now time.Time) error {
	if row.ID == uuid.Nil || !row.IssueID.Valid {
		return nil
	}
	if inboxWakesSnoozedIssue(row.Kind, row.Details) {
		if _, err := q.WakeInboxIssue(ctx, db.WakeInboxIssueParams{
			WorkspaceID: row.WorkspaceID, UserID: row.UserID, IssueID: row.IssueID, ID: row.ID, Now: pgconv.Timestamptz(now),
		}); err != nil {
			return fmt.Errorf("wake snoozed inbox issue: %w", err)
		}
		return nil
	}
	_, err := q.FollowInboxIssueSnooze(ctx, db.FollowInboxIssueSnoozeParams{
		WorkspaceID: row.WorkspaceID, UserID: row.UserID, IssueID: row.IssueID, ID: row.ID, Now: pgconv.Timestamptz(now),
	})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("keep notification with snoozed issue: %w", err)
	}
	return nil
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
			if detail, ok := in.Details["repeated_failure"].(RepeatedFailureDetail); ok {
				in.Body += "\n" + detail.describe(preference)
			}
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
	nowTS := pgconv.Timestamptz(s.now())
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		rows, err := q.ListInboxRows(ctx, db.ListInboxRowsParams{WorkspaceID: wsID, UserID: userID, Tab: tab, Now: nowTS, PageSize: limit})
		if err != nil {
			return fmt.Errorf("list inbox rows: %w", err)
		}
		items := make([]InboxItemView, 0, len(rows))
		for _, r := range rows {
			items = append(items, toInboxRowView(r))
		}
		count, err := q.GetInboxCount(ctx, db.GetInboxCountParams{WorkspaceID: wsID, UserID: userID, Now: nowTS})
		if err != nil {
			return fmt.Errorf("count unread inbox rows: %w", err)
		}
		out = InboxListResult{Items: items, UnreadCount: count.UnreadCount}
		return nil
	})
	return out, err
}

// mutateItem applies an action to the member's notifications on the named notification's issue in its tab.
func (s *InboxService) mutateItem(ctx context.Context, wsID, userID, id uuid.UUID, mutate func(*db.Queries, pgtype.Timestamptz) (int64, error)) (InboxActionResult, error) {
	var out InboxActionResult
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		changed, err := mutate(q, pgconv.Timestamptz(s.now()))
		if err != nil {
			return err
		}
		row, err := q.GetInboxItemEnriched(ctx, db.GetInboxItemEnrichedParams{WorkspaceID: wsID, UserID: userID, ID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrInboxItemNotFound
		}
		if err != nil {
			return fmt.Errorf("read inbox item: %w", err)
		}
		out = InboxActionResult{InboxItemView: toInboxItemView(enrichedInboxFields(row)), Changed: changed}
		return nil
	})
	if err == nil && out.Changed > 0 {
		s.publishInboxChanged(wsID, userID, Actor{Type: ActorMember, ID: userID})
	}
	return out, err
}

func (s *InboxService) Count(ctx context.Context, wsID, userID uuid.UUID) (InboxCount, error) {
	row, err := s.q.GetInboxCount(ctx, db.GetInboxCountParams{WorkspaceID: wsID, UserID: userID, Now: pgconv.Timestamptz(s.now())})
	if err != nil {
		return InboxCount{}, fmt.Errorf("count unread inbox items: %w", err)
	}
	return InboxCount{UnreadCount: row.UnreadCount, NextSnoozeWakeAt: pgconv.PtrTimestamptz(row.NextSnoozeWakeAt)}, nil
}

func (s *InboxService) MarkRead(ctx context.Context, wsID, userID, id uuid.UUID) (InboxActionResult, error) {
	return s.mutateItem(ctx, wsID, userID, id, func(q *db.Queries, now pgtype.Timestamptz) (int64, error) {
		return q.MarkInboxGroupRead(ctx, db.MarkInboxGroupReadParams{Now: now, WorkspaceID: wsID, UserID: userID, ID: id})
	})
}

func (s *InboxService) MarkUnread(ctx context.Context, wsID, userID, id uuid.UUID) (InboxActionResult, error) {
	return s.mutateItem(ctx, wsID, userID, id, func(q *db.Queries, now pgtype.Timestamptz) (int64, error) {
		return q.MarkInboxGroupUnread(ctx, db.MarkInboxGroupUnreadParams{Now: now, WorkspaceID: wsID, UserID: userID, ID: id})
	})
}

func (s *InboxService) Archive(ctx context.Context, wsID, userID, id uuid.UUID) (InboxActionResult, error) {
	return s.mutateItem(ctx, wsID, userID, id, func(q *db.Queries, now pgtype.Timestamptz) (int64, error) {
		return q.ArchiveInboxGroup(ctx, db.ArchiveInboxGroupParams{Now: now, WorkspaceID: wsID, UserID: userID, ID: id})
	})
}

func (s *InboxService) Unarchive(ctx context.Context, wsID, userID, id uuid.UUID) (InboxActionResult, error) {
	return s.mutateItem(ctx, wsID, userID, id, func(q *db.Queries, now pgtype.Timestamptz) (int64, error) {
		return q.UnarchiveInboxGroup(ctx, db.UnarchiveInboxGroupParams{Now: now, WorkspaceID: wsID, UserID: userID, ID: id})
	})
}

func (s *InboxService) Snooze(ctx context.Context, wsID, userID, id uuid.UUID, until time.Time) (InboxActionResult, error) {
	now := s.now()
	if !until.After(now) {
		return InboxActionResult{}, ErrValidation{Field: "until", Message: "until must be a future timestamp"}
	}
	if until.Sub(now) > MaxInboxSnooze {
		return InboxActionResult{}, ErrValidation{Field: "until", Message: "until must be within one year"}
	}
	return s.mutateItem(ctx, wsID, userID, id, func(q *db.Queries, now pgtype.Timestamptz) (int64, error) {
		return q.SnoozeInboxGroup(ctx, db.SnoozeInboxGroupParams{Until: pgconv.Timestamptz(until.UTC()), Now: now, WorkspaceID: wsID, UserID: userID, ID: id})
	})
}

func (s *InboxService) Unsnooze(ctx context.Context, wsID, userID, id uuid.UUID) (InboxActionResult, error) {
	return s.mutateItem(ctx, wsID, userID, id, func(q *db.Queries, now pgtype.Timestamptz) (int64, error) {
		return q.UnsnoozeInboxGroup(ctx, db.UnsnoozeInboxGroupParams{Now: now, WorkspaceID: wsID, UserID: userID, ID: id})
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

// ArchiveAll archives the listed rows that are still the caller's and still in the given tab, with the
// other notifications of their issues in that tab. The returned row count is at most the number listed.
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
	archived, err := s.q.ArchiveInboxRows(ctx, db.ArchiveInboxRowsParams{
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

func (s *InboxService) SnoozeIssue(ctx context.Context, wsID, userID uuid.UUID, issueRef string, until time.Time) (IssueSnoozeResult, error) {
	if _, ok := RunPrincipalFrom(ctx); ok {
		return IssueSnoozeResult{}, ErrRunForbidden
	}
	now := s.now()
	if !until.After(now) {
		return IssueSnoozeResult{}, ErrValidation{Field: "until", Message: "until must be a future timestamp"}
	}
	if until.Sub(now) > MaxInboxSnooze {
		return IssueSnoozeResult{}, ErrValidation{Field: "until", Message: "until must be within one year"}
	}

	untilUTC := until.UTC()
	untilTS := pgconv.Timestamptz(untilUTC)
	var out IssueSnoozeResult
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if _, err := q.LockPinMember(ctx, db.LockPinMemberParams{WorkspaceID: wsID, UserID: userID}); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrIssueNotFound
			}
			return fmt.Errorf("lock member for issue snooze: %w", err)
		}
		if err := lockIssueWorkspaceShare(ctx, q, wsID); err != nil {
			return err
		}
		ws, err := issueWorkspace(ctx, q, wsID)
		if err != nil {
			return err
		}
		issue, err := LoadIssue(ctx, q, ws, issueRef)
		if err != nil {
			return err
		}
		lockedIssue, err := q.LockIssueForWrite(ctx, db.LockIssueForWriteParams{WorkspaceID: wsID, ID: issue.ID})
		if err != nil {
			return issueLookupError("lock issue for snooze", err)
		}
		if _, err := LoadIssue(ctx, q, ws, lockedIssue.ID.String()); err != nil {
			return err
		}

		changed, err := q.SnoozeIssueInboxItems(ctx, db.SnoozeIssueInboxItemsParams{
			WorkspaceID: wsID,
			UserID:      userID,
			IssueID:     pgconv.UUID(lockedIssue.ID),
			Until:       untilTS,
		})
		if err != nil {
			return fmt.Errorf("snooze issue inbox items: %w", err)
		}
		if changed == 0 {
			pref, err := memberInterfaceLanguage(ctx, q, wsID, userID)
			if err != nil {
				return err
			}
			ident := FormatIssueIdentifier(ws.IssuePrefix, lockedIssue.Number)
			title := truncateInboxText(inboxIssueTitle(pref, "issue_reminder", ident, lockedIssue.Title), 200)
			if title == "" {
				title = "issue_reminder"
			}
			reused, err := q.ReuseArchivedIssueReminder(ctx, db.ReuseArchivedIssueReminderParams{
				WorkspaceID: wsID,
				UserID:      userID,
				IssueID:     pgconv.UUID(lockedIssue.ID),
				Title:       title,
				Until:       untilTS,
			})
			if err != nil {
				return fmt.Errorf("reuse archived issue reminder: %w", err)
			}
			if reused > 0 {
				changed = reused
			} else {
				if _, err := q.CreateSnoozedIssueReminder(ctx, db.CreateSnoozedIssueReminderParams{
					WorkspaceID: wsID,
					UserID:      userID,
					IssueID:     pgconv.UUID(lockedIssue.ID),
					Title:       title,
					Until:       untilTS,
					Now:         s.now(),
				}); err != nil {
					return fmt.Errorf("create snoozed issue reminder: %w", err)
				}
				changed = 1
			}
		}
		out = IssueSnoozeResult{
			IssueID:      lockedIssue.ID,
			SnoozedUntil: &untilUTC,
			Changed:      changed,
		}
		return nil
	})
	if err != nil {
		return IssueSnoozeResult{}, err
	}
	s.publishInboxChanged(wsID, userID, Actor{Type: ActorMember, ID: userID})
	return out, nil
}

func (s *InboxService) UnsnoozeIssue(ctx context.Context, wsID, userID uuid.UUID, issueRef string) (IssueSnoozeResult, error) {
	if _, ok := RunPrincipalFrom(ctx); ok {
		return IssueSnoozeResult{}, ErrRunForbidden
	}
	var out IssueSnoozeResult
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if _, err := q.LockPinMember(ctx, db.LockPinMemberParams{WorkspaceID: wsID, UserID: userID}); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrIssueNotFound
			}
			return fmt.Errorf("lock member for issue unsnooze: %w", err)
		}
		if err := lockIssueWorkspaceShare(ctx, q, wsID); err != nil {
			return err
		}
		ws, err := issueWorkspace(ctx, q, wsID)
		if err != nil {
			return err
		}
		issue, err := LoadIssue(ctx, q, ws, issueRef)
		if err != nil {
			return err
		}
		lockedIssue, err := q.LockIssueForWrite(ctx, db.LockIssueForWriteParams{WorkspaceID: wsID, ID: issue.ID})
		if err != nil {
			return issueLookupError("lock issue for unsnooze", err)
		}
		if _, err := LoadIssue(ctx, q, ws, lockedIssue.ID.String()); err != nil {
			return err
		}
		changed, err := q.UnsnoozeIssueInboxItems(ctx, db.UnsnoozeIssueInboxItemsParams{
			WorkspaceID: wsID,
			UserID:      userID,
			IssueID:     pgconv.UUID(lockedIssue.ID),
			Now:         pgconv.Timestamptz(s.now()),
		})
		if err != nil {
			return fmt.Errorf("unsnooze issue inbox items: %w", err)
		}
		out = IssueSnoozeResult{
			IssueID:      lockedIssue.ID,
			SnoozedUntil: nil,
			Changed:      changed,
		}
		return nil
	})
	if err != nil {
		return IssueSnoozeResult{}, err
	}
	if out.Changed > 0 {
		s.publishInboxChanged(wsID, userID, Actor{Type: ActorMember, ID: userID})
	}
	return out, nil
}
