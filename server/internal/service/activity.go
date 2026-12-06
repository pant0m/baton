package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

const issueActivitiesLimit = 500

type IssueActivityReason string

const (
	IssueActivityReasonProjectMove         IssueActivityReason = "project_move"
	IssueActivityReasonRunStarted          IssueActivityReason = "run_started"
	IssueActivityReasonRunFailed           IssueActivityReason = "run_failed"
	IssueActivityReasonSquadArchived       IssueActivityReason = "squad_archived"
	IssueActivityReasonWorkflowSwitch      IssueActivityReason = "workflow_switch"
	IssueActivityReasonWorkflowStepRemoved IssueActivityReason = "workflow_step_removed"
)

type IssueActivityContext struct {
	Handoff            *Actor
	StatusReason       IssueActivityReason
	RunID              *uuid.UUID
	AttachmentsChanged bool
	SourceRunID        uuid.UUID
	AddedLabelIDs      []uuid.UUID
	SkipProjectInbox   []uuid.UUID
}

type IssueActivityChange struct {
	Action  string `json:"action"`
	Details any    `json:"details"`
}

type activityDifference[T any] struct {
	From T `json:"from"`
	To   T `json:"to"`
}

type activityPerson struct {
	Type string    `json:"type"`
	ID   uuid.UUID `json:"id"`
}

type activityHandoff struct {
	activityPerson
	From *activityPerson `json:"from"`
}

type statusActivityDetails struct {
	activityDifference[string]
	Handoff *activityHandoff    `json:"handoff,omitempty"`
	Reason  IssueActivityReason `json:"reason,omitempty"`
	RunID   *uuid.UUID          `json:"run_id,omitempty"`
}

func issueActivityAssignee(row db.Issue) *activityPerson {
	if !row.AssigneeType.Valid || !row.AssigneeID.Valid {
		return nil
	}
	return &activityPerson{Type: row.AssigneeType.String, ID: row.AssigneeID.Bytes}
}

// ChangedIssueActivities compares persisted issue values in timeline order. A nil before records creation.
func ChangedIssueActivities(before *db.Issue, after db.Issue, change IssueActivityContext) []IssueActivityChange {
	if before == nil {
		return []IssueActivityChange{{"created", struct{}{}}}
	}

	var out []IssueActivityChange
	assigneeChanged := before.AssigneeType != after.AssigneeType || before.AssigneeID != after.AssigneeID
	handedOff := false
	if before.StatusKey != after.StatusKey {
		details := statusActivityDetails{
			activityDifference: activityDifference[string]{before.StatusKey, after.StatusKey},
			Reason:             change.StatusReason,
			RunID:              change.RunID,
		}
		if assigneeChanged && change.Handoff != nil {
			details.Handoff = &activityHandoff{activityPerson: activityPerson{Type: change.Handoff.Type, ID: change.Handoff.ID}, From: issueActivityAssignee(*before)}
			handedOff = true
		}
		out = append(out, IssueActivityChange{"status_changed", details})
	}
	if assigneeChanged && !handedOff {
		out = append(out, IssueActivityChange{"assignee_changed", activityDifference[*activityPerson]{
			issueActivityAssignee(*before), issueActivityAssignee(after),
		}})
	}
	if len(change.AddedLabelIDs) > 0 {
		out = append(out, IssueActivityChange{"labels_added", struct {
			IDs []uuid.UUID `json:"ids"`
		}{change.AddedLabelIDs}})
	}
	out = appendActivityDifference(out, "priority_changed", before.Priority, after.Priority)
	out = appendActivityDifference(out, "title_changed", before.Title, after.Title)
	if before.Description != after.Description || change.AttachmentsChanged {
		out = append(out, IssueActivityChange{"description_changed", struct{}{}})
	}
	out = appendActivityDifference(out, "start_date_changed", before.StartDate, after.StartDate)
	out = appendActivityDifference(out, "due_date_changed", before.DueDate, after.DueDate)
	out = appendActivityDifference(out, "parent_changed", before.ParentID, after.ParentID)
	out = appendActivityDifference(out, "project_changed", before.ProjectID, after.ProjectID)
	return out
}

func appendActivityDifference[T comparable](out []IssueActivityChange, action string, before, after T) []IssueActivityChange {
	if before == after {
		return out
	}
	return append(out, IssueActivityChange{action, activityDifference[T]{before, after}})
}

// RecordIssueActivities uses transaction-bound queries and the saved issue's updated_at.
func RecordIssueActivities(ctx context.Context, q *db.Queries, actor Actor, before *db.Issue, after db.Issue, change IssueActivityContext) error {
	if principal, ok := RunPrincipalFrom(ctx); ok && change.RunID == nil && principal.IssueID == after.ID {
		change.RunID = &principal.RunID
	}
	if err := recordIssueActivitySet(ctx, q, actor, []uuid.UUID{after.ID}, before, after, change); err != nil {
		return err
	}
	if err := archiveFinishedIssueInboxTx(ctx, q, actor, before, after); err != nil {
		return err
	}
	return notifyProjectIssueSubscribersTx(ctx, q, actor, before, after, change)
}

