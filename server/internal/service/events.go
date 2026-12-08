package service

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	db "baton/server/pkg/db/generated"
)

const (
	EventIssueCreated            = "issue:created"
	EventIssueUpdated            = "issue:updated"
	EventIssueDeleted            = "issue:deleted"
	EventCommentCreated          = "comment:created"
	EventCommentUpdated          = "comment:updated"
	EventCommentDeleted          = "comment:deleted"
	EventActivityCreated         = "activity:created"
	EventIssueAttachmentsChanged = "issue_attachments:changed"
	EventProjectCreated          = "project:created"
	EventProjectUpdated          = "project:updated"
	EventProjectDeleted          = "project:deleted"
	EventProjectResourceChanged  = "project_resource:changed"
	EventStatusChanged           = "issue_status:changed"
	EventWorkflowChanged         = "issue_workflow:changed"
	EventRuntimeChanged          = "runtime:changed"
	EventAgentChanged            = "agent:changed"
	EventSquadChanged            = "squad:changed"
	EventSkillChanged            = "skill:changed"
	EventMCPChanged              = "mcp:changed"
	EventRunChanged              = "run:changed"
	EventRunInputChanged         = "run_input:changed"
	EventChatChanged             = "chat:changed"
	EventChatDeleted             = "chat:deleted"
	EventChatMessageChanged      = "chat_message:changed"
	EventChatViewChanged         = "chat_view:changed"
	EventChatPinnedAgentsChanged = "chat_pinned_agents:changed"
	EventRunEventCreated         = "run_event:created"
	EventPinChanged              = "pin:changed"
	EventIssuePositionsChanged   = "issue_positions:changed"
	EventLabelChanged            = "label:changed"
	EventIssueTypeChanged        = "issue_type:changed"
	EventWorkspaceChanged        = "workspace:changed"
	EventMemberChanged           = "member:changed"
	EventInviteChanged           = "invite:changed"
	EventPersonalInvitesChanged  = "personal_invites:changed"
	EventIssueViewChanged        = "issue_view:changed"
	EventInboxChanged            = "inbox:changed"
	EventIssuePRChanged          = "issue_pr:changed"
	EventRuntimeProfileChanged   = "runtime_profile:changed"
	EventIssueEnvironmentChanged = "issue_environment:changed"
	EventDocAccessChanged        = "doc:access_changed"
	EventDocChanged              = "doc:changed"
	EventDocDeleted              = "doc:deleted"
	EventDocCommentChanged       = "doc_comment:changed"
	EventDocFolderChanged        = "doc_folder:changed"
	EventIssueDeliverableChanged = "issue_deliverable:changed"
	EventCommentReactionChanged  = "comment_reaction:changed"
	EventWakeupChanged           = "wakeup:changed"
	EventIssueSubscriberChanged  = "issue_subscriber:changed"
	EventIssueReadChanged        = "issue_read:changed"
	EventMessagingChannelChanged = "messaging_channel:changed"
	EventAutopilotChanged        = "autopilot:changed"
	EventPeerAskChanged          = "peer_ask:changed"
	EventQuickActionChanged      = "quick_action:changed"
	EventProjectFolderChanged    = "project_folder:changed"
	EventIssuePropertyChanged    = "issue_property:changed"
)

type PeerAskChanged struct {
	ID      uuid.UUID `json:"id"`
	IssueID uuid.UUID `json:"issue_id"`
}

type MessagingChannelChanged struct {
	ID      uuid.UUID `json:"id"`
	AgentID uuid.UUID `json:"agent_id"`
}

type DocCommentChanged struct {
	ID    uuid.UUID `json:"id"`
	DocID uuid.UUID `json:"doc_id"`
}

type IssueDeliverableChanged struct {
	ID      uuid.UUID `json:"id"`
	IssueID uuid.UUID `json:"issue_id"`
}

type CommentReactionChanged struct {
	IssueID   uuid.UUID `json:"issue_id"`
	CommentID uuid.UUID `json:"comment_id"`
}

type WakeupChanged struct {
	ID      uuid.UUID  `json:"id"`
	IssueID *uuid.UUID `json:"issue_id"`
	ChatID  *uuid.UUID `json:"chat_id"`
}

type IssueSubscriberChanged struct {
	IssueID uuid.UUID `json:"issue_id"`
	UserID  uuid.UUID `json:"user_id"`
}

type CommentDeletion struct {
	ID, IssueID uuid.UUID
	Placeholder bool
}

type Event struct {
	Type          string
	WorkspaceID   uuid.UUID
	Actor         Actor
	UserID        *uuid.UUID
	ProjectID     *uuid.UUID // optional project scope for private-project realtime filtering
	ProjectScoped bool       // true when ProjectID (possibly nil = workspace-level) already resolves audience
	Shared        bool       // workspace-visible chat event
	SkipWebhook   bool
	Value         any
}

// Publisher queues a best-effort notification. Services call it after a successful commit.
type Publisher interface {
	Publish(Event)
}

type eventSource struct {
	publisher Publisher
	logger    *slog.Logger
}

// SetPublisher is used during construction, before the service handles requests.
func (s *eventSource) SetPublisher(p Publisher) {
	s.publisher = p
}

// SetEventLogger is used during construction by services that read snapshots.
func (s *eventSource) SetEventLogger(logger *slog.Logger) {
	s.logger = logger
}

