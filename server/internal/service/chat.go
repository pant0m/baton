package service

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"baton/server/pkg/assist"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
	"baton/server/pkg/protocol"
)

var (
	ErrChatForbidden         = errors.New("only the chat owner or a workspace admin can manage a shared chat")
	ErrChatNotFound          = errors.New("chat not found")
	ErrChatArchived          = errors.New("chat is archived")
	ErrClientOpConflict      = errors.New("client operation ID was already used with a different payload")
	ErrBusyRunsRequireAction = errors.New("busy runs require an action")
	ErrBusyRunStateChanged   = errors.New("busy run state changed")
	ErrRunNotSteerable       = errors.New("run is not steerable")
)

type BusyRunAction struct {
	Action      string     `json:"action"`
	TargetRunID *uuid.UUID `json:"target_run_id,omitempty"`
}

type BusyRecipient struct {
	AgentID   uuid.UUID `json:"agent_id"`
	AgentName string    `json:"agent_name"`
	RunID     uuid.UUID `json:"run_id"`
	Status    string    `json:"status"`
	Steerable bool      `json:"steerable"`
	// EngineSteerable is false when the run's runtime can never take input during a run,
	// as opposed to a run whose session is not ready for it yet.
	EngineSteerable bool `json:"engine_steerable"`
}

type BusyRunError struct {
	Cause          error           `json:"-"`
	BusyRecipients []BusyRecipient `json:"busy_recipients"`
}

func (e *BusyRunError) Error() string { return e.Cause.Error() }
func (e *BusyRunError) Unwrap() error { return e.Cause }

func busyRecipient(ctx context.Context, q *db.Queries, agent db.Agent, run db.Run) (BusyRecipient, error) {
	rec := BusyRecipient{AgentID: agent.ID, AgentName: agent.Name, RunID: run.ID, Status: run.Status,
		Steerable: run.Steerable, EngineSteerable: true}
	// A run already taking input proves its engine can, whatever an older daemon registered.
	if run.Steerable || !run.RuntimeID.Valid {
		return rec, nil
	}
	// An unlocked read: the capability only words the explanation and never gates a write.
	runtime, err := q.GetRuntime(ctx, db.GetRuntimeParams{WorkspaceID: run.WorkspaceID, ID: run.RuntimeID.Bytes})
	if errors.Is(err, pgx.ErrNoRows) {
		return rec, nil
	}
	if err != nil {
		return rec, fmt.Errorf("read runtime capabilities for busy run: %w", err)
	}
	rec.EngineSteerable = parseRuntimeCapabilities(runtime.Capabilities).MidRunInput
	return rec, nil
}

type ChatService struct {
	eventSource
	pool      *pgxpool.Pool
	queries   *db.Queries
	now       func() time.Time
	masterKey []byte
	assist        *assist.Client
	assistPending sync.Map // uuid.UUID (reply message ID) -> struct{}
	Runs          *RunService
}

func NewChatService(pool *pgxpool.Pool, queries *db.Queries, now func() time.Time, runs ...*RunService) *ChatService {
	s := &ChatService{pool: pool, queries: queries, now: now}
	if len(runs) > 0 {
		s.Runs = runs[0]
	}
	return s
}

func (s *ChatService) SetMasterKey(secret []byte) {
	s.masterKey = slices.Clone(secret)
}

const (
	ChatVisibilityPrivate   = "private"
	ChatVisibilityWorkspace = "workspace"
)

// A distinct pointer keeps an explicitly shared chat separate from a missing audience.
var sharedChatAudience = new(uuid.UUID)

func chatAudience(chat db.Chat) *uuid.UUID {
	if chat.DocID.Valid {
		return new(uuid.UUID)
	}
	if chat.Visibility == ChatVisibilityWorkspace {
		return sharedChatAudience
	}
	return &chat.OwnerUserID
}

func chatMember(ctx context.Context, q *db.Queries, ws, userID uuid.UUID) (db.Member, error) {
	member, err := q.GetMember(ctx, db.GetMemberParams{WorkspaceID: ws, UserID: userID})
	return member, chatLookupError(err)
}

func lockMemberChat(ctx context.Context, q *db.Queries, ws, userID, id uuid.UUID) (db.Chat, db.Member, error) {
	member, err := chatMember(ctx, q, ws, userID)
	if err != nil {
		return db.Chat{}, db.Member{}, err
	}
	chat, err := q.LockChat(ctx, db.LockChatParams{WorkspaceID: ws, OwnerUserID: userID, ID: id})
	return chat, member, chatLookupError(err)
}

func canManageChat(chat db.Chat, member db.Member) bool {
	return chat.OwnerUserID == member.UserID || (chat.Visibility == ChatVisibilityWorkspace && CanAdministerWorkspace(member.Role))
}

func validateChatVisibility(visibility string) error {
	if visibility != ChatVisibilityPrivate && visibility != ChatVisibilityWorkspace {
		return ErrValidation{Field: "visibility", Message: "visibility must be private or workspace"}
	}
	return nil
}

type ChatListInput struct {
	Visibility      string
	IncludeArchived bool
	Limit           int32
	Cursor          string
}

type chatCursor struct {
	WorkspaceID, OwnerUserID, ID uuid.UUID
	UpdatedAt                    time.Time
	PinnedAt                     *time.Time
}

func (s *ChatService) List(ctx context.Context, ws, userID uuid.UUID, in ChatListInput) ([]db.ListChatsRow, *string, error) {
	limit, err := chatPageSize(in.Limit, 50)
	if err != nil {
		return nil, nil, err
	}
	visibility := in.Visibility
	if visibility == "all" {
		visibility = ""
	}
	if visibility != "" {
		if err := validateChatVisibility(visibility); err != nil {
			return nil, nil, err
		}
	}
	if _, err := chatMember(ctx, s.queries, ws, userID); err != nil {
		return nil, nil, err
	}
	p := db.ListChatsParams{WorkspaceID: ws, VisibilityFilter: visibility, OwnerUserID: userID, IncludeArchived: in.IncludeArchived, PageSize: limit + 1}
	if in.Cursor != "" {
		var c chatCursor
		raw, err := base64.RawURLEncoding.DecodeString(in.Cursor)
		if err != nil || json.Unmarshal(raw, &c) != nil || c.WorkspaceID != ws || c.OwnerUserID != userID || c.ID == uuid.Nil || c.UpdatedAt.IsZero() {
			return nil, nil, ErrValidation{Field: "cursor", Message: "invalid chat cursor"}
		}
		p.HasCursor, p.AfterUpdatedAt, p.AfterID = true, c.UpdatedAt, c.ID
		p.AfterPinnedAt = pgconv.TimestamptzPtr(c.PinnedAt)
	}
	rows, err := s.queries.ListChats(ctx, p)
	if err != nil || len(rows) <= int(limit) {
		return rows, nil, err
	}
	rows = rows[:limit]
	last := rows[len(rows)-1]
	raw, err := json.Marshal(chatCursor{
		WorkspaceID: ws, OwnerUserID: userID, ID: last.Chat.ID, UpdatedAt: last.Chat.UpdatedAt,
		PinnedAt: pgconv.PtrTimestamptz(last.PinnedAt),
	})
	if err != nil {
		return nil, nil, fmt.Errorf("encode chat cursor: %w", err)
	}
	return rows, new(base64.RawURLEncoding.EncodeToString(raw)), nil
}

