package service_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"baton/server/internal/service"
	db "baton/server/pkg/db/generated"
)

type commentFixture struct {
	workflowFixture
	comments *service.CommentService
	issues   *service.IssueService
	q        *db.Queries
	actor    service.Actor
	issue    service.Issue
	now      time.Time
}

func newCommentFixture(t *testing.T) *commentFixture {
	t.Helper()
	f := newWorkflowFixture(t)
	q := db.New(f.pool)
	c := &commentFixture{workflowFixture: f, q: q, actor: service.Actor{Type: "member", ID: f.owner}, now: statusNow}
	now := func() time.Time { return c.now }
	c.comments = service.NewCommentService(f.pool, q, now, service.CommentHooks{})
	c.issues = service.NewIssueService(f.pool, q, now, f.statuses, nil)
	c.issue = c.createIssue(t, f.ws)
	return c
}

func (f *commentFixture) createIssue(t *testing.T, ws uuid.UUID) service.Issue {
	t.Helper()
	issue, err := f.issues.Create(t.Context(), ws, f.actor, service.IssueInput{Title: new("Issue")})
	if err != nil {
		t.Fatal(err)
	}
	return issue
}

func (f *commentFixture) otherWorkspace(t *testing.T) (uuid.UUID, uuid.UUID) {
	t.Helper()
	user := createWorkspaceUser(t, f.q, "outside@example.com")
	ws, err := service.NewWorkspaceService(f.pool, f.q, statusClock).Create(t.Context(), user, service.CreateWorkspaceInput{Name: "Outside", Slug: "outside"})
	if err != nil {
		t.Fatal(err)
	}
	return ws.ID, user
}

func (f *commentFixture) createComment(t *testing.T, body string, replyTo *uuid.UUID) service.Comment {
	t.Helper()
	row, err := f.comments.Create(t.Context(), f.ws, f.issue.Identifier, f.actor, service.CreateCommentInput{Body: body, ReplyToID: replyTo})
	if err != nil {
		t.Fatal(err)
	}
	return row
}

func (f *commentFixture) deleteComment(t *testing.T, id uuid.UUID) {
	t.Helper()
	if err := f.comments.Delete(t.Context(), f.ws, id, f.actor, "member"); err != nil {
		t.Fatal(err)
	}
}

func (f *commentFixture) get(t *testing.T, id uuid.UUID) service.Comment {
	t.Helper()
	row, err := service.LoadComment(t.Context(), f.q, f.ws, id)
	if err != nil {
		t.Fatal(err)
	}
	return row
}

func requireCommentValidation(t *testing.T, err error, field string) {
	t.Helper()
	var validation service.ErrValidation
	if !errors.As(err, &validation) || validation.Field != field {
		t.Fatalf("error = %v, want validation field %s", err, field)
	}
}

func TestCreateRootAndReply(t *testing.T) {
	t.Parallel()
	f := newCommentFixture(t)
	root := f.createComment(t, "Root", nil)
	first := f.createComment(t, "First", &root.ID)
	second := f.createComment(t, "Second", &first.ID)
	if root.RootID.Valid || root.ReplyToID.Valid || root.IssueID != f.issue.ID || root.AuthorType != f.actor.Type ||
		root.AuthorID != f.actor.ID || root.Revision != 1 || !root.CreatedAt.Equal(f.now) || !root.UpdatedAt.Equal(f.now) {
		t.Errorf("unexpected root: %+v", root)
	}
	if !first.RootID.Valid || uuid.UUID(first.RootID.Bytes) != root.ID || !first.ReplyToID.Valid || uuid.UUID(first.ReplyToID.Bytes) != root.ID ||
		second.RootID != first.RootID || !second.ReplyToID.Valid || uuid.UUID(second.ReplyToID.Bytes) != first.ID {
		t.Errorf("thread refs: first = %+v, second = %+v", first, second)
	}
	// Direct targets remain historical references when an intermediate reply is removed.
	f.deleteComment(t, first.ID)
	if got := f.get(t, second.ID); got.ReplyToID != second.ReplyToID {
		t.Errorf("direct target changed: %+v", got)
	}
}

