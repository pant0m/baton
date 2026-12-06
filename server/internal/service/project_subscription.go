package service

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	db "baton/server/pkg/db/generated"
)

const (
	ProjectInboxIssueAdded           = "project_issue_added"
	ProjectInboxIssueStatusChanged   = "project_issue_status_changed"
	ProjectInboxIssueAssigneeChanged = "project_issue_assignee_changed"
	ProjectInboxStatusChanged        = "project_status_changed"
	ProjectInboxArchived             = "project_archived"
	ProjectInboxRestored             = "project_restored"
)

type ProjectSubscription struct {
	Subscribed      bool  `json:"subscribed"`
	SubscriberCount int64 `json:"subscriber_count"`
}

// Subscription reads, adds or removes the caller's subscription. Only members
// subscribe; routes reject run tokens before reaching here.
func (s *ProjectService) Subscription(ctx context.Context, wsID, projectID, userID uuid.UUID, set *bool) (ProjectSubscription, error) {
	if userID == uuid.Nil {
		return ProjectSubscription{}, errMissingActor
	}
	var out ProjectSubscription
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if _, err := visibleProject(ctx, q, wsID, projectID); err != nil {
			return err
		}
		if set != nil && *set {
			if err := q.AddProjectSubscriber(ctx, db.AddProjectSubscriberParams{
				WorkspaceID: wsID, ProjectID: projectID, UserID: userID, CreatedAt: s.now(),
			}); err != nil {
				return fmt.Errorf("subscribe to project: %w", err)
			}
		} else if set != nil {
			if err := q.RemoveProjectSubscriber(ctx, db.RemoveProjectSubscriberParams{
				WorkspaceID: wsID, ProjectID: projectID, UserID: userID,
			}); err != nil {
				return fmt.Errorf("unsubscribe from project: %w", err)
			}
		}
		row, err := q.GetProjectSubscription(ctx, db.GetProjectSubscriptionParams{WorkspaceID: wsID, ProjectID: projectID, UserID: userID})
		if err != nil {
			return fmt.Errorf("read project subscription: %w", err)
		}
		out = ProjectSubscription{Subscribed: row.Subscribed, SubscriberCount: row.SubscriberCount}
		return nil
	})
	return out, err
}

// notifyProjectSubscribersTx writes one inbox item per subscriber who can see
// the project, skipping the people who caused the change. It returns the
// recipients so the caller can tell their clients after commit.
func notifyProjectSubscribersTx(ctx context.Context, q *db.Queries, project db.Project, actor Actor, in CreateInboxItemInput, skip []uuid.UUID, now time.Time) ([]uuid.UUID, error) {
	subscribers, err := q.ListVisibleProjectSubscribers(ctx, db.ListVisibleProjectSubscribersParams{WorkspaceID: project.WorkspaceID, ProjectID: project.ID})
	if err != nil {
		return nil, fmt.Errorf("list project subscribers: %w", err)
	}
	skip = append(skip, changeOriginators(ctx, actor)...)
	details := map[string]any{"project_id": project.ID, "project_name": project.Name}
	for key, value := range in.Details {
		details[key] = value
	}
	in.WorkspaceID, in.Details = project.WorkspaceID, details
	in.ActorType, in.ActorID = actor.Type, &actor.ID
	var notified []uuid.UUID
	for _, userID := range subscribers {
		if slices.Contains(skip, userID) {
			continue
		}
		in.UserID = userID
		params, err := inboxItemParams(ctx, q, in, now)
		if err != nil {
			return nil, err
		}
		row, err := q.CreateInboxItem(ctx, params)
		if err != nil {
			return nil, fmt.Errorf("create project inbox item: %w", err)
		}
		if err := applyInboxSnooze(ctx, q, row, now); err != nil {
			return nil, err
		}
		if row.ID != uuid.Nil {
			notified = append(notified, userID)
		}
	}
	return notified, nil
}

// changeOriginators lists the members who made a change: the acting member, or
// the member who started the acting run.
func changeOriginators(ctx context.Context, actor Actor) []uuid.UUID {
	var out []uuid.UUID
	if actor.Type == ActorMember && actor.ID != uuid.Nil {
		out = append(out, actor.ID)
	}
	if run, ok := RunPrincipalFrom(ctx); ok && actor.Type == ActorAgent && run.AgentID == actor.ID && run.TriggerUserID != uuid.Nil {
		out = append(out, run.TriggerUserID)
	}
	return out
}

