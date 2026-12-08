package service_test

import (
	"baton/server/internal/service"
	"baton/server/internal/testutil"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
	"baton/server/pkg/protocol"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/google/uuid"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestProjectlessAgentDeliveryAndReturn(t *testing.T) {
	t.Parallel()
	for _, early := range []bool{false, true} {
		for _, reuse := range []bool{false, true} {
			t.Run(fmt.Sprintf("returnBeforeFinish=%t/reuse=%t", early, reuse), func(t *testing.T) { testDeliveryReturn(t, early, reuse, nil) })
		}
	}
}

func TestLegacyRepairSessionCannotReplaceContinuation(t *testing.T) {
	t.Parallel()
	testDeliveryReturn(t, false, true, func(f *runFixture, b *protocol.RunExecutionBundle) {
		ctx := t.Context()
		req := f.finishRequest("completed", "")
		req.SessionID = "verification-only"
		if err := f.runs.UpdateSession(ctx, f.ws, f.owner, b.Run.ID, protocol.SessionUpdateRequest{RuntimeID: req.RuntimeID, Generation: req.Generation, SessionID: req.SessionID}); err != nil {
			t.Fatal(err)
		}
		if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, b.Run.ID, req); err != nil {
			t.Fatal(err)
		}
		next, err := service.EnqueueIssueRunTx(ctx, f.q, f.ws, b.Issue.ID, f.agent, "assign", service.Actor{Type: service.ActorMember, ID: f.owner}, statusClock())
		if err != nil {
			t.Fatal(err)
		}
		got := f.mustClaim(t, next.ID)
		if got.Run.SessionID != b.Run.SessionID || got.Issue.ReviewFeedbackSynced || !got.Issue.DescriptionChanged {
			t.Fatalf("continuation=%q synced=%t changed=%t", got.Run.SessionID, got.Issue.ReviewFeedbackSynced, got.Issue.DescriptionChanged)
		}
	})
}

func TestRetrySavesOnlyConfirmedReviewFeedback(t *testing.T) {
	t.Parallel()
	for _, accepted := range []bool{true, false} {
		t.Run(fmt.Sprintf("confirmed=%t", accepted), func(t *testing.T) {
			testDeliveryReturn(t, false, true, func(f *runFixture, bundle *protocol.RunExecutionBundle) {
				req := f.finishRequest("failed", "transient")
				req.SessionID = bundle.Run.SessionID
				req.PromptAccepted = accepted
				result, err := f.runs.FinishRun(t.Context(), f.ws, f.owner, bundle.Run.ID, req)
				if err != nil || result.RetryRunID == nil {
					t.Fatalf("retry: %+v %v", result, err)
				}
				next := f.mustClaim(t, *result.RetryRunID)
				if next.Run.SessionID != req.SessionID || next.Issue.ReviewFeedbackSynced != accepted {
					t.Errorf("session=%q, feedback synced=%t, confirmed=%t", next.Run.SessionID, next.Issue.ReviewFeedbackSynced, accepted)
				}
			})
		})
	}
}