func TestReplyMustTargetLiveCommentOfSameIssue(t *testing.T) {
	t.Parallel()
	f := newCommentFixture(t)
	other := f.createIssue(t, f.ws)
	root := f.createComment(t, "Root", nil)
	deleted := f.createComment(t, "Deleted", nil)
	f.deleteComment(t, deleted.ID)
	for _, tc := range []struct {
		name, issue string
		id          uuid.UUID
	}{
		{"other issue", other.Identifier, root.ID}, {"deleted", f.issue.Identifier, deleted.ID}, {"unknown", f.issue.Identifier, uuid.New()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := f.comments.Create(t.Context(), f.ws, tc.issue, f.actor, service.CreateCommentInput{Body: "Reply", ReplyToID: &tc.id})
			if !errors.Is(err, service.ErrCommentNotFound) {
				t.Errorf("reply error = %v", err)
			}
		})
	}
}

func TestBodyLimits(t *testing.T) {
	t.Parallel()
	f := newCommentFixture(t)
	for _, body := range []string{"", " \t\u2003\x00", strings.Repeat("界", service.CommentBodyMaxChars+1)} {
		_, err := f.comments.Create(t.Context(), f.ws, f.issue.Identifier, f.actor, service.CreateCommentInput{Body: body})
		requireCommentValidation(t, err, "body")
	}
	want := "  **" + strings.Repeat("界", service.CommentBodyMaxChars-7) + "**\n"
	row := f.createComment(t, "\x00"+want, nil)
	if row.Body != want {
		t.Fatalf("body was not preserved after removing NUL")
	}
	long := strings.Repeat("a", service.CommentBodyMaxChars+1)
	_, err := f.comments.Edit(t.Context(), f.ws, row.ID, f.actor, "member", service.EditCommentInput{Body: long, Revision: &row.Revision})
	requireCommentValidation(t, err, "body")
}

func TestEditMayShortenCommentStoredOverLimit(t *testing.T) {
	t.Parallel()
	f := newCommentFixture(t)
	row := f.createComment(t, "Short", nil)
	stored := strings.Repeat("界", service.CommentBodyMaxChars+10)
	if _, err := f.pool.Exec(t.Context(), "UPDATE comments SET body = $1 WHERE workspace_id = $2 AND id = $3", stored, f.ws, row.ID); err != nil {
		t.Fatal(err)
	}
	_, err := f.comments.Edit(t.Context(), f.ws, row.ID, f.actor, "member", service.EditCommentInput{Body: stored + "!", Revision: &row.Revision})
	requireCommentValidation(t, err, "body")
	shorter := stored[:len(stored)-len("界")]
	edited, err := f.comments.Edit(t.Context(), f.ws, row.ID, f.actor, "member", service.EditCommentInput{Body: shorter, Revision: &row.Revision})
	if err != nil || edited.Body != shorter {
		t.Fatalf("shortening an oversized comment: %v", err)
	}
}

func TestCheckpointCommentFitsCommentLimit(t *testing.T) {
	t.Parallel()
	principal := service.RunPrincipal{RunID: uuid.New(), AgentID: uuid.New(), IssueID: uuid.New(), WorkspaceID: uuid.New(), Scope: "issue"}
	ctx := service.WithRunPrincipal(t.Context(), principal, "")
	_, err := (&service.RunService{}).CreateCheckpoint(ctx, principal.WorkspaceID, "BAT-1", service.CreateIssueCheckpointInput{
		Body: strings.Repeat("a", service.CommentBodyMaxChars-5),
	})
	requireCommentValidation(t, err, "body")
}