// notifyProjectIssueSubscribersTx tells project subscribers that an issue was
// added to the project or changed status or assignee. Members who get their
// own inbox item for the same change (the new assignee, the reviewer, the
// person a task was created for, the people an agent's block or failed run
// alerts) are skipped so they do not get two inbox items for one event.
func notifyProjectIssueSubscribersTx(ctx context.Context, q *db.Queries, actor Actor, before *db.Issue, after db.Issue, change IssueActivityContext) error {
	if !after.ProjectID.Valid {
		return nil
	}
	assigneeChanged := before == nil || before.AssigneeType != after.AssigneeType || before.AssigneeID != after.AssigneeID
	var kind string
	details := map[string]any{}
	switch {
	case before == nil:
		kind, details["reason"] = ProjectInboxIssueAdded, "created"
	case before.ProjectID != after.ProjectID:
		kind, details["reason"] = ProjectInboxIssueAdded, "moved"
	case before.StatusKey != after.StatusKey:
		kind, details["from"], details["to"] = ProjectInboxIssueStatusChanged, before.StatusKey, after.StatusKey
	case assigneeChanged:
		kind = ProjectInboxIssueAssigneeChanged
	default:
		return nil
	}
	project, err := q.GetProject(ctx, db.GetProjectParams{WorkspaceID: after.WorkspaceID, ID: after.ProjectID.Bytes})
	if err != nil {
		return projectLookupError("load project for subscribers", err)
	}
	skip := slices.Clone(change.SkipProjectInbox)
	memberAssignee := after.AssigneeType.String == ActorMember && after.AssigneeID.Valid
	if memberAssignee && assigneeChanged {
		skip = append(skip, after.AssigneeID.Bytes)
	}
	if before == nil && after.OnBehalfOfUserID.Valid {
		skip = append(skip, after.OnBehalfOfUserID.Bytes)
	}
	if kind == ProjectInboxIssueStatusChanged && actor.Type == ActorAgent && after.StatusKey == blockedStatusKey && before.StatusKey != blockedStatusKey {
		for userID := range blockedInboxRecipients(ctx, q, after.WorkspaceID, after) {
			skip = append(skip, userID)
		}
	}
	if kind == ProjectInboxIssueStatusChanged && change.StatusReason == IssueActivityReasonRunFailed {
		if memberAssignee {
			skip = append(skip, after.AssigneeID.Bytes)
		}
		if after.CreatorType == ActorMember && after.CreatorID != uuid.Nil {
			skip = append(skip, after.CreatorID)
		}
	}
	workspace, err := issueWorkspace(ctx, q, after.WorkspaceID)
	if err != nil {
		return err
	}
	issueID := after.ID
	notified, err := notifyProjectSubscribersTx(ctx, q, project, actor, CreateInboxItemInput{
		IssueID: &issueID, IssueIdentifier: FormatIssueIdentifier(workspace.IssuePrefix, after.Number),
		Kind: kind, Title: after.Title, Details: details,
	}, skip, after.UpdatedAt)
	if err != nil {
		return err
	}
	for _, userID := range notified {
		noteInboxHint(ctx, after.WorkspaceID, userID)
	}
	return nil
}

type inboxHintsKey struct{}

type inboxHint struct{ workspaceID, userID uuid.UUID }

// InboxHints collects inbox recipients written inside transactions that cannot
// publish themselves, so the request can tell their clients after commit.
type InboxHints struct {
	mu    sync.Mutex
	hints []inboxHint
}

func WithInboxHints(ctx context.Context) (context.Context, *InboxHints) {
	hints := &InboxHints{}
	return context.WithValue(ctx, inboxHintsKey{}, hints), hints
}

func noteInboxHint(ctx context.Context, wsID, userID uuid.UUID) {
	hints, ok := ctx.Value(inboxHintsKey{}).(*InboxHints)
	if !ok {
		return
	}
	hints.mu.Lock()
	defer hints.mu.Unlock()
	hint := inboxHint{wsID, userID}
	if !slices.Contains(hints.hints, hint) {
		hints.hints = append(hints.hints, hint)
	}
}

func (h *InboxHints) reset() {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.hints = nil
	h.mu.Unlock()
}

func (h *InboxHints) drain() []inboxHint {
	if h == nil {
		return nil
	}
	h.mu.Lock()
	pending := h.hints
	h.hints = nil
	h.mu.Unlock()
	return pending
}

// PublishHints is called once the request's transactions have finished. A hint
// from a rolled-back transaction only makes the client refetch.
func (s *InboxService) PublishHints(hints *InboxHints) {
	if s == nil || hints == nil {
		return
	}
	for _, hint := range hints.drain() {
		s.publishInboxChanged(hint.workspaceID, hint.userID, Actor{})
	}
}
