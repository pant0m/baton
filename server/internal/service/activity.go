package service

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	db "baton/server/pkg/db/generated"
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
	AttachmentsChanged bool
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
	return recordIssueActivitySet(ctx, q, actor, []uuid.UUID{after.ID}, before, after, change)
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
	if err := q.InsertIssueActivities(ctx, db.InsertIssueActivitiesParams{
		WorkspaceID: after.WorkspaceID, IssueIds: ids, ActorType: actor.Type, ActorID: actor.ID,
		Changes: payload, CreatedAt: after.UpdatedAt,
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
		slices.Reverse(rows)
		return nil
	})
	return rows, truncated, err
}