func TestUnavailableMentionTextIsSaved(t *testing.T) {
	t.Parallel()
	f := newCommentFixture(t)
	other, user := f.otherWorkspace(t)
	otherIssue := f.createIssue(t, other)
	mention := func(kind string, id uuid.UUID) string {
		label := "@Mention"
		if kind == "issue" {
			label = "WOR-1"
		}
		return fmt.Sprintf("[%s](mention://%s/%s)", label, kind, id)
	}
	comment := f.createComment(t, mention("member", f.owner), nil)
	if len(comment.Mentions) != 1 || comment.Mentions[0] != (service.Mention{Type: "member", ID: f.owner}) {
		t.Fatalf("stored mentions = %+v", comment.Mentions)
	}
	for _, tc := range []struct {
		name, body string
	}{
		{"other workspace member", mention("member", user)},
		{"unknown member", mention("member", uuid.New())},
		{"other workspace issue", mention("issue", otherIssue.ID)},
		{"unknown issue", mention("issue", uuid.New())},
		{"agent", mention("agent", uuid.New())},
		{"squad", mention("squad", uuid.New())},
	} {
		t.Run(tc.name, func(t *testing.T) {
			created, err := f.comments.Create(t.Context(), f.ws, f.issue.Identifier, f.actor, service.CreateCommentInput{Body: tc.body})
			if err != nil || created.Body != tc.body {
				t.Fatal(created.Body, err)
			}
			edited, err := f.comments.Edit(t.Context(), f.ws, created.ID, f.actor, "member", service.EditCommentInput{Body: "edit " + tc.body, Revision: &created.Revision})
			if err != nil || edited.Body != "edit "+tc.body {
				t.Fatal(edited.Body, err)
			}
		})
	}
	edited, err := f.comments.Edit(t.Context(), f.ws, comment.ID, f.actor, "member", service.EditCommentInput{Body: "/NOTE " + mention("issue", f.issue.ID), Revision: new(int32(1))})
	if err != nil || !edited.IsNote || len(edited.Mentions) != 1 || edited.Mentions[0] != (service.Mention{Type: "issue", ID: f.issue.ID}) {
		t.Fatalf("edit = %+v, %v", edited, err)
	}
}

func TestEditKeepsStoredMentionsWhenTargetsDisappear(t *testing.T) {
	t.Parallel()
	f := newCommentFixture(t)
	member := createWorkspaceUser(t, f.q, "departed@example.com")
	if _, err := f.q.CreateMember(t.Context(), db.CreateMemberParams{WorkspaceID: f.ws, UserID: member, Role: "member"}); err != nil {
		t.Fatal(err)
	}
	target := f.createIssue(t, f.ws)
	issueLink := fmt.Sprintf("[Issue](mention://issue/%s)", target.ID)
	memberLink := fmt.Sprintf("[Member](mention://member/%s)", member)
	t.Run("deleted issue", func(t *testing.T) {
		comment := f.createComment(t, issueLink, nil)
		if err := f.issues.Delete(t.Context(), f.ws, target.Identifier, f.actor, "member"); err != nil {
			t.Fatal(err)
		}
		edited, err := f.comments.Edit(t.Context(), f.ws, comment.ID, f.actor, "member",
			service.EditCommentInput{Body: "Fixed " + issueLink, Revision: &comment.Revision})
		want := []service.Mention{{Type: "issue", ID: target.ID}}
		if err != nil || !slices.Equal(edited.Mentions, want) || edited.Revision != 2 {
			t.Fatalf("edit = %+v, %v", edited, err)
		}
	})
	t.Run("departed member", func(t *testing.T) {
		comment := f.createComment(t, memberLink, nil)
		if _, err := f.pool.Exec(t.Context(), "DELETE FROM members WHERE workspace_id=$1 AND user_id=$2", f.ws, member); err != nil {
			t.Fatal(err)
		}
		edit := func(body string, revision int32) (service.Comment, error) {
			return f.comments.Edit(t.Context(), f.ws, comment.ID, f.actor, "member",
				service.EditCommentInput{Body: body, Revision: &revision})
		}
		for i, text := range []string{"Fixed " + memberLink + fmt.Sprintf(" [Other](mention://member/%s)", uuid.New()), "Fixed " + memberLink, "No mentions", memberLink} {
			row, err := edit(text, int32(i+1))
			if err != nil || row.Body != text || row.Revision != int32(i+2) {
				t.Fatalf("edit %d: %+v, %v", i, row, err)
			}
		}
	})
}

