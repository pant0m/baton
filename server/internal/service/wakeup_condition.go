package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

type WakeupConditionInput struct {
	Type     string   `json:"type"`
	Issue    string   `json:"issue,omitempty"`
	Statuses []string `json:"statuses,omitempty"`
	PRStates []string `json:"pr_states,omitempty"`
	RunID    *string  `json:"run_id,omitempty"`
	MemberID *string  `json:"member_id,omitempty"`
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
}

func prepareWakeup(ctx context.Context, q *db.Queries, p *db.CreateWakeupParams, in *WakeupConditionInput, defaultIssue uuid.UUID) error {
	p.Kind = "time"
	if run, ok := RunPrincipalFrom(ctx); ok {
		p.CreatedRunID = pgconv.NonNilUUID(run.RunID)
		p.CreatorUserID = pgconv.NonNilUUID(run.TriggerUserID)
	} else if p.CreatedByType == ActorMember {
		p.CreatorUserID = pgconv.UUID(p.CreatedByID)
	}
	if in == nil {
		return nil
	}
	p.Kind, p.ConditionType = "condition", in.Type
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

	if in.Type == "run_finished" {
		if in.RunID == nil {
			return ErrValidation{Field: "condition.run_id", Message: "a run UUID is required"}
		}
		if in.Issue != "" || len(in.Statuses)+len(in.PRStates) != 0 || in.MemberID != nil {
			return ErrValidation{Field: "condition", Message: "run_finished accepts only run_id"}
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

	switch in.Type {
	case "issue_status", "children_done", "pull_request", "member_comment":
	default:
		return ErrValidation{Field: "condition.type", Message: "unknown wakeup condition"}
	}
	if in.RunID != nil || in.MemberID != nil && in.Type != "member_comment" ||
		len(in.Statuses) > 0 && in.Type != "issue_status" || len(in.PRStates) > 0 && in.Type != "pull_request" {
		return ErrValidation{Field: "condition", Message: "fields must match the selected condition type"}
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
				return ErrValidation{Field: "condition.statuses", Message: "unknown issue status key"}
			}
		}
		p.WatchedStatuses = in.Statuses
	case "pull_request":
		if len(in.PRStates) == 0 {
			return ErrValidation{Field: "condition.pr_states", Message: "provide at least one pull request state"}
		}
		for _, state := range in.PRStates {
			if state != "merged" && state != "closed" {
				return ErrValidation{Field: "condition.pr_states", Message: "pull request states must be merged or closed"}
			}
		}
		p.WatchedPrStates = in.PRStates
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
		ctx = WithRunPrincipal(ctx, RunPrincipal{
			RunID: run.ID, AgentID: agent.ID, WorkspaceID: wsID,
			Scope: runScope(run), IssueID: run.IssueID.Bytes, ChatID: run.ChatID.Bytes,
			IsChiefOfStaff: agent.IsChiefOfStaff, TriggerUserID: userID, TriggerUserRole: role,
		}, "")
	} else if userID != uuid.Nil {
		ctx = WithMemberActor(ctx, userID)
	}
	return ctx, nil
}

