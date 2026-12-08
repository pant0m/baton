package service_test

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"baton/server/internal/service"
	"baton/server/internal/testutil"
)

func inboxRowsByTab(t *testing.T, inbox *service.InboxService, ws, user uuid.UUID, tab string) []service.InboxItemView {
	t.Helper()
	list, err := inbox.List(t.Context(), ws, user, tab, 50)
	if err != nil {
		t.Fatal(err)
	}
	return list.Items
}

// openInboxNotifications reads a member's unarchived notifications one by one; inbox rows group them by issue.
func openInboxNotifications(t *testing.T, pool *pgxpool.Pool, ws, user uuid.UUID) []service.InboxItemView {
	t.Helper()
	rows, err := pool.Query(t.Context(), `
		SELECT id, issue_id, kind, details, read_at, snoozed_until FROM inbox_items
		WHERE workspace_id = $1 AND user_id = $2 AND archived_at IS NULL
		ORDER BY created_at DESC, id DESC`, ws, user)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []service.InboxItemView
	for rows.Next() {
		var item service.InboxItemView
		if err := rows.Scan(&item.ID, &item.IssueID, &item.Kind, &item.Details, &item.ReadAt, &item.SnoozedUntil); err != nil {
			t.Fatal(err)
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func notifyIssue(t *testing.T, inbox *service.InboxService, ws, user, issue uuid.UUID, kind string, details map[string]any) uuid.UUID {
	t.Helper()
	row, err := inbox.CreateInboxItem(t.Context(), service.CreateInboxItemInput{
		WorkspaceID: ws, UserID: user, IssueID: &issue, Kind: kind, Title: kind, ActorType: "system", Details: details,
	})
	if err != nil || row.ID == uuid.Nil {
		t.Fatalf("create %s notification: %v", kind, err)
	}
	return row.ID
}

func TestNewNotificationsWaitWithASnoozedIssue(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	inbox := service.NewInboxService(f.pool, f.q, statusClock)
	ctx := t.Context()
	issue := f.createRunIssue(t, "todo")
	first := notifyIssue(t, inbox, f.ws, f.owner, issue.ID, "comment_mention", nil)
	if _, err := inbox.Snooze(ctx, f.ws, f.owner, first, statusNow.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}

	notifyIssue(t, inbox, f.ws, f.owner, issue.ID, "comment_mention", map[string]any{"comment_id": uuid.New()})
	if rows := inboxRowsByTab(t, inbox, f.ws, f.owner, "inbox"); len(rows) != 0 {
		t.Fatalf("a reply on a snoozed issue reached the inbox: %+v", rows)
	}
	snoozed := inboxRowsByTab(t, inbox, f.ws, f.owner, "snoozed")
	if len(snoozed) != 1 || snoozed[0].ItemsCount != 2 {
		t.Fatalf("snoozed rows = %+v, want the reply waiting with the issue", snoozed)
	}
	if count, err := inbox.Count(ctx, f.ws, f.owner); err != nil || count.UnreadCount != 0 {
		t.Fatalf("unread while snoozed = %+v %v", count, err)
	}

	for _, wake := range []struct {
		kind    string
		details map[string]any
	}{
		{"comment_mention", map[string]any{"mentioned": true}},
		{"issue_assigned", nil},
		{"run_failed", nil},
	} {
		rows := inboxRowsByTab(t, inbox, f.ws, f.owner, "inbox")
		if len(rows) > 0 {
			if _, err := inbox.Snooze(ctx, f.ws, f.owner, rows[0].ID, statusNow.Add(time.Hour)); err != nil {
				t.Fatal(err)
			}
		}
		notifyIssue(t, inbox, f.ws, f.owner, issue.ID, wake.kind, wake.details)
		rows = inboxRowsByTab(t, inbox, f.ws, f.owner, "inbox")
		if len(rows) != 1 || !rows[0].Unread {
			t.Fatalf("%s did not bring the issue back: %+v", wake.kind, rows)
		}
		// The row says it came back early, like a snooze that ran out, and counts what arrived meanwhile.
		if rows[0].ReturnedAt == nil || rows[0].ReturnedAt.After(statusNow) || rows[0].SnoozeArrivals < 1 {
			t.Fatalf("%s brought the issue back without marking it returned: %+v", wake.kind, rows[0])
		}
		if got := inboxRowsByTab(t, inbox, f.ws, f.owner, "snoozed"); len(got) != 0 {
			t.Fatalf("%s left part of the issue snoozed: %+v", wake.kind, got)
		}
	}

	rows := inboxRowsByTab(t, inbox, f.ws, f.owner, "inbox")
	if _, err := inbox.Snooze(ctx, f.ws, f.owner, rows[0].ID, statusNow.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	notifyIssue(t, inbox, f.ws, f.owner, issue.ID, "comment_mention", nil)
	notifyIssue(t, inbox, f.ws, f.owner, issue.ID, "comment_mention", nil)
	inbox = service.NewInboxService(f.pool, f.q, func() time.Time { return statusNow.Add(2 * time.Minute) })
	rows = inboxRowsByTab(t, inbox, f.ws, f.owner, "inbox")
	if len(rows) != 1 || rows[0].SnoozeArrivals != 2 || rows[0].ReturnedAt == nil {
		t.Fatalf("returned row = %+v, want two notifications that came in while snoozed", rows)
	}
}

func TestBlockersFinishingBringsASnoozedIssueBack(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	inbox := service.NewInboxService(f.pool, f.q, statusClock)
	f.runs.Inbox = inbox
	f.issues.Runs = f.runs
	ctx := service.WithMemberActor(t.Context(), f.owner)
	blocked, blocker := f.createRunIssue(t, "todo"), f.createRunIssue(t, "todo")
	if err := f.issues.AddDependency(ctx, f.ws, blocked.Identifier, blocker.Identifier); err != nil {
		t.Fatal(err)
	}
	waiting := notifyIssue(t, inbox, f.ws, f.owner, blocked.ID, "comment_mention", nil)
	if _, err := inbox.Snooze(ctx, f.ws, f.owner, waiting, statusNow.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	done := "done"
	if _, err := f.issues.Update(ctx, f.ws, blocker.Identifier, service.IssueInput{StatusKey: &done}); err != nil {
		t.Fatal(err)
	}
	if rows := inboxRowsByTab(t, inbox, f.ws, f.owner, "inbox"); len(rows) != 1 || rows[0].ID != waiting {
		t.Fatalf("finishing the last blocker left the issue snoozed: %+v", rows)
	}
}

func TestStartingAnAgentArchivesOnlyTheActingMembersNotifications(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	inbox := service.NewInboxService(f.pool, f.q, statusClock)
	other := createWorkspaceUser(t, f.q, "inbox-trigger-other@example.test")
	testutil.AddWorkspaceMember(t, f.pool, f.ws, other, "member")
	ctx := service.WithMemberActor(t.Context(), f.owner)
	agent := service.Actor{Type: service.ActorAgent, ID: f.agent}

	issue := f.createRunIssue(t, "todo")
	own := notifyIssue(t, inbox, f.ws, f.owner, issue.ID, "comment_mention", nil)
	review := notifyIssue(t, inbox, f.ws, f.owner, issue.ID, "issue_blocked", nil)
	others := notifyIssue(t, inbox, f.ws, other, issue.ID, "comment_mention", nil)
	if _, err := f.issues.Update(ctx, f.ws, issue.Identifier, service.IssueInput{Assignee: &agent, SetAssignee: true}); err != nil {
		t.Fatal(err)
	}
	if rows := inboxRowsByTab(t, inbox, f.ws, f.owner, "archived"); len(rows) != 1 || rows[0].ItemsCount != 2 {
		t.Fatalf("archived rows of the member who started the agent = %+v (own %s, %s)", rows, own, review)
	}
	if rows := inboxRowsByTab(t, inbox, f.ws, other, "inbox"); len(rows) != 1 || rows[0].ID != others {
		t.Fatalf("another member's inbox = %+v", rows)
	}

	if _, err := f.pool.Exec(ctx, `UPDATE users SET notification_preferences = COALESCE(notification_preferences, '{}'::jsonb) || '{"auto_archive":"done"}' WHERE id = $1`, f.owner); err != nil {
		t.Fatal(err)
	}
	second := f.createRunIssue(t, "todo")
	notifyIssue(t, inbox, f.ws, f.owner, second.ID, "comment_mention", nil)
	if _, err := f.issues.Update(ctx, f.ws, second.Identifier, service.IssueInput{Assignee: &agent, SetAssignee: true}); err != nil {
		t.Fatal(err)
	}
	if rows := inboxRowsByTab(t, inbox, f.ws, f.owner, "inbox"); len(rows) != 1 || rows[0].IssueID == nil || *rows[0].IssueID != second.ID {
		t.Fatalf("starting an agent archived notifications of a member who only archives on done: %+v", rows)
	}
}

func TestAReviewRequestWakesASnoozedIssueAndWaitsForTheDecision(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	inbox := service.NewInboxService(f.pool, f.q, statusClock)
	f.issues.Inbox = inbox
	f.runs.Inbox = inbox
	ctx := service.WithMemberActor(t.Context(), f.owner)
	reviewer := createWorkspaceUser(t, f.q, "inbox-reviewer@example.test")
	testutil.AddWorkspaceMember(t, f.pool, f.ws, reviewer, service.RoleMember)
	reviewerCtx := service.WithMemberActor(t.Context(), reviewer)

	workflow := f.defaultWorkflow(t)
	for i := range workflow.Steps {
		if step := &workflow.Steps[i]; step.StatusKey == "in_review" {
			step.RequiresReview = true
			step.Handler = service.StepHandler{Type: service.ActorMember, ID: &reviewer}
		}
	}
	if _, err := f.WorkflowService.Update(ctx, f.ws, workflow.ID, service.WorkflowInput{Name: workflow.Name, Steps: workflow.Steps}); err != nil {
		t.Fatal(err)
	}
	issue, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
		Title: new("Needs a review"), StatusKey: new("in_progress"), Assignee: &f.actor, SetAssignee: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	waiting := notifyIssue(t, inbox, f.ws, reviewer, issue.ID, "comment_mention", nil)
	if _, err := inbox.Snooze(ctx, f.ws, reviewer, waiting, statusNow.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}

	if _, err := f.issues.Move(ctx, f.ws, issue.Identifier, service.IssueMoveInput{
		StatusKey: "in_review", Delivery: service.ReviewDelivery{Summary: "Ready"},
	}); err != nil {
		t.Fatal(err)
	}
	rows := inboxRowsByTab(t, inbox, f.ws, reviewer, "inbox")
	if len(rows) != 1 || rows[0].ItemsCount != 2 || rows[0].ReturnedAt == nil {
		t.Fatalf("reviewer rows after the review request = %+v, want the snoozed issue back with the request", rows)
	}
	if snoozed := inboxRowsByTab(t, inbox, f.ws, reviewer, "snoozed"); len(snoozed) != 0 {
		t.Fatalf("part of the issue stayed snoozed: %+v", snoozed)
	}

	// Asking an agent to look at the issue is handling it, but the review is still open.
	comments := service.NewCommentService(f.pool, f.q, statusClock, service.CommentHooks{})
	comments.Inbox = inbox
	comments.Runs = f.runs
	if _, err := comments.Create(reviewerCtx, f.ws, issue.Identifier, service.Actor{Type: service.ActorMember, ID: reviewer},
		service.CreateCommentInput{Body: "[@Runner](mention://agent/" + f.agent.String() + ") check the delivery"}); err != nil {
		t.Fatal(err)
	}
	if runs := f.listIssueRuns(t, issue.ID); len(runs) != 1 {
		t.Fatalf("the reviewer's comment started %d runs", len(runs))
	}
	open := openInboxNotifications(t, f.pool, f.ws, reviewer)
	if len(open) != 1 || open[0].Kind != "review_requested" {
		t.Fatalf("reviewer notifications before the decision = %+v, want only the review request", open)
	}

	// Once the review is decided it no longer asks the reviewer to act.
	var round uuid.UUID
	if err := f.pool.QueryRow(ctx, `SELECT id FROM issue_reviews WHERE workspace_id=$1 AND issue_id=$2 AND state='pending'`, f.ws, issue.ID).Scan(&round); err != nil {
		t.Fatal(err)
	}
	if _, err := f.issues.DecideReview(reviewerCtx, f.ws, issue.Identifier, service.ReviewDecision{ID: round, State: "returned", Reason: "Please add the missing test", BackStatusKey: "in_progress"}); err != nil {
		t.Fatal(err)
	}
	if open := openInboxNotifications(t, f.pool, f.ws, reviewer); len(open) != 0 {
		t.Fatalf("reviewer notifications after the decision = %+v, want none", open)
	}
}