func TestEditRequiresAuthorOrAdminAndFreshRevision(t *testing.T) {
	t.Parallel()
	f := newCommentFixture(t)
	row := f.createComment(t, "Before", nil)
	stranger := service.Actor{Type: "member", ID: uuid.New()}
	edit := func(actor service.Actor, role, body string, revision *int32) (service.Comment, error) {
		return f.comments.Edit(t.Context(), f.ws, row.ID, actor, role, service.EditCommentInput{Body: body, Revision: revision})
	}
	if _, err := edit(stranger, "member", "Denied", new(int32(1))); !errors.Is(err, service.ErrCommentForbidden) {
		t.Errorf("non-author edit = %v", err)
	}
	_, err := edit(f.actor, "member", "Missing", nil)
	requireCommentValidation(t, err, "revision")
	f.now = f.now.Add(time.Second)
	noop, err := edit(f.actor, "member", row.Body, new(int32(1)))
	if err != nil || noop.Revision != 1 || !noop.UpdatedAt.Equal(row.UpdatedAt) {
		t.Errorf("no-op = %+v, %v", noop, err)
	}
	after, err := edit(stranger, "admin", "/note Changed", new(int32(1)))
	if err != nil || after.Revision != 2 || !after.IsNote || !after.UpdatedAt.Equal(f.now) {
		t.Fatalf("admin edit = %+v, %v", after, err)
	}
	_, err = edit(f.actor, "member", after.Body, new(int32(1)))
	var stale service.ErrStaleCommentRevision
	if !errors.As(err, &stale) || stale.Body != after.Body || stale.Revision != after.Revision {
		t.Fatalf("stale edit = %v", err)
	}
	if err := f.comments.Delete(t.Context(), f.ws, row.ID, stranger, "member"); !errors.Is(err, service.ErrCommentForbidden) {
		t.Errorf("non-author delete = %v", err)
	}
	if err := f.comments.Delete(t.Context(), f.ws, row.ID, stranger, "owner"); err != nil {
		t.Errorf("owner delete = %v", err)
	}
}

func TestDeleteWithoutRepliesRemovesRow(t *testing.T) {
	t.Parallel()
	f := newCommentFixture(t)
	row := f.createComment(t, "Remove me", nil)
	f.deleteComment(t, row.ID)
	if _, err := service.LoadComment(t.Context(), f.q, f.ws, row.ID); !errors.Is(err, service.ErrCommentNotFound) {
		t.Fatalf("deleted row lookup = %v", err)
	}
}

func TestDeleteRootWithRepliesLeavesPlaceholder(t *testing.T) {
	t.Parallel()
	f := newCommentFixture(t)
	root := f.createComment(t, fmt.Sprintf("/note [@Me](mention://member/%s)", f.owner), nil)
	reply := f.createComment(t, "Reply", &root.ID)
	f.now = f.now.Add(time.Second)
	f.deleteComment(t, root.ID)
	got := f.get(t, root.ID)
	if !got.DeletedAt.Valid || !got.DeletedAt.Time.Equal(f.now) || !got.UpdatedAt.Equal(f.now) || got.Revision != root.Revision ||
		got.Body != "" || got.IsNote || len(got.Mentions) != 0 || got.AuthorID != root.AuthorID || got.AuthorType != root.AuthorType ||
		!got.CreatedAt.Equal(root.CreatedAt) || got.RootID != root.RootID || got.ReplyToID != root.ReplyToID {
		t.Errorf("placeholder = %+v", got)
	}
	if got := f.get(t, reply.ID); got.Body != "Reply" || got.DeletedAt.Valid {
		t.Errorf("reply = %+v", got)
	}
	// The placeholder still anchors replies to living comments in the thread.
	if got := f.createComment(t, "Nested", &reply.ID); got.RootID != reply.RootID {
		t.Errorf("nested = %+v", got)
	}
}