func chatPageSize(limit, defaultSize int32) (int32, error) {
	if limit == 0 {
		return defaultSize, nil
	}
	if limit < 1 || limit > 200 {
		return 0, ErrValidation{Field: "limit", Message: "expected a limit from 1 to 200"}
	}
	return limit, nil
}

type CreateChatInput struct {
	AgentID                uuid.UUID `json:"agent_id"`
	Title                  string    `json:"title"`
	Visibility             string    `json:"visibility"`
	AutoMode               bool      `json:"auto_mode"`
	issueCreation          bool
	issueCreationProjectID pgtype.UUID
}

func chatTitle(title string) (string, error) {
	title = strings.TrimSpace(title)
	if !utf8.ValidString(title) || utf8.RuneCountInString(title) > 200 || strings.ContainsFunc(title, unicode.IsControl) {
		return "", ErrValidation{Field: "title", Message: "expected at most 200 characters without controls"}
	}
	return title, nil
}

func (s *ChatService) Create(ctx context.Context, ws, userID uuid.UUID, in CreateChatInput) (db.Chat, error) {
	var chat db.Chat
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if _, err := q.LockActiveWorkspaceForShare(ctx, ws); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNotMember
			}
			return fmt.Errorf("lock chat workspace: %w", err)
		}
		var err error
		chat, _, err = s.createChat(ctx, q, ws, userID, in)
		return err
	})
	if err == nil {
		s.publishChat(chat, userID)
	}
	return chat, err
}

func (s *ChatService) createChat(ctx context.Context, q *db.Queries, ws, userID uuid.UUID, in CreateChatInput) (db.Chat, db.Agent, error) {
	title, err := chatTitle(in.Title)
	if err != nil {
		return db.Chat{}, db.Agent{}, err
	}
	if in.Visibility == "" {
		in.Visibility = ChatVisibilityPrivate
	}
	if err := validateChatVisibility(in.Visibility); err != nil {
		return db.Chat{}, db.Agent{}, err
	}
	member, err := isIssueMember(ctx, q, ws, userID)
	if err != nil {
		return db.Chat{}, db.Agent{}, err
	}
	if !member {
		return db.Chat{}, db.Agent{}, ErrChatNotFound
	}
	agent, err := q.LockAgentForRun(ctx, db.LockAgentForRunParams{WorkspaceID: ws, ID: in.AgentID})
	if errors.Is(err, pgx.ErrNoRows) || agent.ArchivedAt.Valid {
		return db.Chat{}, db.Agent{}, ErrValidation{Field: "agent_id", Message: "agent must be active in this workspace"}
	}
	if err != nil {
		return db.Chat{}, db.Agent{}, err
	}
	if err := requireAgentAccess(ctx, q, agent, agentRequester(ctx, Actor{Type: ActorMember, ID: userID}), ErrValidation{Field: "agent_id", Message: "agent must be active in this workspace"}); err != nil {
		return db.Chat{}, db.Agent{}, err
	}
	if agent.Visibility != AgentVisibilityWorkspace && in.Visibility != ChatVisibilityPrivate {
		return db.Chat{}, db.Agent{}, ErrValidation{Field: "visibility", Message: "shared conversations require a workspace-visible agent"}
	}
	chat, err := q.CreateChat(ctx, db.CreateChatParams{
		WorkspaceID: ws, OwnerUserID: userID, AgentID: agent.ID, Title: title, Visibility: in.Visibility,
		AutoMode: in.AutoMode, CreatedAt: s.now(), IssueCreation: in.issueCreation, IssueCreationProjectID: in.issueCreationProjectID,
		TitleIsAutomatic: title == "",
	})
	return chat, agent, err
}

type ChatGetInput struct {
	Limit         int32
	BeforeTurnSeq *int64
}

type ChatIssueReceipt struct {
	IssueID        *uuid.UUID `json:"issue_id"`
	DeletedIssueID *uuid.UUID `json:"deleted_issue_id,omitempty"`
}

// IssueReceipt also works for older, paginated messages in an accessible chat.
func (s *ChatService) IssueReceipt(ctx context.Context, ws, userID, chatID, messageID uuid.UUID) (ChatIssueReceipt, error) {
	if _, err := chatMember(ctx, s.queries, ws, userID); err != nil {
		return ChatIssueReceipt{}, err
	}
	receipt, err := s.queries.GetOwnedChatIssueReceipt(ctx, db.GetOwnedChatIssueReceiptParams{WorkspaceID: ws, OwnerUserID: userID, ChatID: chatID, MessageID: messageID})
	if err != nil {
		return ChatIssueReceipt{}, chatLookupError(err)
	}
	if receipt.IssueDeleted {
		return ChatIssueReceipt{DeletedIssueID: pgconv.PtrUUID(receipt.PublishedIssueID)}, nil
	}
	return ChatIssueReceipt{IssueID: pgconv.PtrUUID(receipt.PublishedIssueID)}, nil
}

type ChatDraftRecovery struct {
	RunID uuid.UUID `json:"run_id"`
	Body  string    `json:"body"`
}

type ChatRunSummary struct {
	ID          uuid.UUID  `json:"id"`
	Status      string     `json:"status"`
	TriggerKind string     `json:"trigger_kind"`
	CreatedAt   time.Time  `json:"created_at"`
	StartedAt   *time.Time `json:"started_at"`
	FinishedAt  *time.Time `json:"finished_at"`
	DurationMS  *int64     `json:"duration_ms"`
	TotalTokens int64      `json:"total_tokens"`
	CostUSD     *float64   `json:"cost_usd"`
	ToolCount   int64      `json:"tool_count"`
	// Set when an owner or admin deleted the run's event log.
	TranscriptPurgedAt *time.Time `json:"transcript_purged_at"`
}

type ChatDetail struct {
	Chat                 db.Chat
	PendingWakeups       int64
	Messages             []db.ChatMessage
	UnreadMessageID      *uuid.UUID
	MessageAttachments   map[uuid.UUID][]db.Attachment
	DraftAttachments     []db.Attachment
	ActiveRun            *db.Run
	QueuedRuns           []db.Run
	RunSummaries         []ChatRunSummary
	PendingDraftRecovery *ChatDraftRecovery
	NextBeforeTurnSeq    *int64
}

