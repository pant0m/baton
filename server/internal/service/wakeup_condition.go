package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

type WakeupConditionInput struct {
	Type            string   `json:"type"`
	Issue           string   `json:"issue,omitempty"`
	Statuses        []string `json:"statuses,omitempty"`
	PRStates        []string `json:"pr_states,omitempty"`
	RunID           *string  `json:"run_id,omitempty"`
	AgentID         *string  `json:"agent_id,omitempty"`
	Outcomes        []string `json:"outcomes,omitempty"`
	AssigneeType    string   `json:"assignee_type,omitempty"`
	AssigneeID      *string  `json:"assignee_id,omitempty"`
	LabelID         *string  `json:"label_id,omitempty"`
	IntervalMinutes int      `json:"interval_minutes,omitempty"`
	DailyTime       string   `json:"daily_time,omitempty"`
	TimeZone        string   `json:"time_zone,omitempty"`
	MemberID        *string  `json:"member_id,omitempty"`
}

type WakeupCondition struct {
	Type            string     `json:"type"`
	IssueID         *uuid.UUID `json:"issue_id"`
	IssueIdentifier string     `json:"issue_identifier"`
	IssueTitle      string     `json:"issue_title"`
	Statuses        []string   `json:"statuses"`
	PRStates        []string   `json:"pr_states"`
	RunID           *uuid.UUID `json:"run_id"`
	MemberID        *uuid.UUID `json:"member_id"`
	AgentID         *uuid.UUID `json:"agent_id"`
	Outcomes        []string   `json:"outcomes"`
	AssigneeType    string     `json:"assignee_type"`
	AssigneeID      *uuid.UUID `json:"assignee_id"`
	LabelID         *uuid.UUID `json:"label_id"`
	IntervalMinutes int32      `json:"interval_minutes"`
	DailyTime       string     `json:"daily_time"`
	TimeZone        string     `json:"time_zone"`
}

func wakeupCondition(row db.Wakeup) *WakeupCondition {
	if row.Kind != "condition" {
		return nil
	}
	return &WakeupCondition{
		Type: row.ConditionType, IssueID: pgconv.PtrUUID(row.WatchedIssueID),
		IssueIdentifier: row.WatchedIssueIdentifier, IssueTitle: row.WatchedIssueTitle,
		Statuses: append([]string{}, row.WatchedStatuses...), PRStates: append([]string{}, row.WatchedPrStates...),
		RunID: pgconv.PtrUUID(row.WatchedRunID), MemberID: pgconv.PtrUUID(row.WatchedMemberID),
		AgentID: pgconv.PtrUUID(row.WatchedAgentID), Outcomes: append([]string{}, row.WatchedOutcomes...),
		AssigneeType: row.WatchedAssigneeType, AssigneeID: pgconv.PtrUUID(row.WatchedAssigneeID), LabelID: pgconv.PtrUUID(row.WatchedLabelID),
		IntervalMinutes: row.IntervalMinutes, DailyTime: row.DailyTime, TimeZone: row.TimeZone,
	}
}