func observeWakeupCondition(ctx context.Context, q *db.Queries, w db.Wakeup) (bool, string, string, error) {
	wsID := w.WorkspaceID
	if w.ConditionType == "run_finished" {
		run, err := readableWakeupRun(ctx, q, wsID, w.WatchedRunID.Bytes, w.CreatorUserID.Bytes)
		if isInaccessibleWakeupReference(err) {
			return false, "", "", wakeupUnavailable("watched run was deleted or is no longer accessible to the creator")
		}
		return terminalRun(run.Status), fmt.Sprintf("Run %s is %s.", run.ID, run.Status),
			fmt.Sprintf("Run %s reaches a terminal state.", run.ID), err
	}
	issue, err := visibleIssue(ctx, q, wsID, w.WatchedIssueID.Bytes)
	if errors.Is(err, ErrIssueNotFound) {
		return false, "", "", wakeupUnavailable("watched issue was deleted or is no longer accessible to the creator")
	}
	if err != nil {
		return false, "", "", err
	}
	ref := w.WatchedIssueIdentifier
	switch w.ConditionType {
	case "issue_status":
		return slices.Contains(w.WatchedStatuses, issue.StatusKey), fmt.Sprintf("%s is in %s.", ref, issue.StatusKey),
			fmt.Sprintf("%s reaches one of: %s.", ref, strings.Join(w.WatchedStatuses, ", ")), nil
	case "children_done":
		counts, err := q.CountIssueChildren(ctx, db.CountIssueChildrenParams{WorkspaceID: wsID, ParentID: pgconv.UUID(issue.ID)})
		return counts.Total > 0 && counts.Total == counts.Done,
			fmt.Sprintf("%s has %d of %d sub-issues done or closed.", ref, counts.Done, counts.Total),
			fmt.Sprintf("All sub-issues of %s are done or closed.", ref), err
	case "pull_request":
		prs, err := q.ListIssuePullRequests(ctx, db.ListIssuePullRequestsParams{WorkspaceID: wsID, IssueID: issue.ID})
		awaited := fmt.Sprintf("A pull request linked to %s reaches one of: %s.", ref, strings.Join(w.WatchedPrStates, ", "))
		for _, pr := range prs {
			if slices.Contains(w.WatchedPrStates, pr.State) {
				return true, fmt.Sprintf("A pull request linked to %s is %s.", ref, pr.State), awaited, nil
			}
		}
		return false, fmt.Sprintf("None of the %d pull requests linked to %s reached a watched state.", len(prs), ref), awaited, err
	case "member_comment":
		_, err := q.WatchWakeupMemberComment(ctx, db.WatchWakeupMemberCommentParams{
			WorkspaceID: wsID, IssueID: issue.ID, MemberID: w.WatchedMemberID, After: w.CreatedAt,
		})
		who := "a workspace member"
		if w.WatchedMemberID.Valid {
			who = fmt.Sprintf("workspace member %s", uuid.UUID(w.WatchedMemberID.Bytes))
		}
		awaited := fmt.Sprintf("A comment from %s on %s.", who, ref)
		if errors.Is(err, pgx.ErrNoRows) {
			return false, fmt.Sprintf("No matching member comment was posted on %s.", ref), awaited, nil
		}
		return err == nil, fmt.Sprintf("A matching member commented on %s.", ref), awaited, err
	default:
		return false, "", "", wakeupUnavailable("unknown stored wakeup condition")
	}
}

func wakeupDispatchBody(ctx context.Context, q *db.Queries, w db.Wakeup, now time.Time) (body, reason, observed string, err error) {
	if w.Kind == "time" {
		if w.FireAt.After(now) {
			return "", "", "", nil
		}
		return "[Scheduled Wakeup] " + w.Prompt, "time", "Scheduled time reached.", nil
	}
	creatorCtx, err := wakeupCreatorContext(ctx, q, w)
	if err != nil {
		return "", "", "", err
	}
	met, observed, awaited, err := observeWakeupCondition(creatorCtx, q, w)
	if err != nil {
		return "", "", "", fmt.Errorf("evaluate wakeup condition: %w", err)
	}
	switch {
	case met:
		reason = "condition_met"
	case !w.FireAt.After(now):
		reason = "deadline"
	default:
		return "", "", "", nil
	}
	if err := checkWakeupDestinationAccess(creatorCtx, q, w); err != nil {
		return "", "", "", err
	}
	body = fmt.Sprintf("[Follow-up Wakeup]\nAwaited: %s\nFired because: %s\nObserved: %s\n\nRe-verify the current state before reporting. Start by reminding the user what they asked for.\n\nYour earlier instruction:\n%s", awaited, reason, observed, w.Prompt)
	return body, reason, observed, nil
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