// archiveFinishedIssueInboxTx archives the acting member's own notifications about an issue they move to a done
// or closed status, and everyone's failed-run notices for it. It runs before the project subscribers hear about
// the move, so that news stays in their inbox.
func archiveFinishedIssueInboxTx(ctx context.Context, q *db.Queries, actor Actor, before *db.Issue, after db.Issue) error {
	if before == nil || before.StatusKey == after.StatusKey {
		return nil
	}
	category, err := q.GetIssueStatusCategory(ctx, db.GetIssueStatusCategoryParams{WorkspaceID: after.WorkspaceID, Key: after.StatusKey})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("read issue status category: %w", err)
	}
	if category != "done" && category != "closed" {
		return nil
	}
	var member *uuid.UUID
	if actor.Type == ActorMember {
		member = &actor.ID
	}
	users, err := q.ArchiveFinishedIssueInboxItems(ctx, db.ArchiveFinishedIssueInboxItemsParams{
		WorkspaceID: after.WorkspaceID, IssueID: pgconv.UUID(after.ID), Now: pgconv.Timestamptz(after.UpdatedAt),
		ActingUserID: pgconv.UUIDPtr(member),
	})
	if err != nil {
		return fmt.Errorf("archive finished issue inbox items: %w", err)
	}
	for _, userID := range users {
		noteInboxHint(ctx, after.WorkspaceID, userID)
	}
	return nil
}

// Bulk detaches share the same before and after values for the detached field.
func recordIssueActivitySet(ctx context.Context, q *db.Queries, actor Actor, ids []uuid.UUID, before *db.Issue, after db.Issue, change IssueActivityContext) error {
	if actor.Type == "" || actor.ID == uuid.Nil {
		return errMissingActor
	}
	changes := ChangedIssueActivities(before, after, change)
	if len(ids) == 0 || len(changes) == 0 {
		return nil
	}
	payload, err := json.Marshal(changes)
	if err != nil {
		return fmt.Errorf("encode issue activity changes: %w", err)
	}
	if principal, ok := RunPrincipalFrom(ctx); ok && change.SourceRunID == uuid.Nil {
		change.SourceRunID = principal.RunID
	}
	if err := q.InsertIssueActivities(ctx, db.InsertIssueActivitiesParams{
		WorkspaceID: after.WorkspaceID, IssueIds: ids, ActorType: actor.Type, ActorID: actor.ID,
		Changes: payload, CreatedAt: after.UpdatedAt, SourceRunID: pgconv.NonNilUUID(change.SourceRunID),
	}); err != nil {
		return fmt.Errorf("insert issue activities: %w", err)
	}
	return nil
}

func (s *IssueService) deleteActivities(ctx context.Context, tx pgx.Tx, workspaceID, issueID uuid.UUID) error {
	err := s.queries.WithTx(tx).DeleteIssueActivities(ctx, db.DeleteIssueActivitiesParams{WorkspaceID: workspaceID, IssueID: issueID})
	if err != nil {
		return fmt.Errorf("delete issue activities: %w", err)
	}
	return nil
}

func (s *IssueService) Activities(ctx context.Context, wsID uuid.UUID, ref string) ([]db.IssueActivity, bool, error) {
	var rows []db.IssueActivity
	var truncated bool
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
		rows, err = q.ListIssueActivities(ctx, db.ListIssueActivitiesParams{
			WorkspaceID: wsID, IssueID: issue.ID, PageSize: issueActivitiesLimit + 1,
		})
		if err != nil {
			return fmt.Errorf("list issue activities: %w", err)
		}
		truncated = len(rows) > issueActivitiesLimit
		if truncated {
			rows = rows[:issueActivitiesLimit]
		}
		assignees := make(map[int64]*db.IssueActivity)
		for i, row := range rows {
			if row.Action == "assignee_changed" {
				assignees[row.ID] = &rows[i]
			}
			if row.Action != "review_returned" {
				continue
			}
			var details map[string]json.RawMessage
			if err := json.Unmarshal(row.Details, &details); err != nil {
				return err
			}
			if string(details["structured_reason"]) == "true" {
				continue
			}
			var reason string
			if err := json.Unmarshal(details["reason"], &reason); err != nil || !legacyReviewStart.MatchString(reason) {
				continue
			}
			var reviewID uuid.UUID
			if err := json.Unmarshal(details["review_id"], &reviewID); err != nil {
				continue
			}
			reason, err = readReviewReason(ctx, q, wsID, reviewID, reason)
			if err != nil {
				return err
			}
			details["reason"], err = json.Marshal(reason)
			if err != nil {
				return err
			}
			rows[i].Details, err = json.Marshal(details)
			if err != nil {
				return err
			}
		}
		if err := redactAssigneeNames(ctx, q, wsID, assignees); err != nil {
			return err
		}
		slices.Reverse(rows)
		return resolveSummonActivities(ctx, q, wsID, issue.ID, rows)
	})
	return rows, truncated, err
}