func prepareWakeup(ctx context.Context, q *db.Queries, p *db.CreateWakeupParams, in *WakeupConditionInput, defaultIssue uuid.UUID) error {
	p.Kind = "time"
	if run, ok := RunPrincipalFrom(ctx); ok {
		p.CreatedRunID = pgconv.NonNilUUID(run.RunID)
		p.CreatorUserID = pgconv.NonNilUUID(run.ChainOriginUserID())
	} else if p.CreatedByType == ActorMember {
		p.CreatorUserID = pgconv.UUID(p.CreatedByID)
	}
	if in == nil {
		return nil
	}
	p.Kind, p.ConditionType = "condition", in.Type
	if err := validateWakeupConditionFields(in); err != nil {
		return err
	}
	if in.Type == "periodic" {
		return nil
	}
	workspace, err := issueWorkspace(ctx, q, p.WorkspaceID)
	if err != nil {
		return err
	}
	if p.CreatorUserID.Valid {
		member, err := chatMember(ctx, q, p.WorkspaceID, p.CreatorUserID.Bytes)
		if err != nil {
			return err
		}
		ctx = WithViewer(ctx, member.UserID, member.Role)
	}

	if in.Type == "run_finished" && in.RunID != nil {
		if p.Mode == "repeat" {
			return ErrValidation{Field: "mode", Message: "a specific run can finish only once"}
		}
		id, err := uuid.Parse(strings.TrimSpace(*in.RunID))
		if err != nil || id == uuid.Nil {
			return ErrValidation{Field: "condition.run_id", Message: "the watched run must be a valid UUID"}
		}
		run, err := readableWakeupRun(ctx, q, p.WorkspaceID, id, p.CreatorUserID.Bytes)
		if isInaccessibleWakeupReference(err) {
			return ErrValidation{Field: "condition.run_id", Message: "the watched run must be accessible in this workspace"}
		}
		if err != nil {
			return err
		}
		p.WatchedRunID = pgconv.UUID(run.ID)
		return nil
	}

	ref := strings.TrimSpace(in.Issue)
	if ref == "" && defaultIssue != uuid.Nil {
		ref = defaultIssue.String()
	}
	issue, err := LoadIssue(ctx, q, workspace, ref)
	if errors.Is(err, ErrIssueNotFound) {
		return ErrValidation{Field: "condition.issue", Message: "the watched issue must be accessible in this workspace"}
	}
	if err != nil {
		return err
	}
	p.WatchedIssueID = pgconv.UUID(issue.ID)
	p.WatchedIssueIdentifier = FormatIssueIdentifier(workspace.IssuePrefix, issue.Number)
	p.WatchedIssueTitle = issue.Title

	switch in.Type {
	case "issue_status":
		if len(in.Statuses) == 0 {
			return ErrValidation{Field: "condition.statuses", Message: "provide at least one issue status key"}
		}
		keys, err := q.ListIssueStatusKeys(ctx, p.WorkspaceID)
		if err != nil {
			return fmt.Errorf("read workspace issue status keys: %w", err)
		}
		for _, key := range in.Statuses {
			if !slices.Contains(keys, key) {
				return InvalidWorkspaceEnumError("condition.statuses", key, keys, workspaceEnumListCap, "baton status list")
			}
		}
		p.WatchedStatuses = in.Statuses
	case "pull_request":
		if len(in.PRStates) == 0 {
			return ErrValidation{Field: "condition.pr_states", Message: "provide at least one pull request state"}
		}
		for _, state := range in.PRStates {
			if state != "merged" && state != "closed" && state != "checks_finished" {
				return ErrValidation{Field: "condition.pr_states", Message: "pull request states must be merged, closed or checks_finished"}
			}
		}
		p.WatchedPrStates = in.PRStates
	case "issue_assignee":
		id, err := prepareWatchedAssignee(ctx, q, p.WorkspaceID, in)
		if err != nil {
			return err
		}
		p.WatchedAssigneeType = in.AssigneeType
		p.WatchedAssigneeID = pgconv.UUID(id)
	case "issue_label":
		id, err := wakeupReferenceID(in.LabelID, "condition.label_id")
		if err != nil {
			return err
		}
		if _, err := q.GetLabel(ctx, db.GetLabelParams{WorkspaceID: p.WorkspaceID, ID: id}); err != nil {
			return wakeupReferenceError(err, "condition.label_id")
		}
		p.WatchedLabelID = pgconv.UUID(id)
	case "run_finished":
		p.WatchedOutcomes = []string{"completed", "failed", "cancelled"}
		if len(in.Outcomes) > 0 {
			for _, outcome := range in.Outcomes {
				if !terminalRun(outcome) {
					return ErrValidation{Field: "condition.outcomes", Message: "run outcomes must be completed, failed or cancelled"}
				}
			}
			p.WatchedOutcomes = in.Outcomes
		}
		if in.AgentID != nil {
			id, err := wakeupReferenceID(in.AgentID, "condition.agent_id")
			if err != nil {
				return err
			}
			if _, err := q.GetAgent(ctx, db.GetAgentParams{WorkspaceID: p.WorkspaceID, ID: id}); err != nil {
				return wakeupReferenceError(err, "condition.agent_id")
			}
			p.WatchedAgentID = pgconv.UUID(id)
		}
	case "member_comment":
		if in.MemberID != nil {
			id, err := uuid.Parse(strings.TrimSpace(*in.MemberID))
			if err != nil || id == uuid.Nil {
				return ErrValidation{Field: "condition.member_id", Message: "the watched member must be a valid UUID"}
			}
			_, err = q.GetMember(ctx, db.GetMemberParams{WorkspaceID: p.WorkspaceID, UserID: id})
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrValidation{Field: "condition.member_id", Message: "the watched commenter must be a workspace member"}
			}
			if err != nil {
				return fmt.Errorf("check watched member: %w", err)
			}
			p.WatchedMemberID = pgconv.UUID(id)
		}
	}
	return nil
}