func (s *ChatService) Get(ctx context.Context, ws, userID, id uuid.UUID, in ChatGetInput) (ChatDetail, error) {
	var out ChatDetail
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if _, err := chatMember(ctx, q, ws, userID); err != nil {
			return err
		}
		chat, err := q.GetChat(ctx, db.GetChatParams{WorkspaceID: ws, OwnerUserID: userID, ID: id})
		if err != nil {
			return chatLookupError(err)
		}
		out.Chat = chat
		if in.BeforeTurnSeq == nil && !chat.DocID.Valid {
			unreadID, err := q.LatestUnreadChatReply(ctx, db.LatestUnreadChatReplyParams{WorkspaceID: ws, ChatID: id, UserID: userID})
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("find latest unread chat reply: %w", err)
			}
			if err == nil {
				out.UnreadMessageID = &unreadID
			}
		}
		out.PendingWakeups, err = q.CountPendingChatWakeups(ctx, db.CountPendingChatWakeupsParams{WorkspaceID: ws, ChatID: id})
		if err != nil {
			return fmt.Errorf("count pending chat wakeups: %w", err)
		}
		limit, err := chatPageSize(in.Limit, 100)
		if err != nil {
			return err
		}
		var before pgtype.Int8
		if in.BeforeTurnSeq != nil {
			if *in.BeforeTurnSeq <= 0 {
				return ErrValidation{Field: "before_turn_seq", Message: "expected a positive turn sequence"}
			}
			before = pgconv.Int8(*in.BeforeTurnSeq)
		}
		out.Messages, out.NextBeforeTurnSeq, err = listChatTurnPage(ctx, q, ws, userID, id, before, limit)
		if err != nil {
			return err
		}
		out.MessageAttachments, err = chatTurnAttachments(ctx, q, ws, id, out.Messages)
		if err != nil {
			return err
		}
		out.DraftAttachments, err = chatDraftAttachments(ctx, q, ws, id, userID)
		if err != nil {
			return err
		}
		runs, err := q.ListUnfinishedChatRuns(ctx, db.ListUnfinishedChatRunsParams{WorkspaceID: ws, ChatID: pgconv.UUID(id)})
		if err != nil {
			return err
		}
		out.QueuedRuns = []db.Run{}
		for _, run := range runs {
			if activeRun(run.Status) {
				out.ActiveRun = &run
			} else {
				out.QueuedRuns = append(out.QueuedRuns, run)
			}
		}
		out.RunSummaries = []ChatRunSummary{}
		seenRunIDs := make(map[uuid.UUID]struct{})
		runIDs := make([]uuid.UUID, 0, len(out.Messages)+1)
		addRunID := func(runID uuid.UUID) {
			if runID == uuid.Nil {
				return
			}
			if _, ok := seenRunIDs[runID]; ok {
				return
			}
			seenRunIDs[runID] = struct{}{}
			runIDs = append(runIDs, runID)
		}
		for _, msg := range out.Messages {
			if msg.RunID.Valid {
				addRunID(msg.RunID.Bytes)
			}
		}
		if out.ActiveRun != nil {
			addRunID(out.ActiveRun.ID)
		}
		if len(runIDs) > 0 {
			rows, err := q.ListRunSummariesByIDs(ctx, db.ListRunSummariesByIDsParams{
				WorkspaceID: ws,
				Ids:         runIDs,
			})
			if err != nil {
				return err
			}
			out.RunSummaries = make([]ChatRunSummary, 0, len(rows))
			for _, row := range rows {
				var durationMS *int64
				if row.StartedAt.Valid && row.FinishedAt.Valid {
					d := max(int64(0), row.FinishedAt.Time.Sub(row.StartedAt.Time).Milliseconds())
					durationMS = &d
				}
				out.RunSummaries = append(out.RunSummaries, ChatRunSummary{
					ID:          row.ID,
					Status:      row.Status,
					TriggerKind: row.TriggerKind,
					CreatedAt:   row.CreatedAt,
					StartedAt:   pgconv.PtrTimestamptz(row.StartedAt),
					FinishedAt:  pgconv.PtrTimestamptz(row.FinishedAt),
					DurationMS:  durationMS,
					TotalTokens: row.TotalTokens,
					CostUSD:     reportedCost(row.CostUsd, row.CostReportedRows),
					ToolCount:   row.ToolCount,
					TranscriptPurgedAt: pgconv.PtrTimestamptz(row.TranscriptPurgedAt),
				})
			}
		}
		out.PendingDraftRecovery, err = readDraftRecovery(chat)
		return err
	})
	return out, err
}

func listChatTurnPage(ctx context.Context, q *db.Queries, ws, userID, id uuid.UUID, before pgtype.Int8, limit int32) ([]db.ChatMessage, *int64, error) {
	messages := make([]db.ChatMessage, 0, limit)
	var turns int32
	var last int64
	for {
		rows, err := q.ListChatMessages(ctx, db.ListChatMessagesParams{WorkspaceID: ws, OwnerUserID: userID, ID: id, BeforeTurnSeq: before, PageSize: limit - turns + 1})
		if err != nil {
			return nil, nil, err
		}
		if len(rows) == 0 {
			break
		}
		for _, row := range rows {
			if row.TurnSeq != last {
				if turns == limit {
					slices.Reverse(messages)
					return messages, &last, nil
				}
				turns++
				last = row.TurnSeq
			}
			row.Body = NeutralDocMentions(row.Body)
			messages = append(messages, db.ChatMessage(row))
		}
		before = pgconv.Int8(last)
	}
	slices.Reverse(messages)
	return messages, nil, nil
}

type ChatHistoryMessageView struct {
	ID         uuid.UUID  `json:"id"`
	TurnSeq    int64      `json:"turn_seq"`
	Role       string     `json:"role"`
	AuthorType string     `json:"author_type"`
	AuthorID   uuid.UUID  `json:"author_id"`
	AuthorName string     `json:"author_name"`
	Body       string     `json:"body"`
	Status     string     `json:"status"`
	WakeupID   *uuid.UUID `json:"wakeup_id"`
	RunID      *uuid.UUID `json:"run_id"`
	CreatedAt  time.Time  `json:"created_at"`
}

type ChatHistoryPage struct {
	ChatID            uuid.UUID                `json:"chat_id"`
	Messages          []ChatHistoryMessageView `json:"messages"`
	NextBeforeTurnSeq *int64                   `json:"next_before_turn_seq"`
}

// ListMessages returns paginated chat history. Run tokens are strictly scoped to
// their own bound chat; members follow standard chat visibility rules.
func (s *ChatService) ListMessages(ctx context.Context, ws, userID, chatID uuid.UUID, in ChatGetInput) (ChatHistoryPage, error) {
	limit, err := chatPageSize(in.Limit, 50)
	if err != nil {
		return ChatHistoryPage{}, err
	}
	var before pgtype.Int8
	if in.BeforeTurnSeq != nil {
		if *in.BeforeTurnSeq <= 0 {
			return ChatHistoryPage{}, ErrValidation{Field: "before_turn_seq", Message: "expected a positive turn sequence"}
		}
		before = pgconv.Int8(*in.BeforeTurnSeq)
	}
	principal, fromRun := RunPrincipalFrom(ctx)
	if fromRun {
		if principal.WorkspaceID != ws {
			return ChatHistoryPage{}, runWorkspaceForbidden(principal.WorkspaceID)
		}
		if principal.Scope != "chat" || principal.ChatID != chatID {
			if principal.Scope == "chat" {
				return ChatHistoryPage{}, RunForbidden(fmt.Sprintf("run token is bound to chat %s and cannot read messages of chat %s", principal.ChatID, chatID))
			}
			return ChatHistoryPage{}, RunForbidden("issue-scoped run tokens cannot read private chat history; only a run on that chat may list its messages")
		}
	}
	out := ChatHistoryPage{ChatID: chatID, Messages: []ChatHistoryMessageView{}}
	err = pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		var rows []db.ChatMessage
		var next *int64
		if fromRun {
			if _, err := q.GetChatInternal(ctx, db.GetChatInternalParams{WorkspaceID: ws, ID: chatID}); err != nil {
				return chatLookupError(err)
			}
			rows, next, err = listChatTurnPageForRun(ctx, q, ws, chatID, before, limit)
			if err != nil {
				return err
			}
		} else {
			if _, err := chatMember(ctx, q, ws, userID); err != nil {
				return err
			}
			if _, err := q.GetChat(ctx, db.GetChatParams{WorkspaceID: ws, OwnerUserID: userID, ID: chatID}); err != nil {
				return chatLookupError(err)
			}
			rows, next, err = listChatTurnPage(ctx, q, ws, userID, chatID, before, limit)
			if err != nil {
				return err
			}
		}
		out.NextBeforeTurnSeq = next
		names := make(map[Actor]string)
		for _, row := range rows {
			key := Actor{Type: row.AuthorType, ID: row.AuthorID}
			name, ok := names[key]
			if !ok {
				name, err = runAuthorName(ctx, q, ws, row.AuthorType, row.AuthorID)
				if err != nil {
					return err
				}
				names[key] = name
			}
			out.Messages = append(out.Messages, ChatHistoryMessageView{
				ID:         row.ID,
				TurnSeq:    row.TurnSeq,
				Role:       row.Role,
				AuthorType: row.AuthorType,
				AuthorID:   row.AuthorID,
				AuthorName: name,
				Body:       NeutralDocMentions(row.Body),
				Status:     row.Status,
				WakeupID:   pgconv.PtrUUID(row.WakeupID),
				RunID:      pgconv.PtrUUID(row.RunID),
				CreatedAt:  row.CreatedAt,
			})
		}
		return nil
	})
	return out, err
}

