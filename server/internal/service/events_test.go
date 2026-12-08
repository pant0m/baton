package service_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"baton/server/internal/service"
	"baton/server/internal/testutil"
	db "baton/server/pkg/db/generated"
)

type issueCommitObserver struct {
	testutil.RecordingPublisher
	onEvent func(service.Event)
}

func (o *issueCommitObserver) Publish(event service.Event) {
	o.onEvent(event)
	o.RecordingPublisher.Publish(event)
}

func TestIssuePublisherObservesCommitAndSkipsFailedCommit(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	q := db.New(f.pool)
	issues := service.NewIssueService(f.pool, q, statusClock, f.statuses, nil)
	observer := &issueCommitObserver{onEvent: func(event service.Event) {
		if event.Type != service.EventIssueCreated {
			return
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		issue := event.Value.(service.Issue)
		saved, err := q.GetIssue(ctx, db.GetIssueParams{WorkspaceID: f.ws, ID: issue.ID})
		if err != nil || saved.Title != issue.Title {
			t.Errorf("issue at publication = %v (%v)", saved, err)
		}
	}}
	issues.SetPublisher(observer)
	actor := service.Actor{Type: "member", ID: f.owner}
	if _, err := issues.Create(t.Context(), f.ws, actor, service.IssueInput{Title: new("Committed")}); err != nil {
		t.Fatal(err)
	}
	got := observer.Drain()
	if len(got) != 2 || got[0].Type != service.EventIssueCreated || got[1].Type != service.EventActivityCreated {
		t.Fatalf("events after commit = %v", got)
	}

	_, err := f.pool.Exec(t.Context(), `
CREATE FUNCTION reject_issue_at_commit() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
	RAISE EXCEPTION 'forced commit failure' USING ERRCODE = '23514';
END;
$$;
CREATE CONSTRAINT TRIGGER reject_issue_at_commit AFTER INSERT ON issues
DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION reject_issue_at_commit();`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = issues.Create(t.Context(), f.ws, actor, service.IssueInput{Title: new("Rejected")})
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23514" {
		t.Fatalf("commit result = %v", err)
	}
	if got := observer.Drain(); len(got) != 0 {
		t.Fatalf("failed commit published %v", got)
	}
}