func testDeliveryReturn(t *testing.T, early, reuse bool, retry func(*runFixture, *protocol.RunExecutionBundle)) {
	f := newRunFixture(t)
	f.issues.Inbox = service.NewInboxService(f.pool, f.q, statusClock)
	f.runs.Inbox = f.issues.Inbox
	ctx := service.WithMemberActor(t.Context(), f.owner)
	agent := service.Actor{Type: "agent", ID: f.agent}
	reviewer := createWorkspaceUser(t, f.q, "delivery-owner@example.test")
	testutil.AddWorkspaceMember(t, f.pool, f.ws, reviewer, "member")
	creator := createWorkspaceUser(t, f.q, "delivery-creator@example.test")
	testutil.AddWorkspaceMember(t, f.pool, f.ws, creator, "member")
	owner := pgconv.UUID(reviewer)
	issue, err := f.issues.Create(service.WithMemberActor(ctx, creator), f.ws, service.Actor{Type: "member", ID: creator}, service.IssueInput{
		OwnerID: &owner, Title: new("Delivery"), Assignee: &agent, SetAssignee: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	bundle := f.claimCollaborationRun(t)
	f.startSteerable(t, bundle.Run.ID)
	principal, err := f.runs.AuthenticateRunToken(ctx, bundle.RunToken)
	if err != nil {
		t.Fatal(err)
	}
	runCtx := service.WithRunPrincipal(ctx, principal, bundle.RunToken)
	_, err = f.issues.Move(runCtx, f.ws, issue.Identifier, service.IssueMoveInput{StatusKey: "done"})
	if err == nil || !strings.Contains(err.Error(), "in_review") {
		t.Fatalf("completion error = %v", err)
	}
	comments := service.NewCommentService(f.pool, f.q, statusClock, service.CommentHooks{})
	if _, err = comments.Create(runCtx, f.ws, issue.Identifier, agent, service.CreateCommentInput{Body: "Signed delivery"}); err != nil {
		t.Fatal(err)
	}
	moved, err := f.issues.Move(runCtx, f.ws, issue.Identifier, service.IssueMoveInput{StatusKey: "in_review"})
	if err != nil || moved.Issue.AssigneeID.Bytes != reviewer {
		t.Fatalf("delivery assignee = %v, %v", moved.Issue.AssigneeID, err)
	}
	rounds, err := f.issues.Reviews(ctx, f.ws, issue.Identifier)
	if err != nil || len(rounds) != 1 || rounds[0].SourceRunID.Bytes != bundle.Run.ID || rounds[0].Delivery != "Signed delivery" {
		t.Fatalf("rounds = %+v, %v", rounds, err)
	}
	if _, err = f.issues.Move(ctx, f.ws, issue.Identifier, service.IssueMoveInput{StatusKey: "done"}); err == nil {
		t.Fatal("pending round was bypassed")
	}
	inbox, err := f.issues.Inbox.List(ctx, f.ws, reviewer, "inbox", 50)
	if err != nil || !slices.ContainsFunc(inbox.Items, func(item service.InboxItemView) bool {
		return item.Kind == "review_requested" && item.Body == "" && item.IssueID != nil && *item.IssueID == issue.ID
	}) {
		t.Fatal(inbox, err)
	}
	upload := func(b *protocol.RunExecutionBundle, body string) {
		_, err := f.runs.UploadDiff(ctx, f.ws, f.owner, b.Run.ID, protocol.UploadRunDiffRequest{RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation, Cumulative: true, BaseSHA: "abc", HeadSHA: "def", BranchName: "baton/task", Directory: "/work", TargetBranch: "main", Files: []protocol.RunDiffFile{{Path: "file.go", Status: "M", Additions: 1}}, PatchText: body})
		if err != nil {
			t.Fatal(err)
		}
	}
	upload(bundle, "first")
	line, err := f.issues.CreateReviewLineComment(service.WithMemberActor(ctx, reviewer), f.ws, issue.Identifier, rounds[0].ID, service.CreateReviewLineCommentInput{FilePath: "file.go", LineSide: "new", LineNumber: 1, Body: "Use the new value"})
	if err != nil {
		t.Fatal(err)
	}
	finish := func() {
		req := f.finishRequest("completed", "")
		if reuse {
			req.SessionID = "delivery-session"
		}
		if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, bundle.Run.ID, req); err != nil {
			t.Fatal(err)
		}
	}
	if !early {
		finish()
		items, err := f.runs.Inbox.List(ctx, f.ws, creator, "inbox", 50)
		// A finished run asks nothing of the creator; the review request is what does.
		if err != nil || slices.ContainsFunc(items.Items, func(item service.InboxItemView) bool { return item.Kind == "run_completed" }) {
			t.Errorf("creator got run_completed, err=%v", err)
		}
	}
	ws := service.NewWorkspaceService(f.pool, f.q, statusClock)
	if err := ws.RemoveMember(ctx, f.ws, f.owner, reviewer); err != nil {
		t.Fatal(err)
	}
	queue, err := f.issues.MyReviews(ctx, f.ws, f.owner)
	if err != nil || len(queue) != 1 || queue[0].ID != rounds[0].ID {
		t.Fatalf("replacement queue = %v, %v", queue, err)
	}
	returned, err := f.issues.DecideReview(ctx, f.ws, issue.Identifier, service.ReviewDecision{ID: rounds[0].ID, State: "returned", Reason: "Fix tests"})
	if err != nil || returned.Issue.AssigneeID.Bytes != f.agent {
		t.Fatalf("return = %+v, %v", returned, err)
	}
	if early {
		legacy := "Fix tests\n\n### Inline Code Review Comments\n- `[file.go:L1]` (new): Use the new value"
		if _, err := f.pool.Exec(ctx, "UPDATE issue_reviews SET decision_reason=$1 WHERE id=$2", legacy, rounds[0].ID); err != nil {
			t.Fatal(err)
		}
		if _, err := f.pool.Exec(ctx, "UPDATE issue_activities SET details=jsonb_set(details-'structured_reason','{reason}',to_jsonb($1::text)) WHERE issue_id=$2 AND action='review_returned'", legacy, issue.ID); err != nil {
			t.Fatal(err)
		}
		activities, _, err := f.issues.Activities(ctx, f.ws, issue.Identifier)
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range activities {
			if a.Action == "review_returned" && strings.Contains(string(a.Details), "Inline Code Review Comments") {
				t.Error("legacy block in activity")
			}
		}
	}
	returnedRounds, err := f.issues.Reviews(ctx, f.ws, issue.Identifier)
	if err != nil || len(returnedRounds) != 1 || returnedRounds[0].DecisionReason != "Fix tests" {
		t.Errorf("returned decision_reason = %q (err=%v), want exact human reason without appended markdown", returnedRounds[0].DecisionReason, err)
	}
	compat, err := f.issues.ReviewHistory(ctx, f.ws, issue.Identifier, false, false)
	if err != nil || len(compat) != 1 {
		t.Fatalf("default history: %v, %v", compat, err)
	}
	if !strings.Contains(compat[0].DecisionReason, line.Body) {
		t.Errorf("default history missing inline feedback: %q", compat[0].DecisionReason)
	}
	if early {
		finish()
	}
	second := f.claimCollaborationRun(t)
	if second.Issue.SessionSynced != reuse || reuse && !second.Issue.DescriptionChanged {
		t.Fatalf("session_synced=%v description_changed=%v", second.Issue.SessionSynced, second.Issue.DescriptionChanged)
	}
	if n := strings.Count(second.Issue.ReviewFeedback, line.Body); n != 1 {
		t.Errorf("feedback occurrences=%d, want 1", n)
	}
	if !strings.Contains(second.Issue.ReviewFeedback, line.Body) || !strings.Contains(second.Issue.ReviewFeedback, "[file.go:L1]") || !strings.Contains(second.Issue.ReviewFeedback, "Fix tests") {
		t.Fatal(second.Issue.ReviewFeedback)
	}
	f.startSteerable(t, second.Run.ID)
	if retry != nil {
		retry(&f, second)
		return
	}
	principal, err = f.runs.AuthenticateRunToken(ctx, second.RunToken)
	if err != nil {
		t.Fatal(err)
	}
	rc := service.WithRunPrincipal(ctx, principal, second.RunToken)
	if _, err = comments.Create(rc, f.ws, issue.Identifier, agent, service.CreateCommentInput{Body: "Signed delivery"}); err != nil {
		t.Fatal(err)
	}
	if _, err = f.issues.Move(rc, f.ws, issue.Identifier, service.IssueMoveInput{StatusKey: "in_review"}); err != nil {
		t.Fatal(err)
	}
	upload(second, "second")
	latest, err := f.issues.Reviews(ctx, f.ws, issue.Identifier)
	if err != nil || len(latest) != 2 || latest[0].Delivery != latest[1].Delivery || latest[0].SourceRunID == latest[1].SourceRunID {
		t.Fatal(latest, err)
	}
	newest, err := f.issues.ReviewHistory(ctx, f.ws, issue.Identifier, true, true)
	if err != nil || len(newest) != 1 || newest[0].ID != latest[0].ID {
		t.Fatalf("latest history = %v, err=%v", newest, err)
	}
	for i, want := range []string{"second", "first"} {
		view, err := f.issues.GetReviewDiff(ctx, f.ws, issue.Identifier, latest[i].ID)
		if err != nil || view.Diff == nil || view.Diff.PatchText != want || len(view.LineComments) != i {
			t.Fatal(view, err)
		}
	}
	result, err := f.issues.DecideReview(ctx, f.ws, issue.Identifier, service.ReviewDecision{ID: latest[0].ID, State: "approved"})
	if err != nil || result.Issue.StatusKey != "done" {
		t.Fatal(result, err)
	}
	if _, err := f.issues.Move(ctx, f.ws, issue.Identifier, service.IssueMoveInput{StatusKey: "in_progress"}); err != nil {
		t.Fatal(err)
	}
	reopened, err := f.issues.Reviews(ctx, f.ws, issue.Identifier)
	if err != nil || !reopened[0].InvalidatedAt.Valid {
		t.Fatalf("reopened approval invalidated=%v, err=%v", reopened[0].InvalidatedAt.Valid, err)
	}
}

func TestDeliveryCreatesOnlyReviewRequestInboxItem(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	inbox := service.NewInboxService(f.pool, f.q, statusClock)
	f.issues.Inbox = inbox
	f.runs.Inbox = inbox
	comments := service.NewCommentService(f.pool, f.q, statusClock, service.CommentHooks{})
	comments.Inbox = inbox

	creator := createWorkspaceUser(t, f.q, "squad-creator@example.test")
	testutil.AddWorkspaceMember(t, f.pool, f.ws, creator, "member")
	colleague := createWorkspaceUser(t, f.q, "squad-colleague@example.test")
	testutil.AddWorkspaceMember(t, f.pool, f.ws, colleague, "member")

	ownerCtx := service.WithMemberActor(t.Context(), f.owner)
	creatorCtx := service.WithMemberActor(t.Context(), creator)
	colleagueCtx := service.WithMemberActor(t.Context(), colleague)
	agent := service.Actor{Type: service.ActorAgent, ID: f.agent}

	// 1. Delivery to in_review: creator must receive ONLY review_requested (no redundant comment_mention or run_completed),
	// while an earlier unrelated comment_mention and a colleague @mentioned in the delivery comment still receive theirs.
	issue, err := f.issues.Create(creatorCtx, f.ws, service.Actor{Type: service.ActorMember, ID: creator}, service.IssueInput{
		Title:       new("Squad delivery inbox dedup"),
		Assignee:    &agent,
		SetAssignee: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	earlierComment, err := comments.Create(colleagueCtx, f.ws, issue.Identifier, service.Actor{Type: service.ActorMember, ID: colleague}, service.CreateCommentInput{
		Body: fmt.Sprintf("Heads up [@Creator](mention://member/%s)", creator),
	})
	if err != nil {
		t.Fatal(err)
	}

	bundle := f.claimCollaborationRun(t)
	f.startSteerable(t, bundle.Run.ID)
	principal, err := f.runs.AuthenticateRunToken(ownerCtx, bundle.RunToken)
	if err != nil {
		t.Fatal(err)
	}
	runCtx := service.WithRunPrincipal(ownerCtx, principal, bundle.RunToken)
	runMention, err := comments.Create(runCtx, f.ws, issue.Identifier, agent, service.CreateCommentInput{Body: fmt.Sprintf("Confirm release [@Creator](mention://member/%s)", creator)})
	if err != nil {
		t.Fatal(err)
	}
	delivery, err := comments.Create(runCtx, f.ws, issue.Identifier, agent, service.CreateCommentInput{
		Body: fmt.Sprintf("Delivered feature, FYI [@Colleague](mention://member/%s)", colleague),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.issues.Move(runCtx, f.ws, issue.Identifier, service.IssueMoveInput{StatusKey: "in_review", Delivery: service.ReviewDelivery{CommentID: &delivery.Comment.ID}}); err != nil {
		t.Fatal(err)
	}
	if _, err = f.runs.FinishRun(ownerCtx, f.ws, f.owner, bundle.Run.ID, f.finishRequest("completed", "")); err != nil {
		t.Fatal(err)
	}

	creatorInbox := service.InboxListResult{Items: openInboxNotifications(t, f.pool, f.ws, creator)}
	var deliveryItems []service.InboxItemView
	foundRunMention := false
	foundEarlierMention := false
	for _, item := range creatorInbox.Items {
		if item.IssueID == nil || *item.IssueID != issue.ID {
			continue
		}
		if item.Kind == "comment_mention" && strings.Contains(string(item.Details), earlierComment.Comment.ID.String()) {
			foundEarlierMention = true
			continue
		}
		if item.Kind == "comment_mention" && strings.Contains(string(item.Details), runMention.Comment.ID.String()) {
			foundRunMention = true
			continue
		}
		deliveryItems = append(deliveryItems, item)
	}
	if !foundRunMention {
		t.Error("explicit mention from delivering run disappeared")
	}
	if !foundEarlierMention {
		t.Fatalf("expected earlier unrelated comment_mention to be preserved, got %+v", creatorInbox.Items)
	}
	if len(deliveryItems) != 1 || deliveryItems[0].Kind != "review_requested" {
		var kinds []string
		for _, it := range deliveryItems {
			kinds = append(kinds, it.Kind)
		}
		t.Fatalf("creator delivery inbox items = %v (%+v), want only [review_requested]", kinds, deliveryItems)
	}

	colleagueInbox, err := inbox.List(colleagueCtx, f.ws, colleague, "inbox", 50)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(colleagueInbox.Items, func(item service.InboxItemView) bool {
		return item.Kind == "comment_mention" && item.IssueID != nil && *item.IssueID == issue.ID
	}) {
		t.Fatalf("expected colleague mentioned in delivery comment to still receive comment_mention, got %+v", colleagueInbox.Items)
	}

	// 2. A progress comment that mentions nobody and a completed run without a review round ask nothing of the creator.
	plainIssue, err := f.issues.Create(creatorCtx, f.ws, service.Actor{Type: service.ActorMember, ID: creator}, service.IssueInput{
		Title:       new("Progress run without review"),
		Assignee:    &agent,
		SetAssignee: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	plainBundle := f.claimCollaborationRun(t)
	f.startSteerable(t, plainBundle.Run.ID)
	plainPrincipal, err := f.runs.AuthenticateRunToken(ownerCtx, plainBundle.RunToken)
	if err != nil {
		t.Fatal(err)
	}
	plainRunCtx := service.WithRunPrincipal(ownerCtx, plainPrincipal, plainBundle.RunToken)
	if _, err = comments.Create(plainRunCtx, f.ws, plainIssue.Identifier, agent, service.CreateCommentInput{
		Body: "Need clarification on API schema before delivering.",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err = f.runs.FinishRun(ownerCtx, f.ws, f.owner, plainBundle.Run.ID, f.finishRequest("completed", "")); err != nil {
		t.Fatal(err)
	}

	afterPlainInbox, err := inbox.List(creatorCtx, f.ws, creator, "inbox", 50)
	if err != nil {
		t.Fatal(err)
	}
	hasPlainComment := slices.ContainsFunc(afterPlainInbox.Items, func(item service.InboxItemView) bool {
		return item.IssueID != nil && *item.IssueID == plainIssue.ID && item.Kind == "comment_mention"
	})
	hasPlainRunCompleted := slices.ContainsFunc(afterPlainInbox.Items, func(item service.InboxItemView) bool {
		return item.IssueID != nil && *item.IssueID == plainIssue.ID && item.Kind == "run_completed"
	})
	if hasPlainComment || hasPlainRunCompleted {
		t.Fatalf("expected no passive comment_mention (%v) or run_completed (%v), got %+v", hasPlainComment, hasPlainRunCompleted, afterPlainInbox.Items)
	}
}

func TestDeliveryInboxWriteOrder(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := t.Context()
	inbox := service.NewInboxService(f.pool, f.q, statusClock)
	for _, reviewFirst := range []bool{false, true} {
		t.Run(fmt.Sprintf("reviewFirst=%t", reviewFirst), func(t *testing.T) {
			issue := f.createRunIssue(t, "todo")
			run := f.seedRun(t, issue.ID)
			completed := service.CreateInboxItemInput{WorkspaceID: f.ws, IssueID: &issue.ID, UserID: f.owner, Kind: "run_completed", Details: map[string]any{"run_id": run}, DeliveryRunID: &run}
			review := service.CreateInboxItemInput{WorkspaceID: f.ws, IssueID: &issue.ID, UserID: f.owner, Kind: "review_requested", DeliveryRunID: &run}
			commentID := uuid.New()
			round, err := f.q.CreateIssueReview(ctx, db.CreateIssueReviewParams{WorkspaceID: f.ws, IssueID: issue.ID, ReviewerID: f.owner, SubmittedByType: "agent", SubmittedByID: f.agent, SourceRunID: pgconv.UUID(run), SourceCommentID: pgconv.UUID(commentID), SubmittedAt: statusClock()})
			if err != nil {
				t.Fatal(err)
			}
			review.Details = map[string]any{"review_id": round.ID}
			review.DeliveryCommentID = &commentID
			comment := service.CreateInboxItemInput{WorkspaceID: f.ws, IssueID: &issue.ID, UserID: f.owner, Kind: "comment_mention", Details: map[string]any{"comment_id": commentID, "passive": true}, DeliveryCommentID: &commentID}
			// A persisted round alone suppresses nothing. Keep notices the recipient already handled.
			readItem, err := inbox.CreateInboxItem(ctx, completed)
			if err != nil || readItem.ID == uuid.Nil {
				t.Fatalf("completion without delivered request: %v, %v", readItem.ID, err)
			}
			// Inbox actions cover the whole issue, so each notice gets its handled state directly.
			if _, err := f.pool.Exec(ctx, `UPDATE inbox_items SET read_at = $2 WHERE id = $1`, readItem.ID, statusClock()); err != nil {
				t.Fatal(err)
			}
			unreadItem, err := inbox.CreateInboxItem(ctx, comment)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := f.pool.Exec(ctx, `UPDATE inbox_items SET details = details || '{"marked_unread": true}' WHERE id = $1`, unreadItem.ID); err != nil {
				t.Fatal(err)
			}
			snoozed, err := inbox.CreateInboxItem(ctx, comment)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := f.pool.Exec(ctx, `UPDATE inbox_items SET snoozed_until = $2, returned_at = $2 WHERE id = $1`, snoozed.ID, statusClock().Add(time.Hour)); err != nil {
				t.Fatal(err)
			}
			items := []service.CreateInboxItemInput{completed, comment, review}
			if reviewFirst {
				items = []service.CreateInboxItemInput{review, comment, completed}
			}
			// Hold the recipient row until every writer is waiting, in the chosen order.
			lockCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			tx, pid := f.lockRunTestRow(t, lockCtx, "SELECT pg_backend_pid() FROM members WHERE workspace_id=$1 AND user_id=$2 FOR UPDATE", f.owner)
			done := make(chan error, len(items))
			for i, item := range items {
				go func() {
					_, err := inbox.CreateInboxItem(lockCtx, item)
					done <- err
				}()
				f.waitRunLock(t, lockCtx, pid, i+1)
			}
			if err := tx.Commit(lockCtx); err != nil {
				t.Fatal(err)
			}
			for range items {
				if err := <-done; err != nil {
					t.Fatal(err)
				}
			}
			list := service.InboxListResult{Items: openInboxNotifications(t, f.pool, f.ws, f.owner)}
			// The review request ends the snooze; the snoozed notice itself must survive.
			if !slices.ContainsFunc(list.Items, func(item service.InboxItemView) bool { return item.ID == snoozed.ID }) {
				t.Fatal("lost snoozed delivery notice")
			}
			if !slices.ContainsFunc(list.Items, func(item service.InboxItemView) bool { return item.ID == readItem.ID && item.ReadAt != nil }) {
				t.Fatal("lost read completion notice")
			}
			if !slices.ContainsFunc(list.Items, func(item service.InboxItemView) bool { return item.ID == unreadItem.ID && item.ReadAt == nil }) {
				t.Fatal("lost delivery notice explicitly marked unread")
			}
			count := 0
			for _, item := range list.Items {
				if item.IssueID != nil && *item.IssueID == issue.ID && item.Kind == "review_requested" {
					count++
				}
				if item.IssueID != nil && *item.IssueID == issue.ID && item.Kind != "review_requested" && item.ID != readItem.ID && item.ID != unreadItem.ID && item.ID != snoozed.ID {
					t.Errorf("extra %s", item.Kind)
				}
			}
			if count != 1 {
				t.Errorf("review requests=%d, want 1", count)
			}
		})
	}
}

func TestPrivateDeliverySelectsVisibleCreator(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	creator := addPhase3Member(t, f, "review-creator@example.test", service.RoleMember)
	owner := addPhase3Member(t, f, "review-owner@example.test", service.RoleMember)
	ctx := service.WithViewer(service.WithMemberActor(t.Context(), creator), creator, service.RoleMember)
	projects := service.NewProjectService(f.pool, f.q, statusClock, nil)
	project, err := projects.Create(ctx, f.ws, creator, service.ProjectInput{Name: new("Private delivery"), Visibility: new(service.ProjectVisibilityPrivate)})
	if err != nil {
		t.Fatal(err)
	}
	agent := service.Actor{Type: service.ActorAgent, ID: f.agent}
	issue, err := f.issues.Create(ctx, f.ws, service.Actor{Type: service.ActorMember, ID: creator}, service.IssueInput{
		Title: new("Delivery"), ProjectID: new(pgconv.UUID(project.ID)), OwnerID: new(pgconv.UUID(owner)), Assignee: &agent, SetAssignee: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	bundle := f.claimCollaborationRun(t)
	f.startSteerable(t, bundle.Run.ID)
	principal, err := f.runs.AuthenticateRunToken(ctx, bundle.RunToken)
	if err != nil {
		t.Fatal(err)
	}
	runCtx := service.WithRunPrincipal(t.Context(), principal, bundle.RunToken)
	comments := service.NewCommentService(f.pool, f.q, statusClock, service.CommentHooks{})
	if _, err := comments.Create(runCtx, f.ws, issue.Identifier, agent, service.CreateCommentInput{Body: "Delivered"}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.issues.Move(runCtx, f.ws, issue.Identifier, service.IssueMoveInput{StatusKey: "in_review"}); err != nil {
		t.Fatal(err)
	}
	rounds, err := f.issues.Reviews(ctx, f.ws, issue.Identifier)
	if err != nil || len(rounds) != 1 || rounds[0].ReviewerID != creator {
		t.Fatalf("visible creator was not selected, err=%v", err)
	}
}

func TestHumanMovesWithoutDeliveryRound(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	for _, key := range []string{"done", "blocked", "cancelled", "in_review"} {
		issue, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Manual move")})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.issues.Move(ctx, f.ws, issue.Identifier, service.IssueMoveInput{StatusKey: key}); err != nil {
			t.Fatal(key, err)
		}
		rounds, err := f.issues.Reviews(ctx, f.ws, issue.Identifier)
		if err != nil || len(rounds) != 0 {
			t.Fatal(rounds, err)
		}
	}
}

func TestUnownedAutomatedIssueCompletesWithoutReview(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	now := statusClock()
	ap := service.NewAutopilotService(f.pool, f.q, f.issues, func() time.Time { return now }, nil)
	f.issues.Inbox = service.NewInboxService(f.pool, f.q, statusClock)
	schedule, err := ap.Create(ctx, f.ws, f.owner, service.CreateAutopilotInput{Name: "Scheduled work", TriggerKind: "schedule", CronExpression: "* * * * *", Timezone: "UTC", IssueTitleTemplate: "Scheduled task", AssigneeType: "agent", AssigneeID: &f.agent})
	if err != nil || schedule.NextRunAt == nil {
		t.Fatal(schedule, err)
	}
	now = *schedule.NextRunAt
	ap.RunDueOnce(ctx)
	runs, err := ap.ListRuns(ctx, f.ws, schedule.ID, 10)
	if err != nil || len(runs) != 1 {
		t.Fatal(runs, err)
	}
	issue, err := f.issues.Get(ctx, f.ws, runs[0].IssueIdentifier)
	if err != nil {
		t.Fatal(err)
	}
	if issue.OwnerID.Valid || issue.CreatorType == "member" {
		t.Fatalf("scheduled creator = %s, owner = %v", issue.CreatorType, issue.OwnerID)
	}
	bundle := f.claimCollaborationRun(t)
	if bundle.Issue.DeliveryStatus != "done" {
		t.Fatal(bundle.Issue.DeliveryStatus)
	}
	if bundle.Issue.NoBlockedStatus {
		t.Fatal("the default workflow has a blocked status")
	}
	f.startSteerable(t, bundle.Run.ID)
	principal, err := f.runs.AuthenticateRunToken(ctx, bundle.RunToken)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.issues.Move(service.WithRunPrincipal(ctx, principal, bundle.RunToken), f.ws, issue.Identifier, service.IssueMoveInput{StatusKey: "done"}); err != nil {
		t.Fatal(err)
	}
	rounds, err := f.issues.Reviews(ctx, f.ws, issue.Identifier)
	if err != nil || len(rounds) != 0 {
		t.Fatal(rounds, err)
	}
	var requests int
	if err := f.pool.QueryRow(ctx, "SELECT count(*) FROM inbox_items WHERE workspace_id=$1 AND issue_id=$2 AND kind='review_requested'", f.ws, issue.ID).Scan(&requests); err != nil || requests != 0 {
		t.Fatal(requests, err)
	}

}

type acceptanceHub struct {
	call func(protocol.ReadyPullRequestRequest) (protocol.RPCResponsePayload, error)
}

func (h acceptanceHub) IsConnected(protocol.RuntimeTarget) bool { return true }
func (h acceptanceHub) CallRPC(_ context.Context, _ protocol.RuntimeTarget, method string, raw json.RawMessage, _ time.Duration) (protocol.RPCResponsePayload, error) {
	var req protocol.ReadyPullRequestRequest
	if method != protocol.RPCReadyPullRequest || json.Unmarshal(raw, &req) != nil {
		return protocol.RPCResponsePayload{}, errors.New("wrong RPC")
	}
	return h.call(req)
}

func pendingDeliveryPR(t *testing.T, f runFixture) (service.Issue, db.IssueReview, *service.VCSPRService) {
	t.Helper()
	ctx := service.WithMemberActor(t.Context(), f.owner)
	agent := service.Actor{Type: "agent", ID: f.agent}
	issue, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Ship"), Assignee: &agent, SetAssignee: true})
	if err != nil {
		t.Fatal(err)
	}
	b := f.claimCollaborationRun(t)
	f.startSteerable(t, b.Run.ID)
	principal, err := f.runs.AuthenticateRunToken(ctx, b.RunToken)
	if err != nil {
		t.Fatal(err)
	}
	rc := service.WithRunPrincipal(ctx, principal, b.RunToken)
	c := service.NewCommentService(f.pool, f.q, statusClock, service.CommentHooks{})
	if _, err = c.Create(rc, f.ws, issue.Identifier, agent, service.CreateCommentInput{Body: "Ready"}); err != nil {
		t.Fatal(err)
	}
	if _, err = f.issues.Move(rc, f.ws, issue.Identifier, service.IssueMoveInput{StatusKey: "in_review"}); err != nil {
		t.Fatal(err)
	}
	if _, err = f.runs.FinishRun(ctx, f.ws, f.owner, b.Run.ID, f.finishRequest("completed", "")); err != nil {
		t.Fatal(err)
	}
	rounds, err := f.issues.Reviews(ctx, f.ws, issue.Identifier)
	if err != nil || len(rounds) != 1 {
		t.Fatal(rounds, err)
	}
	key := []byte("0123456789abcdef0123456789abcdef")
	ws := service.NewWorkspaceService(f.pool, f.q, statusClock)
	ws.SetJWTSecret(key)
	if _, err = ws.UpdateCodeSettings(ctx, f.ws, f.actor, service.UpdateWorkspaceCodeSettingsInput{VCSWebhookSecret: new("hook-key")}); err != nil {
		t.Fatal(err)
	}
	vcs := service.NewVCSPRService(f.pool, f.q, f.issues, key, statusClock)
	vcs.UpsertFromShipRun(ctx, f.ws, issue.ID, "https://github.com/acme/demo/pull/12", "baton/task")
	return issue, rounds[0], vcs
}
func mergeDeliveryPR(t *testing.T, f runFixture, issue service.Issue, vcs *service.VCSPRService, n int) {
	t.Helper()
	ws, err := f.q.GetWorkspaceByID(t.Context(), f.ws)
	if err != nil {
		t.Fatal(err)
	}
	payload := []byte(fmt.Sprintf(`{"action":"closed","repository":{"full_name":"acme/demo"},"pull_request":{"number":%d,"title":"Ready","html_url":"https://github.com/acme/demo/pull/%d","state":"closed","merged":true,"head":{"ref":"baton/task"}}}`, n, n))
	mac := hmac.New(sha256.New, []byte("hook-key"))
	mac.Write(payload)
	headers := http.Header{}
	headers.Set("X-GitHub-Event", "pull_request")
	headers.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	if _, err := vcs.HandleWebhook(t.Context(), ws.Slug, headers, payload); err != nil {
		t.Fatal(err)
	}
}
func TestDeliveryApprovalRaceTimeoutAndAllPRsMerged(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	issue, r, vcs := pendingDeliveryPR(t, f)
	vcs.UpsertFromShipRun(ctx, f.ws, issue.ID, "https://github.com/acme/demo/pull/13", "baton/task2")
	decide := func(state string) error {
		_, err := f.issues.DecideReview(ctx, f.ws, issue.Identifier, service.ReviewDecision{ID: r.ID, State: state, Reason: "Reviewed"})
		return err
	}
	entered := make(chan struct{})
	release := make(chan struct{})
	f.issues.DaemonRPC = service.NewDaemonRPCService(f.q, acceptanceHub{func(req protocol.ReadyPullRequestRequest) (protocol.RPCResponsePayload, error) {
		if _, ok := req.Env["TEST_SECRET"]; ok {
			t.Error("unrelated credential sent")
		}
		close(entered)
		<-release
		return protocol.RPCResponsePayload{}, protocol.ErrRPCTimeout
	}}, nil, statusClock)
	first := make(chan error, 1)
	go func() { first <- decide("approved") }()
	select {
	case <-entered:
	case err := <-first:
		t.Fatal("RPC skipped", err)
	case <-time.After(5 * time.Second):
		t.Fatal("RPC did not start")
	}
	for _, state := range []string{"approved", "returned", "cancelled"} {
		if err := decide(state); !errors.Is(err, service.ErrReviewConflict) {
			t.Fatal(state, err)
		}
	}
	close(release)
	if err := <-first; !errors.Is(err, service.ErrRPCTimeout) {
		t.Fatal(err)
	}
	rounds, err := f.issues.Reviews(ctx, f.ws, issue.Identifier)
	if err != nil || rounds[0].State != "pending" || rounds[0].ProcessingID.Valid {
		t.Fatal(rounds, err)
	}
	started := make(chan struct{})
	finish := make(chan struct{})
	var once sync.Once
	f.issues.DaemonRPC = service.NewDaemonRPCService(f.q, acceptanceHub{func(protocol.ReadyPullRequestRequest) (protocol.RPCResponsePayload, error) {
		once.Do(func() { close(started); <-finish })
		return protocol.RPCResponsePayload{OK: true, Result: json.RawMessage(`{"ready":true}`)}, nil
	}}, nil, statusClock)
	go func() { first <- decide("approved") }()
	select {
	case <-started:
	case err := <-first:
		t.Fatal(err)
	case <-time.After(5 * time.Second):
		t.Fatal("retry did not start")
	}
	for _, state := range []string{"approved", "returned"} {
		if err := decide(state); !errors.Is(err, service.ErrReviewConflict) {
			t.Fatal(state, err)
		}
	}
	close(finish)
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	rounds, err = f.issues.Reviews(ctx, f.ws, issue.Identifier)
	if err != nil || !rounds[0].WaitingForMerge || rounds[0].State != "approved" {
		t.Fatal(rounds, err)
	}
	for _, tc := range []struct {
		number int
		want   string
	}{{12, "in_review"}, {13, "done"}} {
		mergeDeliveryPR(t, f, issue, vcs, tc.number)
		row, err := f.issues.Get(ctx, f.ws, issue.Identifier)
		if err != nil || row.StatusKey != tc.want {
			t.Fatal(row.StatusKey, err)
		}
	}
}

func TestDeliveryOfflineApproveOnlyAndEarlyMerge(t *testing.T) {
	t.Parallel()
	for _, only := range []bool{true, false} {
		f := newRunFixture(t)
		ctx := service.WithMemberActor(t.Context(), f.owner)
		issue, r, vcs := pendingDeliveryPR(t, f)
		d := service.ReviewDecision{ID: r.ID, State: "approved"}
		if _, err := f.issues.DecideReview(ctx, f.ws, issue.Identifier, d); !errors.Is(err, service.ErrRuntimeOffline) {
			t.Fatal(err)
		}
		if only {
			d.ApproveOnly = true
			res, err := f.issues.DecideReview(ctx, f.ws, issue.Identifier, d)
			if err != nil || res.Issue.StatusKey != "in_review" {
				t.Fatal(res, err)
			}
		}
		mergeDeliveryPR(t, f, issue, vcs, 12)
		row, err := f.issues.Get(ctx, f.ws, issue.Identifier)
		if err != nil || row.StatusKey != "done" {
			t.Fatal(row.StatusKey, err)
		}
		rounds, err := f.issues.Reviews(ctx, f.ws, issue.Identifier)
		if err != nil || rounds[0].State != "approved" {
			t.Fatal(rounds, err)
		}
	}
}

func TestHandledReviewStepRetainsExistingAgentCompletionRule(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	flow := workflowInput("Handled delivery", "in_progress", "in_review")
	for i := range flow.Steps {
		if flow.Steps[i].StatusKey == "in_review" {
			flow.Steps[i].Handler = service.StepHandler{Type: "member", ID: &f.owner}
		}
	}
	wf := f.create(t, flow)
	ps := service.NewProjectService(f.pool, f.q, statusClock, nil)
	proj, err := ps.Create(ctx, f.ws, f.owner, service.ProjectInput{Name: new("Handled")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.SwitchProjectWorkflow(ctx, f.ws, proj.ID, "owner", &wf.ID, nil); err != nil {
		t.Fatal(err)
	}
	agent := service.Actor{Type: "agent", ID: f.agent}
	issue, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Existing rule"), ProjectID: new(pgconv.UUID(proj.ID)), SetAssignee: true, Assignee: &agent})
	if err != nil {
		t.Fatal(err)
	}
	b := f.claimCollaborationRun(t)
	f.startSteerable(t, b.Run.ID)
	principal, err := f.runs.AuthenticateRunToken(ctx, b.RunToken)
	if err != nil {
		t.Fatal(err)
	}
	rc := service.WithRunPrincipal(ctx, principal, b.RunToken)
	if _, err = f.issues.Move(rc, f.ws, issue.Identifier, service.IssueMoveInput{StatusKey: "done"}); !errors.Is(err, service.ErrRunForbidden) {
		t.Fatalf("existing top-level guard = %v", err)
	}
	if _, err = f.issues.Move(rc, f.ws, issue.Identifier, service.IssueMoveInput{StatusKey: "in_review"}); err != nil {
		t.Fatal(err)
	}
	rounds, err := f.issues.Reviews(ctx, f.ws, issue.Identifier)
	if err != nil || len(rounds) != 0 {
		t.Fatal(rounds, err)
	}
}

func TestDepartingDeliveryReviewerFallsBackToWorkspaceOwner(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	reviewer := createWorkspaceUser(t, f.q, "departed@example.test")
	testutil.AddWorkspaceMember(t, f.pool, f.ws, reviewer, "member")
	agent := service.Actor{Type: "agent", ID: f.agent}
	issue, err := f.issues.Create(ctx, f.ws, agent, service.IssueInput{Title: new("Agent-created"), OwnerID: new(pgconv.UUID(reviewer))})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.issues.Update(ctx, f.ws, issue.Identifier, service.IssueInput{Assignee: &agent, SetAssignee: true}); err != nil {
		t.Fatal(err)
	}
	b := f.claimCollaborationRun(t)
	principal, err := f.runs.AuthenticateRunToken(ctx, b.RunToken)
	if err != nil {
		t.Fatal(err)
	}
	rc := service.WithRunPrincipal(ctx, principal, b.RunToken)
	cs := service.NewCommentService(f.pool, f.q, statusClock, service.CommentHooks{})
	if _, err = cs.Create(rc, f.ws, issue.Identifier, agent, service.CreateCommentInput{Body: "Review me"}); err != nil {
		t.Fatal(err)
	}
	if _, err = f.issues.Move(rc, f.ws, issue.Identifier, service.IssueMoveInput{StatusKey: "in_review"}); err != nil {
		t.Fatal(err)
	}
	ws := service.NewWorkspaceService(f.pool, f.q, statusClock)
	if err = ws.RemoveMember(ctx, f.ws, f.owner, reviewer); err != nil {
		t.Fatal(err)
	}
	rounds, err := f.issues.Reviews(ctx, f.ws, issue.Identifier)
	if err != nil || len(rounds) != 1 || rounds[0].ReviewerID != f.owner {
		t.Fatal(rounds, err)
	}
}

func TestHumanAssignedParentRequiresChildDeliveryButAllowsBlockedAndCancelled(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	parent, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Human parent"), SetAssignee: true, Assignee: &f.actor})
	if err != nil {
		t.Fatal(err)
	}
	agent := service.Actor{Type: "agent", ID: f.agent}
	child, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Child"), ParentID: new(pgconv.UUID(parent.ID)), SetAssignee: true, Assignee: &agent})
	if err != nil {
		t.Fatal(err)
	}
	b := f.claimCollaborationRun(t)
	principal, err := f.runs.AuthenticateRunToken(ctx, b.RunToken)
	if err != nil {
		t.Fatal(err)
	}
	rc := service.WithRunPrincipal(ctx, principal, b.RunToken)
	if _, err = f.issues.Move(rc, f.ws, child.Identifier, service.IssueMoveInput{StatusKey: "done"}); !errors.Is(err, service.ErrDeliveryRequired) {
		t.Fatal(err)
	}
	for _, key := range []string{"blocked", "cancelled"} {
		if _, err = f.issues.Move(rc, f.ws, child.Identifier, service.IssueMoveInput{StatusKey: key}); err != nil {
			t.Fatal(key, err)
		}
	}
}