func listChatTurnPageForRun(ctx context.Context, q *db.Queries, ws, id uuid.UUID, before pgtype.Int8, limit int32) ([]db.ChatMessage, *int64, error) {
	messages := make([]db.ChatMessage, 0, limit)
	var turns int32
	var last int64
	for {
		rows, err := q.ListChatMessagesForRun(ctx, db.ListChatMessagesForRunParams{
			WorkspaceID: ws, ChatID: id, BeforeTurnSeq: before, PageSize: limit - turns + 1,
		})
		if err != nil {
			return nil, nil, err
		}
		if len(rows) == 0 {
			break
		}
		for _, row := range rows {
			if row.TurnSeq != last {
				if turns == limit {
					slices.Reverse(messages)
					return messages, &last, nil
				}
				turns++
				last = row.TurnSeq
			}
			row.Body = NeutralDocMentions(row.Body)
			messages = append(messages, db.ChatMessage(row))
		}
		before = pgconv.Int8(last)
	}
	slices.Reverse(messages)
	return messages, nil, nil
}

func readDraftRecovery(chat db.Chat) (*ChatDraftRecovery, error) {
	if len(chat.PendingDraftRecovery) == 0 {
		return nil, nil
	}
	var draft *ChatDraftRecovery
	err := json.Unmarshal(chat.PendingDraftRecovery, &draft)
	if draft != nil {
		draft.Body = NeutralDocMentions(draft.Body)
	}
	return draft, err
}

func chatLookupError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrChatNotFound
	}
	return fmt.Errorf("read chat: %w", err)
}

func (s *ChatService) publishChat(chat db.Chat, userID uuid.UUID) {
	s.publishScoped(chat.WorkspaceID, Actor{Type: ActorMember, ID: userID}, chatAudience(chat), EventChatChanged, chat)
}

type UpdateChatInput struct {
	Title      *string `json:"title"`
	Visibility *string `json:"visibility"`
	AutoMode   *bool   `json:"auto_mode"`
}

func (s *ChatService) UpdateTitle(ctx context.Context, ws, userID, id uuid.UUID, title string) (db.Chat, error) {
	return s.Update(ctx, ws, userID, id, UpdateChatInput{Title: &title})
}

func (s *ChatService) Update(ctx context.Context, ws, userID, id uuid.UUID, in UpdateChatInput) (db.Chat, error) {
	var chat db.Chat
	var wasShared bool
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		current, member, err := lockMemberChat(ctx, q, ws, userID, id)
		if err != nil {
			return err
		}
		if in.Title == nil && in.Visibility == nil && in.AutoMode == nil {
			return ErrValidation{Field: "title", Message: "expected title, visibility, or auto_mode"}
		}
		if (in.Title != nil || in.Visibility != nil) && !canManageChat(current, member) {
			return ErrChatForbidden
		}
		wasShared = current.Visibility == ChatVisibilityWorkspace
		if in.Title != nil {
			current.Title, err = chatTitle(*in.Title)
			if err != nil {
				return err
			}
		}
		if in.Visibility != nil {
			if err := validateChatVisibility(*in.Visibility); err != nil {
				return err
			}
			if *in.Visibility == ChatVisibilityWorkspace {
				if current.IssueCreation {
					return ErrValidation{Field: "visibility", Message: "issue creation conversations must be private"}
				}
				agent, err := q.LockAgentForRun(ctx, db.LockAgentForRunParams{WorkspaceID: ws, ID: current.AgentID})
				if err != nil {
					return agentWriteError("lock chat agent for sharing", err)
				}
				if agent.Visibility != AgentVisibilityWorkspace {
					return ErrValidation{Field: "visibility", Message: "shared conversations require a workspace-visible agent"}
				}
			}
			current.Visibility = *in.Visibility
		}
		if in.AutoMode != nil {
			current.AutoMode = *in.AutoMode
		}
		chat, err = q.UpdateChatSettings(ctx, db.UpdateChatSettingsParams{
			WorkspaceID: ws, ID: id, ActorUserID: userID, CanManageShared: wasShared,
			Title: current.Title, Visibility: current.Visibility, AutoMode: current.AutoMode, UpdatedAt: s.now(), ManualTitle: in.Title != nil,
		})
		return chatLookupError(err)
	})
	if err == nil {
		if wasShared && chat.Visibility == ChatVisibilityPrivate {
			s.publishScoped(ws, Actor{Type: ActorMember, ID: userID}, sharedChatAudience, EventChatDeleted, chat.ID)
		}
		s.publishChat(chat, userID)
	}
	return chat, err
}

type SendChatMessageInput struct {
	imSource                     *imChatSource
	Body, ClientOpID, BusyAction string
	TargetRunID                  *uuid.UUID
	SkillSlug                    string
	ContextProjectID             *uuid.UUID
	AttachmentIDs                []uuid.UUID
}

type SendChatMessageResult struct {
	Message     db.ChatMessage
	Attachments []db.Attachment
	Run         *db.Run
	RunInput    *db.RunInput
	Replayed    bool
}

func clientOperationID(raw string) (pgtype.Text, error) {
	if raw == "" {
		return pgtype.Text{}, nil
	}
	id := strings.TrimSpace(raw)
	if id == "" || !utf8.ValidString(id) || utf8.RuneCountInString(id) > 64 || strings.ContainsFunc(id, unicode.IsControl) {
		return pgtype.Text{}, ErrValidation{Field: "client_op_id", Message: "expected 1 to 64 characters without controls"}
	}
	return pgconv.Text(id), nil
}