func redactAssigneeNames(ctx context.Context, q *db.Queries, wsID uuid.UUID, activities map[int64]*db.IssueActivity) error {
	if len(activities) == 0 {
		return nil
	}
	actor, _ := ActorFromContext(ctx)
	rows, err := q.RedactedAssigneeActivityDetails(ctx, db.RedactedAssigneeActivityDetailsParams{
		WorkspaceID: wsID, ViewerID: agentRequester(ctx, actor), Ids: slices.Collect(maps.Keys(activities)),
	})
	if err != nil {
		return fmt.Errorf("filter issue activity assignee names: %w", err)
	}
	for _, row := range rows {
		activities[row.ID].Details = row.Details
	}
	return nil
}

func resolveSummonActivities(ctx context.Context, q *db.Queries, wsID, issueID uuid.UUID, rows []db.IssueActivity) error {
	type summonDetails struct {
		SummonID   uuid.UUID  `json:"summon_id"`
		TargetType string     `json:"target_type"`
		TargetID   uuid.UUID  `json:"target_id"`
		ChatID     *uuid.UUID `json:"chat_id,omitempty"`
		RunID      *uuid.UUID `json:"run_id,omitempty"`
	}
	var ids []uuid.UUID
	details := make(map[int]summonDetails)
	for i, row := range rows {
		if row.Action != "issue_summoned" {
			continue
		}
		var d summonDetails
		if err := json.Unmarshal(row.Details, &d); err != nil {
			return fmt.Errorf("decode summon activity: %w", err)
		}
		// Older activity records contain links. Resolve both links from current visibility.
		d.ChatID, d.RunID = nil, nil
		details[i] = d
		ids = append(ids, d.SummonID)
	}
	if len(ids) == 0 {
		return nil
	}
	var viewerID pgtype.UUID
	if viewer, err := ActorFromContext(ctx); err == nil && viewer.Type == ActorMember {
		viewerID = pgconv.UUID(viewer.ID)
	}
	links, err := q.ListVisibleIssueSummonLinks(ctx, db.ListVisibleIssueSummonLinksParams{
		WorkspaceID: wsID, IssueID: issueID, SummonIds: ids, ViewerID: viewerID,
	})
	if err != nil {
		return fmt.Errorf("resolve summon activity links: %w", err)
	}
	byID := make(map[uuid.UUID]db.ListVisibleIssueSummonLinksRow, len(links))
	for _, link := range links {
		byID[link.ID] = link
	}
	for i, d := range details {
		if link, ok := byID[d.SummonID]; ok {
			d.ChatID = &link.ChatID
			d.RunID = pgconv.PtrUUID(link.LatestRunID)
			if d.RunID == nil {
				d.RunID = pgconv.PtrUUID(link.InitialRunID)
			}
		}
		rows[i].Details, err = json.Marshal(d)
		if err != nil {
			return fmt.Errorf("encode summon activity: %w", err)
		}
	}
	return nil
}

type ProjectActivity struct {
	db.IssueActivity
	IssueIdentifier string
	IssueTitle      string
	// ProjectLevel rows (archive, restore) have no issue.
	ProjectLevel bool
}

func (s *IssueService) ProjectActivities(ctx context.Context, wsID, projectID uuid.UUID) ([]ProjectActivity, bool, error) {
	var out []ProjectActivity
	var truncated bool
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		workspace, err := issueWorkspace(ctx, q, wsID)
		if err != nil {
			return err
		}
		if err := ensureOptionalProjectIDVisible(ctx, q, wsID, pgconv.UUID(projectID), ErrProjectNotFound); err != nil {
			return err
		}
		rows, err := q.ListProjectIssueActivities(ctx, db.ListProjectIssueActivitiesParams{
			WorkspaceID: wsID,
			ProjectID:   projectID,
			PageSize:    issueActivitiesLimit + 1,
		})
		if err != nil {
			return fmt.Errorf("list project activities: %w", err)
		}
		out, err = projectActivityEntries(ctx, q, wsID, projectID, issueActivitiesLimit+1)
		if err != nil {
			return err
		}
		for _, row := range rows {
			out = append(out, ProjectActivity{
				IssueActivity:   row.IssueActivity,
				IssueIdentifier: FormatIssueIdentifier(workspace.IssuePrefix, row.IssueNumber),
				IssueTitle:      row.IssueTitle,
			})
		}
		slices.SortStableFunc(out, func(a, b ProjectActivity) int {
			return b.CreatedAt.Compare(a.CreatedAt)
		})
		truncated = len(out) > issueActivitiesLimit
		if truncated {
			out = out[:issueActivitiesLimit]
		}
		assignees := make(map[int64]*db.IssueActivity)
		for i := range out {
			if out[i].Action == "assignee_changed" {
				assignees[out[i].ID] = &out[i].IssueActivity
			}
		}
		return redactAssigneeNames(ctx, q, wsID, assignees)
	})
	return out, truncated, err
}