func TestPlaceholderGoesWhenLastReplyDeleted(t *testing.T) {
	t.Parallel()
	f := newCommentFixture(t)
	root := f.createComment(t, "Root", nil)
	first := f.createComment(t, "First", &root.ID)
	last := f.createComment(t, "Last", &first.ID)
	f.deleteComment(t, root.ID)
	f.deleteComment(t, first.ID)
	if got := f.get(t, root.ID); !got.DeletedAt.Valid {
		t.Fatal("root is not a placeholder")
	}
	f.deleteComment(t, last.ID)
	if _, err := service.LoadComment(t.Context(), f.q, f.ws, root.ID); !errors.Is(err, service.ErrCommentNotFound) {
		t.Fatalf("placeholder lookup = %v", err)
	}
}

func TestPlaceholderCannotBeEditedOrRepliedTo(t *testing.T) {
	t.Parallel()
	f := newCommentFixture(t)
	root := f.createComment(t, "Root", nil)
	f.createComment(t, "Reply", &root.ID)
	f.deleteComment(t, root.ID)
	_, err := f.comments.Edit(t.Context(), f.ws, root.ID, f.actor, "member", service.EditCommentInput{Body: "Restore", Revision: new(int32(1))})
	if !errors.Is(err, service.ErrCommentDeleted) {
		t.Errorf("edit = %v", err)
	}
	_, err = f.comments.Create(t.Context(), f.ws, f.issue.Identifier, f.actor, service.CreateCommentInput{Body: "Reply", ReplyToID: &root.ID})
	if !errors.Is(err, service.ErrCommentDeleted) {
		t.Errorf("reply = %v", err)
	}
	if err := f.comments.Delete(t.Context(), f.ws, root.ID, f.actor, "member"); !errors.Is(err, service.ErrCommentNotFound) {
		t.Errorf("delete again = %v", err)
	}
}

func TestListOrderAndCap(t *testing.T) {
	t.Parallel()
	f := newCommentFixture(t)
	_, err := f.pool.Exec(t.Context(), `
		INSERT INTO comments (id, workspace_id, issue_id, author_type, author_id, body, created_at, updated_at)
		SELECT ('00000000-0000-0000-0000-' || lpad(n::text, 12, '0'))::uuid,
			$1, $2, 'member', $3, n::text, $4::timestamptz - CASE WHEN n=1001 THEN interval '1 second' ELSE interval '0 seconds' END, $4
		FROM generate_series(1, 1001) AS n ORDER BY n DESC`, f.ws, f.issue.ID, f.owner, f.now)
	if err != nil {
		t.Fatal(err)
	}
	for _, wantTruncated := range []bool{true, false} {
		rows, truncated, err := f.comments.List(t.Context(), f.ws, f.issue.Identifier)
		if err != nil || len(rows) != 1000 || truncated != wantTruncated {
			t.Fatalf("list = %d rows, truncated %v, error %v", len(rows), truncated, err)
		}
		for i, row := range rows {
			if row.Body != fmt.Sprint(i+1) {
				t.Fatalf("row %d = %s", i, row.Body)
			}
		}
		if _, err := f.pool.Exec(t.Context(), "DELETE FROM comments WHERE workspace_id=$1 AND issue_id=$2 AND body='1001'", f.ws, f.issue.ID); err != nil {
			t.Fatal(err)
		}
	}
}

func TestDeletingIssueRemovesComments(t *testing.T) {
	t.Parallel()
	f := newCommentFixture(t)
	root := f.createComment(t, "Root", nil)
	reply := f.createComment(t, "Reply", &root.ID)
	f.deleteComment(t, root.ID)
	if err := f.issues.Delete(t.Context(), f.ws, f.issue.Identifier, f.actor, "member"); err != nil {
		t.Fatal(err)
	}
	for _, id := range []uuid.UUID{root.ID, reply.ID} {
		if _, err := service.LoadComment(t.Context(), f.q, f.ws, id); !errors.Is(err, service.ErrCommentNotFound) {
			t.Errorf("comment %s after issue delete = %v", id, err)
		}
	}
}