func (s *ChatService) SendMessage(ctx context.Context, ws, userID, id uuid.UUID, in SendChatMessageInput) (SendChatMessageResult, error) {
	var out SendChatMessageResult
	var chat db.Chat
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if in.imSource != nil {
			if err := in.imSource.claim(ctx, q, userID, s.now()); err != nil {
				return err
			}
		}
		var member db.Member
		var err error
		chat, member, err = lockMemberChat(ctx, q, ws, userID, id)
		if err != nil {
			return err
		}
		if in.imSource != nil && (member.Role == RoleGuest || chat.OwnerUserID != userID || chat.Visibility != ChatVisibilityPrivate || chat.AgentID != in.imSource.agentID) {
			return ErrMessagingChannelForbidden
		}
		var body string
		if len(in.AttachmentIDs) == 0 || strings.TrimSpace(strings.ReplaceAll(in.Body, "\x00", "")) != "" {
			body, err = validateCommentBody(in.Body)
			if err != nil {
				return err
			}
		}

		op, err := clientOperationID(in.ClientOpID)
		if err != nil {
			return err
		}
		if op.Valid {
			prior, err := q.GetChatMessageByClientOpID(ctx, db.GetChatMessageByClientOpIDParams{WorkspaceID: ws, ChatID: id, AuthorID: userID, ClientOpID: op})
			if err == nil {
				prior.Body = NeutralDocMentions(prior.Body)
				if prior.Body != body {
					return ErrClientOpConflict
				}
				out.Attachments, err = chatMessageAttachments(ctx, q, ws, id, []uuid.UUID{prior.ID})
				if err != nil {
					return err
				}
				if !prior.WithdrawnAt.Valid && !sameChatAttachments(out.Attachments, in.AttachmentIDs) {
					return ErrClientOpConflict
				}
				out.Message, out.Replayed = prior, true
				inputs, err := q.ListRunInputsByChatMessage(ctx, db.ListRunInputsByChatMessageParams{WorkspaceID: ws, SourceChatMessageID: pgconv.UUID(prior.ID)})
				if err != nil {
					return err
				}
				if len(inputs) > 0 {
					out.RunInput = &inputs[0]
				}
				target := prior.RunID
				if prior.SteeredRunID.Valid {
					target = prior.SteeredRunID
				}
				if target.Valid {
					run, err := q.GetChatRun(ctx, db.GetChatRunParams{WorkspaceID: ws, OwnerUserID: userID, ChatID: pgconv.UUID(id), ID: target.Bytes})
					if err != nil {
						return runLookupError(err)
					}
					if run.RetryOfRunID.Valid && !prior.SteeredRunID.Valid {
						run, err = q.GetChatRun(ctx, db.GetChatRunParams{WorkspaceID: ws, OwnerUserID: userID, ChatID: pgconv.UUID(id), ID: run.RetryOfRunID.Bytes})
						if err != nil {
							return runLookupError(err)
						}
					}
					out.Run = &run
				}

				return nil
			}
			if !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
		}
		if chat.ArchivedAt.Valid {
			return ErrChatArchived
		}
		if in.BusyAction != "" && in.BusyAction != "queue" && in.BusyAction != "steer" {
			return ErrValidation{Field: "busy_action", Message: "expected steer or queue"}
		}
		skillSlug := strings.TrimSpace(in.SkillSlug)
		if skillSlug != "" && (!utf8.ValidString(skillSlug) || utf8.RuneCountInString(skillSlug) > 128 || strings.ContainsFunc(skillSlug, unicode.IsControl)) {
			return ErrValidation{Field: "skill_slug", Message: "expected at most 128 characters without controls"}
		}
		if skillSlug != "" && in.BusyAction == "steer" {
			return ErrValidation{Field: "busy_action", Message: "a selected skill requires a new chat turn"}
		}
		if in.ContextProjectID != nil {
			if *in.ContextProjectID == uuid.Nil {
				return ErrValidation{Field: "context_project_id", Message: "project must belong to this workspace"}
			}
			if _, err := visibleProject(WithViewer(ctx, member.UserID, member.Role), q, ws, *in.ContextProjectID); err != nil {
				if errors.Is(err, ErrProjectNotFound) {
					return ErrValidation{Field: "context_project_id", Message: "project must belong to this workspace"}
				}
				return fmt.Errorf("validate context project: %w", err)
			}
		}
		out.Attachments, err = lockChatUploads(ctx, q, chat, userID, in.AttachmentIDs)
		if err != nil {
			return err
		}
		now := s.now()
		targetAgent, err := q.LockAgentForWrite(ctx, db.LockAgentForWriteParams{WorkspaceID: ws, ID: chat.AgentID})
		if err != nil {
			return agentWriteError("lock chat agent", err)
		}
		if err := requireAgentAccess(ctx, q, targetAgent, agentRequester(ctx, Actor{Type: ActorMember, ID: userID}), ErrChatForbidden); err != nil {
			return err
		}
		if targetAgent.ArchivedAt.Valid {
			return ErrAgentAlreadyArchived
		}
		runs, err := lockUnfinishedChatRuns(ctx, q, ws, id)
		if err != nil {
			return err
		}
		var active db.Run
		for _, r := range runs {
			if activeRun(r.Status) {
				active = r
				break
			}
		}
		busy := []BusyRecipient{}
		if active.ID != uuid.Nil {
			activeAgent := targetAgent
			if active.AgentID != targetAgent.ID {
				a, aErr := q.GetAgent(ctx, db.GetAgentParams{WorkspaceID: ws, ID: active.AgentID})
				if aErr != nil && !errors.Is(aErr, pgx.ErrNoRows) {
					return fmt.Errorf("read active chat run agent: %w", aErr)
				}
				if aErr == nil {
					activeAgent = a
				} else {
					activeAgent = db.Agent{ID: active.AgentID}
				}
			}
			rec, err := busyRecipient(ctx, q, activeAgent, active)
			if err != nil {
				return err
			}
			busy = append(busy, rec)
		}
		steer := in.BusyAction == "steer"
		switch {
		case steer && (active.ID == uuid.Nil || in.TargetRunID != nil && *in.TargetRunID != active.ID):
			return &BusyRunError{ErrBusyRunStateChanged, busy}
		case steer && (active.Status != "running" || !active.Steerable):
			return &BusyRunError{ErrRunNotSteerable, busy}
		case active.ID != uuid.Nil && in.BusyAction == "":
			return &BusyRunError{ErrBusyRunsRequireAction, busy}
		}
		params := db.InsertChatMessageParams{ClientOpID: op, CreatedAt: now}
		if steer {
			params.SteeredRunID = pgconv.UUID(active.ID)
		}
		out.Message, err = insertChatTurn(ctx, q, &chat, userID, body, params)
		if err != nil {
			return err
		}
		if len(out.Attachments) > 0 {
			if err := q.BindChatAttachments(ctx, db.BindChatAttachmentsParams{
				WorkspaceID: ws, ChatID: pgconv.UUID(id), ChatMessageID: pgconv.UUID(out.Message.ID), Ids: in.AttachmentIDs,
			}); err != nil {
				return fmt.Errorf("bind chat attachments: %w", err)
			}
		}
		if steer {
			input, err := q.InsertRunInput(ctx, db.InsertRunInputParams{WorkspaceID: ws, RunID: active.ID, Kind: "steer_chat", SourceChatMessageID: pgconv.UUID(out.Message.ID), AuthorType: ActorMember, AuthorID: userID, Body: body, Status: "pending", CreatedAt: now})
			if err != nil {
				return err
			}
			out.Run, out.RunInput = &active, &input
		} else {
			queued, err := enqueueChatMessage(ctx, q, chat, targetAgent, out.Message, "chat", now, skillSlug, in.ContextProjectID, Actor{Type: ActorMember, ID: userID})
			if err != nil {
				return err
			}
			out.Run = &queued
			out.Message.RunID = pgconv.UUID(queued.ID)
		}
		if chat.NextTurnSeq == 1 && chat.Title == "" {
			title := []rune(strings.Join(strings.Fields(strings.Map(func(r rune) rune {
				if unicode.IsControl(r) {
					return ' '
				}
				return r
			}, body)), " "))
			chat, err = q.UpdateChatSettings(ctx, db.UpdateChatSettingsParams{
				WorkspaceID: ws, ActorUserID: chat.OwnerUserID, ID: id, Title: string(title[:min(len(title), 80)]),
				Visibility: chat.Visibility, AutoMode: chat.AutoMode, UpdatedAt: now,
			})
			if err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return SendChatMessageResult{}, err
	}
	if !out.Replayed {
		s.publishSentMessage(chat, userID, out)
		if chat.NextTurnSeq == 1 && chat.TitleIsAutomatic && chat.Title != "" {
			s.startAssistTitle(ctx, chat, out.Message.Body)
		}
	}
	return out, nil
}

