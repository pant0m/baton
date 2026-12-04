package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

type wakeupObservation struct {
	met           bool
	awaited, seen string
	eventAt       pgtype.Timestamptz
	eventID       pgtype.UUID
	matchedKeys   []string
}

type wakeupDispatch struct {
	wakeupObservation
	body, reason string
}

func observeWakeupCondition(ctx context.Context, q *db.Queries, w db.Wakeup) (wakeupObservation, error) {
	wsID := w.WorkspaceID
	if w.WatchedRunID.Valid {
		run, err := readableWakeupRun(ctx, q, wsID, w.WatchedRunID.Bytes, w.CreatorUserID.Bytes)
		if isInaccessibleWakeupReference(err) {
			return wakeupObservation{}, wakeupUnavailable("watched run was deleted or is no longer accessible to the creator")
		}
		return wakeupObservation{
			met: terminalRun(run.Status), seen: fmt.Sprintf("Run %s is %s.", run.ID, run.Status),
			awaited: fmt.Sprintf("Run %s reaches a terminal state.", run.ID),
		}, err
	}
	issue, err := visibleIssue(ctx, q, wsID, w.WatchedIssueID.Bytes)
	if errors.Is(err, ErrIssueNotFound) {
		return wakeupObservation{}, wakeupUnavailable("watched issue was deleted or is no longer accessible to the creator")
	}
	if err != nil {
		return wakeupObservation{}, err
	}

	ref := w.WatchedIssueIdentifier
	switch w.ConditionType {
	case "issue_status":
		o := wakeupObservation{
			awaited: fmt.Sprintf("%s reaches one of: %s.", ref, strings.Join(w.WatchedStatuses, ", ")),
			seen:    fmt.Sprintf("%s is in %s.", ref, issue.StatusKey),
		}
		if w.Mode == "once" && slices.Contains(w.WatchedStatuses, issue.StatusKey) {
			o.met = true
			return o, nil
		}
		return observeWakeupField(ctx, q, w, o)
	case "issue_assignee":
		return observeWakeupField(ctx, q, w, wakeupObservation{
			awaited: fmt.Sprintf("%s is assigned to %s %s.", ref, w.WatchedAssigneeType, uuid.UUID(w.WatchedAssigneeID.Bytes)),
			seen:    fmt.Sprintf("No matching assignment was recorded on %s.", ref),
		})
	case "issue_label":
		return observeWakeupField(ctx, q, w, wakeupObservation{
			awaited: fmt.Sprintf("Label %s is added to %s.", uuid.UUID(w.WatchedLabelID.Bytes), ref),
			seen:    fmt.Sprintf("No matching label was added to %s.", ref),
		})
	case "review_decided":
		return observeWakeupField(ctx, q, w, wakeupObservation{
			awaited: fmt.Sprintf("A review decision on %s.", ref),
			seen:    fmt.Sprintf("No review decision was recorded on %s.", ref),
		})
	case "children_done":
		counts, err := q.CountIssueChildren(ctx, db.CountIssueChildrenParams{WorkspaceID: wsID, ParentID: pgconv.UUID(issue.ID)})
		o := wakeupObservation{
			awaited: fmt.Sprintf("All sub-issues of %s are done or closed.", ref),
			seen:    fmt.Sprintf("%s has %d of %d sub-issues done or closed.", ref, counts.Done, counts.Total),
		}
		if err != nil || counts.Total == 0 || counts.Total != counts.Done {
			return o, err
		}
		o.met = true
		o.matchedKeys = []string{"children_done"}
		if w.Mode == "repeat" && len(w.MatchedKeys) != 0 {
			o.met = false
			return o, nil
		}
		if w.Mode == "repeat" {
			origin, err := q.LatestChildWakeupOrigin(ctx, db.LatestChildWakeupOriginParams{WorkspaceID: wsID, ParentID: issue.ID})
			o.met = !origin.Valid || origin.Bytes != w.ID
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return o, err
			}
		}
		return o, nil
	case "pull_request":
		return observeWakeupPR(ctx, q, w, issue.ID)
	case "member_comment":
		return observeWakeupComment(ctx, q, w)
	case "run_finished":
		return observeWakeupIssueRun(ctx, q, w)
	default:
		return wakeupObservation{}, wakeupUnavailable("unknown stored wakeup condition")
	}
}

func wakeupCursor(w db.Wakeup) time.Time {
	if w.EventAt.Valid {
		return w.EventAt.Time
	}
	return w.CreatedAt
}