func TestCommentsAreWorkspaceScoped(t *testing.T) {
	t.Parallel()
	f := newCommentFixture(t)
	root := f.createComment(t, "Root", nil)
	other, _ := f.otherWorkspace(t)
	if _, _, err := f.comments.List(t.Context(), other, f.issue.ID.String()); !errors.Is(err, service.ErrIssueNotFound) {
		t.Errorf("cross-workspace list = %v", err)
	}
	if _, err := f.comments.Create(t.Context(), other, f.issue.ID.String(), f.actor, service.CreateCommentInput{Body: "Other"}); !errors.Is(err, service.ErrIssueNotFound) {
		t.Errorf("cross-workspace create = %v", err)
	}
	if _, err := f.comments.Edit(t.Context(), other, root.ID, f.actor, "admin", service.EditCommentInput{Body: "Other", Revision: new(int32(1))}); !errors.Is(err, service.ErrCommentNotFound) {
		t.Errorf("cross-workspace edit = %v", err)
	}
	if err := f.comments.Delete(t.Context(), other, root.ID, f.actor, "admin"); !errors.Is(err, service.ErrCommentNotFound) {
		t.Errorf("cross-workspace delete = %v", err)
	}
	if _, err := f.pool.Exec(t.Context(), "UPDATE comments SET workspace_id=$1 WHERE workspace_id=$2 AND id=$3", other, f.ws, root.ID); err != nil {
		t.Fatal(err)
	}
	if rows, _, err := f.comments.List(t.Context(), f.ws, f.issue.Identifier); err != nil || len(rows) != 0 {
		t.Errorf("list exposed comment with another workspace: rows = %+v, err = %v", rows, err)
	}
}