func validateWakeupConditionFields(in *WakeupConditionInput) error {
	switch in.Type {
	case "issue_status", "issue_assignee", "issue_label", "children_done", "pull_request", "run_finished", "member_comment", "periodic", "review_decided":
	default:
		return InvalidEnumError("condition.type", in.Type, AllowedWakeupConditionTypes...)
	}
	if len(in.Statuses) != 0 && in.Type != "issue_status" ||
		len(in.PRStates) != 0 && in.Type != "pull_request" ||
		in.MemberID != nil && in.Type != "member_comment" ||
		(in.AssigneeID != nil || in.AssigneeType != "") && in.Type != "issue_assignee" ||
		in.LabelID != nil && in.Type != "issue_label" ||
		(in.RunID != nil || in.AgentID != nil || len(in.Outcomes) != 0) && in.Type != "run_finished" ||
		in.RunID != nil && (in.Issue != "" || in.AgentID != nil || len(in.Outcomes) != 0) ||
		in.Type == "periodic" && in.Issue != "" ||
		(in.IntervalMinutes != 0 || in.DailyTime != "" || in.TimeZone != "") && in.Type != "periodic" {
		return ErrValidation{Field: "condition", Message: "fields must match the selected condition type"}
	}
	return nil
}

func wakeupReferenceID(value *string, field string) (uuid.UUID, error) {
	if value != nil {
		id, err := uuid.Parse(strings.TrimSpace(*value))
		if err == nil && id != uuid.Nil {
			return id, nil
		}
	}
	return uuid.Nil, ErrValidation{Field: field, Message: "provide a valid UUID"}
}

func wakeupReferenceError(err error, field string) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrValidation{Field: field, Message: "the watched value must belong to this workspace"}
	}
	return fmt.Errorf("read %s: %w", field, err)
}

func prepareWatchedAssignee(ctx context.Context, q *db.Queries, wsID uuid.UUID, in *WakeupConditionInput) (uuid.UUID, error) {
	id, err := wakeupReferenceID(in.AssigneeID, "condition.assignee_id")
	if err != nil {
		return uuid.Nil, err
	}
	switch in.AssigneeType {
	case ActorMember:
		_, err = q.GetMember(ctx, db.GetMemberParams{WorkspaceID: wsID, UserID: id})
	case ActorAgent:
		_, err = q.GetAgent(ctx, db.GetAgentParams{WorkspaceID: wsID, ID: id})
	case ActorSquad:
		_, err = q.GetSquad(ctx, db.GetSquadParams{WorkspaceID: wsID, ID: id})
	default:
		return uuid.Nil, ErrValidation{Field: "condition.assignee_type", Message: "assignee type must be member, agent or squad"}
	}
	if err != nil {
		return uuid.Nil, wakeupReferenceError(err, "condition.assignee_id")
	}
	return id, nil
}

func readableWakeupRun(ctx context.Context, q *db.Queries, wsID, id, userID uuid.UUID) (db.Run, error) {
	run, err := q.GetRunInternal(ctx, db.GetRunInternalParams{WorkspaceID: wsID, ID: id})
	if err != nil {
		return db.Run{}, runLookupError(err)
	}
	if run.IssueID.Valid {
		_, err := visibleIssue(ctx, q, wsID, run.IssueID.Bytes)
		return run, err
	}
	if !run.ChatID.Valid {
		return db.Run{}, ErrRunNotFound
	}
	if _, fromRun := RunPrincipalFrom(ctx); fromRun {
		_, err := loadAccessibleWakeupChat(ctx, q, wsID, run.ChatID.Bytes, false)
		return run, err
	}
	if userID == uuid.Nil {
		return db.Run{}, ErrRunNotFound
	}
	_, err = q.GetChat(ctx, db.GetChatParams{WorkspaceID: wsID, ID: run.ChatID.Bytes, OwnerUserID: userID})
	return run, chatLookupError(err)
}