func (s eventSource) publish(wsID uuid.UUID, actor Actor, kind string, value any) {
	s.publishScoped(wsID, actor, nil, kind, value)
}
func (s eventSource) publishNoWebhook(wsID uuid.UUID, actor Actor, kind string, value any) {
	if s.publisher != nil {
		s.publisher.Publish(Event{Type: kind, WorkspaceID: wsID, Actor: actor, SkipWebhook: true, Value: value})
	}
}
func (s eventSource) publishScoped(wsID uuid.UUID, actor Actor, audience *uuid.UUID, kind string, value any) {
	if s.publisher != nil {
		event := Event{Type: kind, WorkspaceID: wsID, Actor: actor, UserID: audience, Value: value}
		if audience == sharedChatAudience {
			event.UserID = nil
			event.Shared = true
		}
		s.publisher.Publish(event)
	}
}

func (s eventSource) publishByContext(ctx context.Context, wsID uuid.UUID, kind string, value any) {
	actor, _ := ActorFromContext(ctx)
	s.publish(wsID, actor, kind, value)
}

func (s eventSource) publishProjectEvent(wsID uuid.UUID, actor Actor, projectID *uuid.UUID, kind string, value any) {
	if s.publisher != nil {
		s.publisher.Publish(Event{Type: kind, WorkspaceID: wsID, Actor: actor, ProjectID: projectID, ProjectScoped: true, Value: value})
	}
}

func (s eventSource) publishProjectScoped(ctx context.Context, wsID uuid.UUID, projectID *uuid.UUID, kind string, value any) {
	actor, _ := ActorFromContext(ctx)
	s.publishProjectEvent(wsID, actor, projectID, kind, value)
}

func (s eventSource) publishPin(wsID, userID uuid.UUID) {
	if s.publisher != nil {
		s.publisher.Publish(Event{Type: EventPinChanged, WorkspaceID: wsID, Actor: Actor{Type: ActorMember, ID: userID}, UserID: &userID})
	}
}

func (s eventSource) publishChatPinnedAgents(wsID, userID uuid.UUID) {
	s.publishScoped(wsID, Actor{Type: ActorMember, ID: userID}, &userID, EventChatPinnedAgentsChanged, nil)
}

func (s eventSource) publishInboxHints(actor Actor, hints *InboxHints) {
	if s.publisher == nil || hints == nil {
		return
	}
	for _, hint := range hints.drain() {
		uid := hint.userID
		s.publishScoped(hint.workspaceID, actor, &uid, EventInboxChanged, nil)
	}
}

const maxIndividualIssueEvents = 20

func (s eventSource) readIssueEventSnapshots(ctx context.Context, pool *pgxpool.Pool, q *db.Queries, wsID uuid.UUID, ids []uuid.UUID) []Issue {
	if s.publisher == nil || len(ids) == 0 || len(ids) > maxIndividualIssueEvents {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	var issues []Issue
	err := pgx.BeginTxFunc(ctx, pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var err error
		issues, err = issueEventSnapshots(ctx, q.WithTx(tx), wsID, ids)
		return err
	})
	if err != nil {
		if s.logger != nil {
			s.logger.WarnContext(ctx, "read realtime issue snapshots", "workspace_id", wsID, "error", err)
		}
		return nil
	}
	return issues
}

func issueEventSnapshots(ctx context.Context, q *db.Queries, wsID uuid.UUID, ids []uuid.UUID) ([]Issue, error) {
	workspace, err := issueWorkspace(ctx, q, wsID)
	if err != nil {
		return nil, err
	}
	rows, err := q.ListIssueEventRows(ctx, db.ListIssueEventRowsParams{WorkspaceID: wsID, Ids: ids})
	if err != nil {
		return nil, fmt.Errorf("read changed issues: %w", err)
	}
	attachments, err := q.ListDescriptionAttachmentsForIssues(ctx, db.ListDescriptionAttachmentsForIssuesParams{WorkspaceID: wsID, IssueIds: ids})
	if err != nil {
		return nil, fmt.Errorf("read changed issue attachments: %w", err)
	}
	byIssue := make(map[uuid.UUID][]db.Attachment)
	for _, attachment := range attachments {
		id := uuid.UUID(attachment.IssueID.Bytes)
		byIssue[id] = append(byIssue[id], attachment)
	}
	out := make([]Issue, 0, len(rows))
	for _, row := range rows {
		issue := issueDetails(workspace.IssuePrefix, row.Issue, row.Total, row.Done)
		issue.Attachments = byIssue[issue.ID]
		out = append(out, issue)
	}
	if err := attachIssueDependencyCounts(ctx, q, wsID, out); err != nil {
		return nil, err
	}
	if err := attachIssueLabels(ctx, q, wsID, out); err != nil {
		return nil, err
	}
	if err := attachIssueTriageMeta(context.Background(), q, wsID, workspace.IssuePrefix, out); err != nil {
		return nil, err
	}
	reactionsByIssue, err := listIssueReactionSummaries(context.Background(), q, wsID, ids)
	if err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Reactions = reactionsByIssue[out[i].ID]
		if out[i].Reactions == nil {
			out[i].Reactions = []IssueReactionSummary{}
		}
	}
	if err := attachIssueReverseDuplicates(context.Background(), q, wsID, workspace.IssuePrefix, out); err != nil {
		return nil, err
	}
	return out, nil
}

func (s eventSource) publishBulkIssues(wsID uuid.UUID, actor Actor, positions map[string]struct{}, issues []Issue) {
	for _, key := range slices.Sorted(maps.Keys(positions)) {
		s.publish(wsID, actor, EventIssuePositionsChanged, key)
	}
	for _, issue := range issues {
		s.publish(wsID, actor, EventIssueUpdated, issue)
	}
}
