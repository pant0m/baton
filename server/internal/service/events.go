package service

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/google/uuid"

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
	EventPinChanged              = "pin:changed"
	EventIssuePositionsChanged   = "issue_positions:changed"
)

type CommentDeletion struct {
	ID, IssueID uuid.UUID
	Placeholder bool
}

type Event struct {
	Type        string
	WorkspaceID uuid.UUID
	Actor       Actor
	UserID      *uuid.UUID
	Value       any
}

// Publisher queues a best-effort notification. Services call it after a successful commit.
type Publisher interface {
	Publish(Event)
}

type eventSource struct {
	publisher Publisher
}

// SetPublisher is used during construction, before the service handles requests.
func (s *eventSource) SetPublisher(p Publisher) {
	s.publisher = p
}

func (s eventSource) publish(wsID uuid.UUID, actor Actor, kind string, value any) {
	if s.publisher != nil {
		s.publisher.Publish(Event{Type: kind, WorkspaceID: wsID, Actor: actor, Value: value})
	}
}

func (s eventSource) publishByContext(ctx context.Context, wsID uuid.UUID, kind string, value any) {
	actor, _ := ActorFromContext(ctx)
	s.publish(wsID, actor, kind, value)
}

func (s eventSource) publishPin(wsID, userID uuid.UUID) {
	if s.publisher != nil {
		s.publisher.Publish(Event{Type: EventPinChanged, WorkspaceID: wsID, Actor: Actor{Type: "member", ID: userID}, UserID: &userID})
	}
}

const maxIndividualIssueEvents = 50

func issueEventSnapshots(ctx context.Context, q *db.Queries, wsID uuid.UUID, ids []uuid.UUID) ([]Issue, error) {
	if len(ids) == 0 || len(ids) > maxIndividualIssueEvents {
		return nil, nil
	}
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