func isInaccessibleWakeupReference(err error) bool {
	return errors.Is(err, ErrIssueNotFound) || errors.Is(err, ErrRunNotFound) ||
		errors.Is(err, ErrChatNotFound) || errors.Is(err, ErrRunForbidden) || errors.Is(err, ErrChatForbidden)
}

func wakeupCreatorContext(ctx context.Context, q *db.Queries, w db.Wakeup) (context.Context, error) {
	wsID := w.WorkspaceID
	userID := w.CreatorUserID.Bytes
	if w.CreatedByType == ActorMember {
		userID = w.CreatedByID
	}
	var role string
	if userID != uuid.Nil {
		member, err := q.GetMember(ctx, db.GetMemberParams{WorkspaceID: wsID, UserID: userID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ctx, wakeupUnavailable("wakeup creator no longer belongs to the workspace")
		}
		if err != nil {
			return ctx, fmt.Errorf("read wakeup creator membership: %w", err)
		}
		role = member.Role
		ctx = WithViewer(ctx, userID, role)
	}
	if w.CreatedRunID.Valid {
		run, err := q.GetRunInternal(ctx, db.GetRunInternalParams{WorkspaceID: wsID, ID: w.CreatedRunID.Bytes})
		if errors.Is(err, pgx.ErrNoRows) {
			return ctx, wakeupUnavailable("creator run was deleted")
		}
		if err != nil {
			return ctx, fmt.Errorf("read wakeup creator run: %w", err)
		}
		agent, err := q.GetAgent(ctx, db.GetAgentParams{WorkspaceID: wsID, ID: w.CreatedByID})
		if errors.Is(err, pgx.ErrNoRows) || err == nil && agent.ArchivedAt.Valid {
			return ctx, wakeupUnavailable("wakeup creator agent is archived or deleted")
		}
		if err != nil {
			return ctx, fmt.Errorf("read wakeup creator agent: %w", err)
		}
		originID := userID
		if rOrigin := runRowOriginUserID(run); rOrigin.Valid {
			originID = rOrigin.Bytes
		}
		var boundProjectID uuid.UUID
		if run.IssueID.Valid {
			if boundIssue, bErr := q.GetIssue(ctx, db.GetIssueParams{WorkspaceID: wsID, ID: run.IssueID.Bytes}); bErr == nil && boundIssue.ProjectID.Valid {
				boundProjectID = boundIssue.ProjectID.Bytes
			}
		}
		var triggerID uuid.UUID
		var triggerRole string
		if run.TriggeredByType == ActorMember {
			triggerID = run.TriggeredByID
			if triggerID == userID {
				triggerRole = role
			}
		}
		ctx = WithRunPrincipal(ctx, RunPrincipal{
			RunID: run.ID, AgentID: agent.ID, WorkspaceID: wsID,
			Scope: runScope(run), IssueID: run.IssueID.Bytes, ChatID: run.ChatID.Bytes, BoundProjectID: boundProjectID,
			IsChiefOfStaff: agent.IsChiefOfStaff, TriggerUserID: triggerID, TriggerUserRole: triggerRole,
			OriginUserID: originID, OriginUserRole: role,
		}, "")
	} else if userID != uuid.Nil {
		ctx = WithMemberActor(ctx, userID)
	}
	return ctx, nil
}

func checkWakeupDestinationAccess(ctx context.Context, q *db.Queries, w db.Wakeup) error {
	var err error
	if w.ChatID.Valid {
		_, err = loadAccessibleWakeupChat(ctx, q, w.WorkspaceID, w.ChatID.Bytes, false)
	} else {
		err = checkIssueWakeupAccess(ctx, w.WorkspaceID, w.IssueID.Bytes)
		if err == nil {
			_, err = visibleIssue(ctx, q, w.WorkspaceID, w.IssueID.Bytes)
		}
	}
	if isInaccessibleWakeupReference(err) {
		return wakeupUnavailable("wakeup destination was deleted or is no longer accessible to the creator")
	}
	return err
}