func insertChatTurn(ctx context.Context, q *db.Queries, chat *db.Chat, userID uuid.UUID, body string, params db.InsertChatMessageParams) (db.ChatMessage, error) {
	seq, err := q.NextChatTurnSeq(ctx, db.NextChatTurnSeqParams{
		WorkspaceID: chat.WorkspaceID, OwnerUserID: chat.OwnerUserID, ID: chat.ID, UpdatedAt: params.CreatedAt,
	})
	if err != nil {
		return db.ChatMessage{}, err
	}
	chat.NextTurnSeq, chat.UpdatedAt = seq, params.CreatedAt
	params.WorkspaceID, params.ChatID, params.TurnSeq = chat.WorkspaceID, chat.ID, seq
	params.Role, params.AuthorType, params.AuthorID = "user", ActorMember, userID
	params.Body, params.Status = body, "committed"
	return q.InsertChatMessage(ctx, params)
}

// startChat shares the normal create and send paths for a fresh chat in the caller's transaction.
func (s *ChatService) startChat(ctx context.Context, q *db.Queries, ws, userID uuid.UUID, in CreateChatInput, prompt string) (db.Chat, SendChatMessageResult, error) {
	body, err := validateCommentBody(prompt)
	if err != nil {
		return db.Chat{}, SendChatMessageResult{}, err
	}
	chat, agent, err := s.createChat(ctx, q, ws, userID, in)
	if err != nil {
		return db.Chat{}, SendChatMessageResult{}, err
	}
	now := s.now()
	message, err := insertChatTurn(ctx, q, &chat, userID, body, db.InsertChatMessageParams{CreatedAt: now})
	if err != nil {
		return db.Chat{}, SendChatMessageResult{}, err
	}
	run, err := enqueueChatMessage(ctx, q, chat, agent, message, "chat", now, "", nil, Actor{Type: ActorMember, ID: userID})
	if err != nil {
		return db.Chat{}, SendChatMessageResult{}, err
	}
	message.RunID = pgconv.UUID(run.ID)
	return chat, SendChatMessageResult{Message: message, Run: &run}, nil
}

func (s *ChatService) publishSentMessage(chat db.Chat, userID uuid.UUID, out SendChatMessageResult) {
	ws, actor, audience := chat.WorkspaceID, Actor{Type: ActorMember, ID: userID}, chatAudience(chat)
	s.publishChat(chat, userID)
	s.publishScoped(ws, actor, audience, EventChatMessageChanged, out.Message)
	if out.RunInput != nil {
		s.Runs.publishRunInput(actor, *out.Run, *out.RunInput, audience)
		delivery := *out.RunInput
		delivery.Body = protocol.AppendAttachmentInstructions(delivery.Body, attachmentSnapshots(out.Attachments))
		s.Runs.notifySteer(*out.Run, delivery)
	} else {
		s.Runs.publishQueued(actor, *out.Run, audience)
	}
}

type chatTriggerContext struct {
	UserMessageID    uuid.UUID  `json:"user_message_id"`
	TurnSeq          int64      `json:"turn_seq"`
	SkillSlug        string     `json:"skill_slug,omitempty"`
	ContextProjectID *uuid.UUID `json:"context_project_id,omitempty"`
	AutopilotID      *uuid.UUID `json:"autopilot_id,omitempty"`
	AutopilotName    string     `json:"autopilot_name,omitempty"`
}

func enqueueChatMessage(ctx context.Context, q *db.Queries, chat db.Chat, agent db.Agent, msg db.ChatMessage, kind string, now time.Time, skillSlug string, contextProjectID *uuid.UUID, triggeredBy Actor) (db.Run, error) {
	return enqueueChatMessageWithContext(ctx, q, chat, agent, msg, kind, now, chatTriggerContext{
		UserMessageID:    msg.ID,
		TurnSeq:          msg.TurnSeq,
		SkillSlug:        skillSlug,
		ContextProjectID: contextProjectID,
	}, triggeredBy)
}

func enqueueChatMessageWithContext(ctx context.Context, q *db.Queries, chat db.Chat, agent db.Agent, msg db.ChatMessage, kind string, now time.Time, triggerCtx chatTriggerContext, triggeredBy Actor) (db.Run, error) {
	payload, err := json.Marshal(triggerCtx)
	if err != nil {
		return db.Run{}, err
	}
	run, err := enqueueRun(ctx, q, db.EnqueueRunParams{
		WorkspaceID: chat.WorkspaceID, ChatID: pgconv.UUID(chat.ID), ChatTurnSeq: pgconv.Int8(msg.TurnSeq),
		AgentID: agent.ID, RuntimeID: agent.RuntimeID, TriggerKind: kind, TriggerContext: payload, WakeupID: msg.WakeupID,
		TriggeredByType: triggeredBy.Type, TriggeredByID: triggeredBy.ID, RunMode: "rpc", Attempt: 1, CreatedAt: now,
	})
	if err != nil {
		return db.Run{}, err
	}
	_, err = q.SetChatMessageRun(ctx, db.SetChatMessageRunParams{WorkspaceID: chat.WorkspaceID, ChatID: chat.ID, ID: msg.ID, RunID: pgconv.UUID(run.ID), UpdatedAt: now})
	return run, err
}

func (s *ChatService) ListRunEvents(ctx context.Context, ws, userID, id, runID uuid.UUID, after int64, limit int32) (RunEventPage, error) {
	var out RunEventPage
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if _, err := chatMember(ctx, q, ws, userID); err != nil {
			return err
		}
		chatRun, err := q.GetChatRun(ctx, db.GetChatRunParams{WorkspaceID: ws, OwnerUserID: userID, ChatID: pgconv.UUID(id), ID: runID})
		if err != nil {
			return chatLookupError(err)
		}
		if err := validateRunEventPage(after, limit); err != nil {
			return err
		}
		rows, err := q.ListChatRunEventsAfter(ctx, db.ListChatRunEventsAfterParams{WorkspaceID: ws, OwnerUserID: userID, ChatID: pgconv.UUID(id), RunID: runID, AfterSeq: after, PageSize: limit + 1})
		if err != nil {
			return err
		}
		items := make([]protocol.RunEventItem, 0, len(rows))
		for _, r := range rows {
			items = append(items, protocol.RunEventItem{Seq: r.Seq, Kind: r.Kind, Payload: r.Payload, CreatedAt: r.CreatedAt})
		}
		out = contiguousRunEvents(items, after, limit)
		if len(out.Events) > 0 {
			key := s.masterKey
			if len(key) == 0 && s.Runs != nil {
				key = s.Runs.masterKey
			}
			view, err := loadRunEventView(ctx, q, chatRun, key)
			if err != nil {
				return err
			}
			out.Events = view.items(out.Events)
		}
		return nil
	})
	return out, err
}

type StopChatRunResult struct {
	Run                 db.Run
	RestoredDraft       *string
	RestoredAttachments []db.Attachment
}

type StopChatRunOptions struct {
	QueuedAction string
}