// Queue each operation behind the root lock in the supplied order.
func (f *commentFixture) queueBehindCommentLock(t *testing.T, id uuid.UUID, ops ...func(context.Context) error) []error {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	tx, err := f.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(t.Context())
	var pid int
	if err := tx.QueryRow(ctx, "SELECT pg_backend_pid() FROM comments WHERE workspace_id=$1 AND id=$2 FOR UPDATE", f.ws, id).Scan(&pid); err != nil {
		t.Fatal(err)
	}
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	done := make([]chan error, len(ops))
	for i, op := range ops {
		done[i] = make(chan error, 1)
		go func() { done[i] <- op(ctx) }()
		for {
			// The next operation may wait on a queued transaction or on a lock it already holds.
			var waiting int
			err := f.pool.QueryRow(ctx, `
				WITH RECURSIVE waiters(pid) AS (
					SELECT $1::int UNION
					SELECT a.pid FROM pg_stat_activity a JOIN waiters w ON w.pid = ANY(pg_blocking_pids(a.pid))
					WHERE a.datname = current_database()
				)
				SELECT count(*) - 1 FROM waiters`, pid).Scan(&waiting)
			if err != nil {
				t.Fatal(err)
			}
			if waiting == i+1 {
				break
			}
			select {
			case err := <-done[i]:
				t.Fatalf("operation %d returned %v before waiting on the lock", i+1, err)
			case <-ctx.Done():
				t.Fatalf("only %d of %d operations waited on the lock: %v", waiting, i+1, ctx.Err())
			case <-ticker.C:
			}
		}
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	errs := make([]error, len(done))
	for i, ch := range done {
		select {
		case errs[i] = <-ch:
		case <-ctx.Done():
			t.Fatalf("operation %d did not finish: %v", i+1, ctx.Err())
		}
	}
	return errs
}

func TestReplyRacesRootDelete(t *testing.T) {
	t.Parallel()
	for _, order := range []string{"reply first", "delete first"} {
		t.Run(order, func(t *testing.T) {
			f := newCommentFixture(t)
			root := f.createComment(t, "Root", nil)
			f.now = f.now.Add(time.Second)
			reply := func(ctx context.Context) error {
				_, err := f.comments.Create(ctx, f.ws, f.issue.Identifier, f.actor, service.CreateCommentInput{Body: "Reply", ReplyToID: &root.ID})
				return err
			}
			remove := func(ctx context.Context) error { return f.comments.Delete(ctx, f.ws, root.ID, f.actor, "member") }
			if order == "reply first" {
				errs := f.queueBehindCommentLock(t, root.ID, reply, remove)
				if errs[0] != nil || errs[1] != nil {
					t.Fatalf("reply and delete errors = %v", errs)
				}
				rows, _, err := f.comments.List(t.Context(), f.ws, f.issue.Identifier)
				if err != nil || len(rows) != 2 || rows[0].ID != root.ID || !rows[0].DeletedAt.Valid || rows[0].Body != "" ||
					rows[1].Body != "Reply" || rows[1].DeletedAt.Valid || !rows[1].RootID.Valid || uuid.UUID(rows[1].RootID.Bytes) != root.ID ||
					!rows[1].ReplyToID.Valid || uuid.UUID(rows[1].ReplyToID.Bytes) != root.ID {
					t.Fatalf("thread after reply then delete = %+v, %v", rows, err)
				}
				return
			}
			errs := f.queueBehindCommentLock(t, root.ID, remove, reply)
			if errs[0] != nil || !errors.Is(errs[1], service.ErrCommentNotFound) {
				t.Fatalf("delete and reply errors = %v, want success then comment not found", errs)
			}
			rows, _, err := f.comments.List(t.Context(), f.ws, f.issue.Identifier)
			if err != nil || len(rows) != 0 {
				t.Fatalf("thread after delete then reply = %+v, %v", rows, err)
			}
		})
	}
}

func TestCommentCreateRacesIssueDelete(t *testing.T) {
	t.Parallel()
	for _, order := range []string{"create first", "delete first"} {
		t.Run(order, func(t *testing.T) {
			f := newCommentFixture(t)
			root := f.createComment(t, "Root", nil)
			create := func(ctx context.Context) error {
				_, err := f.comments.Create(ctx, f.ws, f.issue.Identifier, f.actor, service.CreateCommentInput{Body: "Reply", ReplyToID: &root.ID})
				return err
			}
			remove := func(ctx context.Context) error {
				return f.issues.Delete(ctx, f.ws, f.issue.Identifier, f.actor, "member")
			}
			// The root lock pauses a reply after it acquires the issue share lock.
			// It pauses issue deletion during comment cleanup after the issue write lock.
			if order == "create first" {
				errs := f.queueBehindCommentLock(t, root.ID, create, remove)
				if errs[0] != nil || errs[1] != nil {
					t.Fatalf("create and delete errors = %v", errs)
				}
			} else {
				errs := f.queueBehindCommentLock(t, root.ID, remove, create)
				if errs[0] != nil || !errors.Is(errs[1], service.ErrIssueNotFound) {
					t.Fatalf("delete and create errors = %v, want success then issue not found", errs)
				}
			}
			var remaining int
			err := f.pool.QueryRow(t.Context(), "SELECT count(*) FROM comments WHERE workspace_id=$1 AND issue_id=$2", f.ws, f.issue.ID).Scan(&remaining)
			if err != nil || remaining != 0 {
				t.Fatalf("deleted issue has %d comments, error %v", remaining, err)
			}
		})
	}
}

func TestLastTwoReplyDeletesRace(t *testing.T) {
	t.Parallel()
	f := newCommentFixture(t)
	root := f.createComment(t, "Root", nil)
	first := f.createComment(t, "First", &root.ID)
	second := f.createComment(t, "Second", &root.ID)
	f.deleteComment(t, root.ID)
	errs := f.queueBehindCommentLock(t, root.ID,
		func(ctx context.Context) error { return f.comments.Delete(ctx, f.ws, first.ID, f.actor, "member") },
		func(ctx context.Context) error { return f.comments.Delete(ctx, f.ws, second.ID, f.actor, "member") },
	)
	if errs[0] != nil || errs[1] != nil {
		t.Fatalf("delete errors = %v", errs)
	}
	rows, _, err := f.comments.List(t.Context(), f.ws, f.issue.Identifier)
	if err != nil || len(rows) != 0 {
		t.Fatalf("race left rows %+v, error %v", rows, err)
	}
}
