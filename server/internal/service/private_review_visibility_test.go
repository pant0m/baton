package service_test

import (
	"baton/server/internal/service"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
	"errors"
	"github.com/jackc/pgx/v5"
	"testing"
	"time"
)

func TestInboxAndReviewQueueFollowProjectMembership(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	member := addPhase3Member(t, f, "inbox-reader@example.test", service.RoleMember)
	project, err := service.NewProjectService(f.pool, f.q, statusClock, nil).Create(ctx, f.ws, f.owner, service.ProjectInput{Name: new("Private"), Visibility: new(service.ProjectVisibilityPrivate)})
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.q.UpsertProjectMember(ctx, db.UpsertProjectMemberParams{WorkspaceID: f.ws, ProjectID: project.ID, UserID: member, Role: "member", AddedBy: f.owner, CreatedAt: statusClock()})
	if err != nil {
		t.Fatal(err)
	}
	issue, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Test task"), ProjectID: new(pgconv.UUID(project.ID))})
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.q.CreateIssueReview(ctx, db.CreateIssueReviewParams{WorkspaceID: f.ws, IssueID: issue.ID, ReviewerID: member, SubmittedByType: "agent", SubmittedByID: f.agent, SubmittedAt: statusClock()})
	if err != nil {
		t.Fatal(err)
	}
	inbox := service.NewInboxService(f.pool, f.q, statusClock)
	notice := service.CreateInboxItemInput{WorkspaceID: f.ws, IssueID: &issue.ID, UserID: member, Kind: "comment_mention"}
	for _, tab := range []string{"inbox", "archived", "snoozed"} {
		item, err := inbox.CreateInboxItem(ctx, notice)
		if err != nil {
			t.Fatal(err)
		}
		// Inbox actions cover the whole issue, so each notification is put in its tab directly.
		switch tab {
		case "archived":
			_, err = f.pool.Exec(ctx, `UPDATE inbox_items SET archived_at = $2 WHERE id = $1`, item.ID, statusClock())
		case "snoozed":
			_, err = f.pool.Exec(ctx, `UPDATE inbox_items SET snoozed_until = $2 WHERE id = $1`, item.ID, statusClock().Add(time.Hour))
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	check := func(want int) {
		t.Helper()
		for _, tab := range []string{"inbox", "archived", "snoozed"} {
			got, err := inbox.List(ctx, f.ws, member, tab, 50)
			if err != nil || len(got.Items) != want || got.UnreadCount != int64(want) {
				t.Fatalf("%s items=%d unread=%d want=%d err=%v", tab, len(got.Items), got.UnreadCount, want, err)
			}
		}
		queue, err := f.issues.MyReviews(ctx, f.ws, member)
		if err != nil || len(queue) != want {
			t.Fatalf("review count=%d want=%d err=%v", len(queue), want, err)
		}
	}
	check(1)
	if _, err = f.q.RemoveProjectMember(ctx, db.RemoveProjectMemberParams{WorkspaceID: f.ws, ProjectID: project.ID, UserID: member}); err != nil {
		t.Fatal(err)
	}
	check(0)
	for _, kind := range []string{"comment_mention", "run_completed"} {
		notice.Kind = kind
		if _, err := inbox.CreateInboxItem(ctx, notice); !errors.Is(err, pgx.ErrNoRows) {
			t.Fatalf("%s write: %v", kind, err)
		}
	}
}