func (s *ChatService) StopRun(ctx context.Context, ws, userID, id, runID uuid.UUID, options ...StopChatRunOptions) (StopChatRunResult, error) {
	var action string
	if len(options) > 0 {
		action = options[0].QueuedAction
	}
	if action != "" && action != "edit" && action != "delete" {
		return StopChatRunResult{}, ErrValidation{Field: "queued_action", Message: "expected edit or delete"}
	}
	discard := action == "delete"
	var out StopChatRunResult
	var chat db.Chat
	var inputs []db.RunInput
	var assistant db.ChatMessage
	var changed bool
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if _, err := chatMember(ctx, q, ws, userID); err != nil {
			return err
		}
		var err error
		chat, err = q.LockChatForRunStop(ctx, db.LockChatForRunStopParams{WorkspaceID: ws, ID: id, OwnerUserID: userID})
		if err != nil {
			return chatLookupError(err)
		}
		attachments, err := q.LockChatAttachmentCandidates(ctx, db.LockChatAttachmentCandidatesParams{
			WorkspaceID: ws, ChatID: pgconv.UUID(id), RunID: pgconv.UUID(runID),
		})
		if err != nil {
			return fmt.Errorf("lock chat attachments for withdrawal: %w", err)
		}
		run, err := q.LockChatRun(ctx, db.LockChatRunParams{WorkspaceID: ws, OwnerUserID: userID, ChatID: pgconv.UUID(id), ID: runID})
		if err != nil {
			return chatLookupError(err)
		}
		if chat.DocID.Valid && (action != "" || run.TriggeredByType != ActorMember || run.TriggeredByID != userID) {
			return ErrRunForbidden
		}
		out.Run = run
		if run.Status == "cancelled" {
			if discard {
				return nil
			}
			draft, err := readDraftRecovery(chat)
			if err != nil || draft == nil || draft.RunID != runID {
				return err
			}
			out.RestoredDraft = &draft.Body
			out.RestoredAttachments, err = chatDraftAttachments(ctx, q, ws, id, userID)
			return err
		}
		if terminalRun(run.Status) {
			return ErrRunAlreadyFinished
		}
		if action != "" && run.Status != "queued" {
			return ErrBusyRunStateChanged
		}
		if action == "edit" && run.TriggerKind == "autopilot" {
			return ErrValidation{Field: "queued_action", Message: "automated autopilot messages cannot be edited"}
		}
		now := s.now()
		queuedInputs, err := q.ListRunInputs(ctx, db.ListRunInputsParams{WorkspaceID: ws, RunID: runID})
		if err != nil {
			return err
		}
		var pending []uuid.UUID
		for _, input := range queuedInputs {
			if input.Status == "pending" {
				pending = append(pending, input.ID)
			}
		}
		if len(pending) > 0 {
			if _, err := q.LockRunInputs(ctx, db.LockRunInputsParams{WorkspaceID: ws, Ids: pending}); err != nil {
				return err
			}
		}
		rows, err := q.ListRunEventsInternal(ctx, db.ListRunEventsInternalParams{WorkspaceID: ws, RunID: runID})
		if err != nil {
			return err
		}
		body, hasOutput := reconstructChatOutput(rows)
		if len(pending) > 0 {
			status := "failed"
			if hasOutput && run.Steerable {
				status = "uncertain"
			}
			inputs, err = terminalizeRunInputs(ctx, q, run, status, "chat_stopped", now)
			if err != nil {
				return err
			}
		}
		out.Run, err = cancelRunTx(ctx, q, run, now)
		if err != nil {
			return err
		}
		changed = true
		if hasOutput {
			assistant, err = saveAssistantMessage(ctx, q, run, body, "cancelled", now)
			return err
		}
		if chat.DocID.Valid {
			return nil
		}
		// The visible turn can move to a retry or fallback, but its withdrawn receipt belongs to the original send.
		messages, err := q.WithdrawUnansweredChatMessagesForRun(ctx, db.WithdrawUnansweredChatMessagesForRunParams{WorkspaceID: ws, ChatID: id, RunID: runID, UpdatedAt: pgconv.Timestamptz(now)})
		if err != nil || len(messages) == 0 {
			return err
		}
		withdrawn := make(map[uuid.UUID]bool, len(messages))
		for _, msg := range messages {
			withdrawn[msg.ID] = true
		}
		var ids []uuid.UUID
		for _, row := range attachments {
			if withdrawn[row.ChatMessageID.Bytes] {
				ids = append(ids, row.ID)
			}
		}
		if err := detachChatAttachments(ctx, q, ws, ids, !discard, now); err != nil {
			return err
		}
		if discard {
			return nil
		}
		out.RestoredAttachments, err = chatDraftAttachments(ctx, q, ws, id, userID)
		if err != nil {
			return err
		}
		parts := make([]string, 0, len(messages)+1)
		draft, err := readDraftRecovery(chat)
		if err != nil {
			return err
		}
		if draft != nil && draft.Body != "" {
			parts = append(parts, draft.Body)
		}
		for _, msg := range messages {
			if msg.Body != "" && msg.AuthorType != ActorAutopilot {
				parts = append(parts, NeutralDocMentions(msg.Body))
			}
		}
		if len(parts) == 0 && len(out.RestoredAttachments) == 0 {
			return nil
		}
		restored := strings.Join(parts, "\n\n")
		out.RestoredDraft = &restored
		payload, err := json.Marshal(ChatDraftRecovery{RunID: runID, Body: restored})
		if err != nil {
			return err
		}
		chat, err = q.SetChatPendingDraftRecovery(ctx, db.SetChatPendingDraftRecoveryParams{WorkspaceID: ws, OwnerUserID: userID, ID: id, PendingDraftRecovery: payload, UpdatedAt: now})
		return err
	})
	if err != nil {
		return StopChatRunResult{}, err
	}
	if changed {
		actor := Actor{Type: ActorMember, ID: userID}
		audience := chatAudience(chat)
		s.Runs.publishCancelled(actor, out.Run, audience)
		for _, input := range inputs {
			s.Runs.publishRunInput(actor, out.Run, input, audience)
		}
		if assistant.ID != uuid.Nil {
			s.publishScoped(ws, actor, audience, EventChatMessageChanged, assistant)
		}
		s.publishChat(chat, userID)
	}
	return out, nil
}

// reconstructChatOutput rebuilds the reply of a stopped or failed chat run
// from its stored canonical events.
func reconstructChatOutput(rows []db.ListRunEventsInternalRow) (string, bool) {
	events := make([]protocol.RunEventItem, len(rows))
	for i, row := range rows {
		events[i] = protocol.RunEventItem{Seq: row.Seq, Kind: row.Kind, Payload: row.Payload, CreatedAt: row.CreatedAt}
	}
	return protocol.ReconstructAssistantText(events)
}

func saveAssistantMessage(ctx context.Context, q *db.Queries, run db.Run, body, status string, now time.Time) (db.ChatMessage, error) {
	return q.UpsertAssistantChatMessage(ctx, db.UpsertAssistantChatMessageParams{
		WorkspaceID: run.WorkspaceID, ChatID: run.ChatID.Bytes, TurnSeq: run.ChatTurnSeq.Int64, AuthorID: run.AgentID,
		Body: strings.ReplaceAll(NeutralDocMentions(body), "\x00", ""), RunID: pgconv.UUID(run.ID), Status: status, CreatedAt: now,
	})
}