func observeWakeupField(ctx context.Context, q *db.Queries, w db.Wakeup, o wakeupObservation) (wakeupObservation, error) {
	event, err := q.WatchWakeupField(ctx, db.WatchWakeupFieldParams{
		WorkspaceID: w.WorkspaceID, IssueID: w.WatchedIssueID.Bytes, WakeupID: w.ID,
		After: wakeupCursor(w), AfterID: w.EventID, Field: w.ConditionType, Statuses: w.WatchedStatuses,
		AssigneeType: w.WatchedAssigneeType, AssigneeID: uuid.UUID(w.WatchedAssigneeID.Bytes).String(),
		LabelID: uuid.UUID(w.WatchedLabelID.Bytes).String(),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return o, nil
	}
	if err != nil {
		return o, err
	}
	o.met = true
	o.eventAt, o.eventID = pgconv.Timestamptz(event.CreatedAt), pgconv.UUID(event.PublicID)
	o.seen = o.awaited
	if w.ConditionType == "issue_status" {
		var change activityDifference[string]
		if err := json.Unmarshal(event.Details, &change); err != nil {
			return o, fmt.Errorf("decode watched status change: %w", err)
		}
		o.seen = fmt.Sprintf("%s changed status from %s to %s.", w.WatchedIssueIdentifier, change.From, change.To)
	}
	if w.ConditionType == "review_decided" {
		o.seen = fmt.Sprintf("Review decision on %s: %s.", w.WatchedIssueIdentifier, strings.TrimPrefix(event.Action, "review_"))
	}
	return o, nil
}

func observeWakeupComment(ctx context.Context, q *db.Queries, w db.Wakeup) (wakeupObservation, error) {
	ref := w.WatchedIssueIdentifier
	who := "a workspace member"
	if w.WatchedMemberID.Valid {
		who = fmt.Sprintf("workspace member %s", uuid.UUID(w.WatchedMemberID.Bytes))
	}
	o := wakeupObservation{
		awaited: fmt.Sprintf("A comment from %s on %s.", who, ref),
		seen:    fmt.Sprintf("No matching member comment was posted on %s.", ref),
	}
	event, err := q.WatchWakeupMemberComment(ctx, db.WatchWakeupMemberCommentParams{
		WorkspaceID: w.WorkspaceID, IssueID: w.WatchedIssueID.Bytes, MemberID: w.WatchedMemberID, After: wakeupCursor(w), AfterID: w.EventID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return o, nil
	}
	if err != nil {
		return o, err
	}
	o.met, o.seen = true, fmt.Sprintf("A matching member commented on %s.", ref)
	o.eventAt, o.eventID = pgconv.Timestamptz(event.CreatedAt), pgconv.UUID(event.ID)
	return o, nil
}

func observeWakeupIssueRun(ctx context.Context, q *db.Queries, w db.Wakeup) (wakeupObservation, error) {
	ref := w.WatchedIssueIdentifier
	who := "an agent"
	if w.WatchedAgentID.Valid {
		who = fmt.Sprintf("agent %s", uuid.UUID(w.WatchedAgentID.Bytes))
	}
	o := wakeupObservation{
		awaited: fmt.Sprintf("A run by %s on %s finishes with one of: %s.", who, ref, strings.Join(w.WatchedOutcomes, ", ")),
		seen:    fmt.Sprintf("No matching run finished on %s.", ref),
	}
	event, err := q.WatchWakeupIssueRun(ctx, db.WatchWakeupIssueRunParams{
		WorkspaceID: w.WorkspaceID, IssueID: w.WatchedIssueID, Outcomes: w.WatchedOutcomes,
		After: pgconv.Timestamptz(wakeupCursor(w)), AfterID: w.EventID, AgentID: w.WatchedAgentID, WakeupID: w.ID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return o, nil
	}
	if err != nil {
		return o, err
	}
	o.met, o.seen = true, fmt.Sprintf("Run %s on %s finished as %s.", event.ID, ref, event.Status)
	o.eventAt, o.eventID = event.FinishedAt, pgconv.UUID(event.ID)
	return o, nil
}

func observeWakeupPR(ctx context.Context, q *db.Queries, w db.Wakeup, issueID uuid.UUID) (wakeupObservation, error) {
	ref := w.WatchedIssueIdentifier
	prs, err := q.ListIssuePullRequests(ctx, db.ListIssuePullRequestsParams{WorkspaceID: w.WorkspaceID, IssueID: issueID})
	o := wakeupObservation{
		awaited: fmt.Sprintf("A pull request linked to %s reaches one of: %s.", ref, strings.Join(w.WatchedPrStates, ", ")),
		seen:    fmt.Sprintf("None of the %d pull requests linked to %s changed to a watched state.", len(prs), ref),
	}
	for _, pr := range prs {
		if slices.Contains(w.WatchedPrStates, pr.State) {
			o.matchPR(w, pr.ID.String()+":"+pr.State, fmt.Sprintf("A pull request linked to %s is %s.", ref, pr.State))
		}
		if slices.Contains(w.WatchedPrStates, "checks_finished") && (pr.CiStatus == "passed" || pr.CiStatus == "failed") {
			o.matchPR(w, pr.ID.String()+":checks:"+pr.CiStatus, fmt.Sprintf("Checks on a pull request linked to %s %s.", ref, pr.CiStatus))
		}
	}
	slices.Sort(o.matchedKeys)
	return o, err
}

func (o *wakeupObservation) matchPR(w db.Wakeup, key, seen string) {
	o.matchedKeys = append(o.matchedKeys, key)
	if !o.met && (w.Mode == "once" || !slices.Contains(w.MatchedKeys, key)) {
		o.met, o.seen = true, seen
	}
}

func wakeupDispatchBody(ctx context.Context, q *db.Queries, w db.Wakeup, now time.Time, manual bool) (wakeupDispatch, error) {
	var d wakeupDispatch
	if !manual && w.Kind == "time" && w.FireAt.After(now) {
		return d, nil
	}
	creatorCtx, err := wakeupCreatorContext(ctx, q, w)
	if err != nil {
		return d, err
	}
	if err := checkWakeupDestinationAccess(creatorCtx, q, w); err != nil {
		return d, err
	}
	if manual {
		d.reason, d.seen = "manual", "An immediate wakeup was requested."
		d.matchedKeys = w.MatchedKeys
		d.body = wakeupFollowupBody(w, d)
		return d, nil
	}

	switch {
	case w.Kind == "time":
		d.body, d.reason, d.seen = "[Scheduled Wakeup] "+w.Prompt, "time", "Scheduled time reached."
	case w.ConditionType == "periodic":
		d.awaited = "A scheduled periodic check."
		if !w.FireAt.After(now) {
			d.reason, d.seen = "deadline", "The periodic schedule ended."
		} else if !w.NextFireAt.Time.After(now) {
			d.reason, d.seen = "periodic", "The next scheduled check is due."
		}
	default:
		d.wakeupObservation, err = observeWakeupCondition(creatorCtx, q, w)
		if err != nil {
			return d, fmt.Errorf("evaluate wakeup condition: %w", err)
		}
		switch {
		case !w.FireAt.After(now):
			d.reason = "deadline"
		case d.met:
			d.reason = "condition_met"
		}
	}
	if d.reason != "" && w.Kind != "time" && (d.reason != "deadline" || w.DeadlineAction == "wake") {
		d.body = wakeupFollowupBody(w, d)
	}
	return d, nil
}

func wakeupFollowupBody(w db.Wakeup, d wakeupDispatch) string {
	awaited := d.awaited
	if awaited == "" {
		awaited = "A scheduled follow-up."
	}
	var guidance strings.Builder
	guidance.WriteString("Re-verify the live state before reporting, and start by reminding the user what they asked you to watch.\n")
	guidance.WriteString("Do not perform irreversible actions without explicit user confirmation in this chat.\n")
	switch {
	case d.reason == "deadline":
		guidance.WriteString("This wait reached its deadline without the condition firing. Report where things currently stand and ask whether to keep waiting or change course; do not check in silently.")
	case w.ConditionType == "periodic" && w.Mode == "repeat":
		guidance.WriteString("This is a periodic check. If nothing needs the user's attention, call `baton wakeup checkin --note \"...\"` (or `baton_wakeup_checkin`) and exit quietly so the chat stays uncluttered. If the monitored work is finished, report the result and cancel this wakeup with `baton wakeup cancel " + w.ID.String() + "`.")
	case w.Mode == "repeat":
		guidance.WriteString("This is a recurring watch. If the observation needs no user-visible update, call `baton wakeup checkin --note \"...\"` (or `baton_wakeup_checkin`) to stay quiet. Cancel this wakeup (`baton wakeup cancel " + w.ID.String() + "`) once the overall goal is complete.")
	default:
		guidance.WriteString("If nothing needs the user's attention, you may call `baton wakeup checkin --note \"...\"` (or `baton_wakeup_checkin`) to avoid chat clutter; otherwise send a concise report.")
	}
	return fmt.Sprintf("[Follow-up Wakeup]\nWakeup ID: %s\nAwaited: %s\nFired because: %s\nObserved: %s\nScheduled at: %s\n\n%s\n\nYour earlier instruction:\n%s",
		w.ID.String(), awaited, d.reason, d.seen, w.CreatedAt.UTC().Format(time.RFC3339Nano), guidance.String(), w.Prompt)
}

func markWakeupFired(ctx context.Context, q *db.Queries, w db.Wakeup, runID uuid.UUID, d wakeupDispatch, now time.Time) (db.Wakeup, error) {
	p := db.MarkWakeupFiredParams{
		WorkspaceID: w.WorkspaceID, ID: w.ID, FiredRunID: runID, FiredReason: d.reason, Observed: d.seen, UpdatedAt: now,
		Status: "fired", EventAt: w.EventAt, EventID: w.EventID, MatchedKeys: d.matchedKeys,
	}
	if d.eventAt.Valid {
		p.EventAt, p.EventID = d.eventAt, d.eventID
	}
	if w.Mode == "repeat" && d.reason != "deadline" && w.FireAt.After(now) && w.FireCount+1 < w.MaxFires {
		p.Status = "pending"
		if w.ConditionType == "periodic" {
			next, err := nextWakeupSlot(now, w.NextFireAt.Time, w.IntervalMinutes, w.DailyTime, w.TimeZone)
			if err != nil {
				return db.Wakeup{}, err
			}
			p.NextFireAt = pgconv.Timestamptz(next)
		}
	}
	row, err := q.MarkWakeupFired(ctx, p)
	if err != nil {
		return db.Wakeup{}, fmt.Errorf("mark wakeup fired: %w", err)
	}
	return row, nil
}