func (s *ChatService) AckDraftRecovery(ctx context.Context, ws, userID, id, runID uuid.UUID) error {
	var chat db.Chat
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		var err error
		chat, _, err = lockMemberChat(ctx, q, ws, userID, id)
		if err != nil {
			return err
		}
		if err := q.ClearChatPendingDraftRecovery(ctx, db.ClearChatPendingDraftRecoveryParams{WorkspaceID: ws, OwnerUserID: userID, ID: id, RunID: runID}); err != nil {
			return err
		}
		chat, err = q.GetChat(ctx, db.GetChatParams{WorkspaceID: ws, OwnerUserID: userID, ID: id})
		return err
	})
	if err == nil {
		s.publishChat(chat, userID)
	}
	return err
}

func (s *ChatService) Archive(ctx context.Context, ws, userID, id uuid.UUID) (db.Chat, error) {
	return s.setArchived(ctx, ws, userID, id, true)
}
func (s *ChatService) Restore(ctx context.Context, ws, userID, id uuid.UUID) (db.Chat, error) {
	return s.setArchived(ctx, ws, userID, id, false)
}
func (s *ChatService) setArchived(ctx context.Context, ws, userID, id uuid.UUID, archive bool) (db.Chat, error) {
	var chat db.Chat
	var cancelledWakeups []uuid.UUID
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		var member db.Member
		var err error
		chat, member, err = lockMemberChat(ctx, q, ws, userID, id)
		if err != nil {
			return err
		}
		if !canManageChat(chat, member) {
			return ErrChatForbidden
		}
		if chat.ArchivedAt.Valid == archive {
			return nil
		}
		if _, err := lockUnfinishedChatRuns(ctx, q, ws, id); err != nil {
			return err
		}
		now := s.now()
		chat, err = q.SetChatArchivedAt(ctx, db.SetChatArchivedAtParams{WorkspaceID: ws, OwnerUserID: userID, CanManageShared: CanAdministerWorkspace(member.Role), ID: id, ArchivedAt: pgconv.TimestamptzIf(now, archive), UpdatedAt: now})
		if err != nil {
			return fmt.Errorf("set chat archive state: %w", err)
		}
		if archive {
			cancelledWakeups, err = q.CancelPendingWakeupsByChat(ctx, db.CancelPendingWakeupsByChatParams{
				WorkspaceID: ws, ChatID: chat.ID, UpdatedAt: now,
			})
			if err != nil {
				return fmt.Errorf("cancel pending wakeups for archived chat: %w", err)
			}
		}
		return nil
	})
	if err == nil {
		s.publishChat(chat, userID)
		for _, wakeupID := range cancelledWakeups {
			s.publishScoped(ws, Actor{Type: ActorMember, ID: userID}, chatAudience(chat), EventWakeupChanged, WakeupChanged{ID: wakeupID, ChatID: &chat.ID})
		}
	}
	return chat, err
}

func lockUnfinishedChatRuns(ctx context.Context, q *db.Queries, ws, id uuid.UUID) ([]db.Run, error) {
	runs, err := q.ListUnfinishedChatRuns(ctx, db.ListUnfinishedChatRunsParams{WorkspaceID: ws, ChatID: pgconv.UUID(id)})
	if err != nil || len(runs) == 0 {
		return runs, err
	}
	ids := make([]uuid.UUID, 0, len(runs))
	for _, run := range runs {
		ids = append(ids, run.ID)
	}
	return q.LockRunsByID(ctx, db.LockRunsByIDParams{WorkspaceID: ws, Ids: ids})
}

func (s *ChatService) Delete(ctx context.Context, ws, userID, id uuid.UUID) error {
	var runs []db.Run
	var chat db.Chat
	chatID := pgconv.UUID(id)
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		var member db.Member
		var err error
		chat, member, err = lockMemberChat(ctx, q, ws, userID, id)
		if err != nil {
			return err
		}
		if !canManageChat(chat, member) {
			return ErrChatForbidden
		}
		attachments, err := q.LockChatAttachmentCandidates(ctx, db.LockChatAttachmentCandidatesParams{WorkspaceID: ws, ChatID: chatID})
		if err != nil {
			return fmt.Errorf("lock chat attachments for deletion: %w", err)
		}
		if err := detachChatAttachments(ctx, q, ws, attachmentIDs(attachments), false, s.now()); err != nil {
			return err
		}
		runs, err = q.LockChatRuns(ctx, db.LockChatRunsParams{WorkspaceID: ws, ChatID: chatID})
		if err != nil {
			return err
		}
		if err := q.DeleteRunInputsByChat(ctx, db.DeleteRunInputsByChatParams{WorkspaceID: ws, ChatID: chatID}); err != nil {
			return err
		}
		if err := q.DeleteChatRunTokens(ctx, db.DeleteChatRunTokensParams{WorkspaceID: ws, ChatID: chatID}); err != nil {
			return err
		}
		if err := q.DeleteChatRunEvents(ctx, db.DeleteChatRunEventsParams{WorkspaceID: ws, ChatID: chatID}); err != nil {
			return err
		}
		if err := q.DeleteChatRunUsage(ctx, db.DeleteChatRunUsageParams{WorkspaceID: ws, ChatID: chatID}); err != nil {
			return err
		}
		if err := q.DeleteChatRuns(ctx, db.DeleteChatRunsParams{WorkspaceID: ws, ChatID: chatID}); err != nil {
			return err
		}
		if err := q.DeleteChatMessages(ctx, db.DeleteChatMessagesParams{WorkspaceID: ws, ChatID: id}); err != nil {
			return err
		}
		if err := q.DeleteAgentChatSession(ctx, db.DeleteAgentChatSessionParams{WorkspaceID: ws, ChatID: id}); err != nil {
			return err
		}
		if err := q.DeleteChatSummons(ctx, db.DeleteChatSummonsParams{WorkspaceID: ws, ChatID: id}); err != nil {
			return err
		}
		if err := q.ClearDocCommentsChat(ctx, db.ClearDocCommentsChatParams{WorkspaceID: ws, ChatID: id}); err != nil {
			return fmt.Errorf("clear doc comments chat reference: %w", err)
		}
		if err := q.DeleteWakeupsByChat(ctx, db.DeleteWakeupsByChatParams{WorkspaceID: ws, ChatID: id}); err != nil {
			return err
		}
		if err := q.DeleteChatUserStates(ctx, db.DeleteChatUserStatesParams{WorkspaceID: ws, ChatID: id}); err != nil {
			return fmt.Errorf("delete chat user states: %w", err)
		}
		if err := q.DeleteIMThreadSessionsByChat(ctx, db.DeleteIMThreadSessionsByChatParams{WorkspaceID: ws, ChatID: id}); err != nil {
			return fmt.Errorf("delete chat im thread sessions: %w", err)
		}
		if err := q.ClearMessagingChannelActiveChat(ctx, db.ClearMessagingChannelActiveChatParams{WorkspaceID: ws, ChatID: id, UpdatedAt: s.now()}); err != nil {
			return fmt.Errorf("clear messaging channel active chat: %w", err)
		}
		return q.DeleteChat(ctx, db.DeleteChatParams{WorkspaceID: ws, OwnerUserID: userID, CanManageShared: CanAdministerWorkspace(member.Role), ID: id})
	})
	if err != nil {
		return err
	}
	if s.Runs != nil && s.Runs.OnRunCancelled != nil {
		for _, run := range runs {
			if activeRun(run.Status) && run.RuntimeID.Valid {
				s.Runs.OnRunCancelled(ws, run.RuntimeID.Bytes, run.ID)
			}
		}
	}
	s.publishScoped(ws, Actor{Type: ActorMember, ID: userID}, chatAudience(chat), EventChatDeleted, id)
	return nil
}
