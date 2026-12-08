package service_test

import (
	"errors"
	"testing"

	"github.com/google/uuid"

	"baton/server/internal/service"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

func TestRetryIssueRun(t *testing.T) {
	t.Parallel()
	for _, outcome := range []string{"failed", "cancelled", "running", "completed"} {
		t.Run(outcome, func(t *testing.T) {
			f := newRunFixture(t)
			issue := f.createRunIssue(t, "todo")
			original := f.seedRun(t, issue.ID)
			input := seedSquadInput(t, f, original, "initial_comment")
			seedSquadInput(t, f, original, "steer_comment")
			if _, err := f.pool.Exec(t.Context(), "UPDATE runs SET status = $2 WHERE id = $1", original, outcome); err != nil {
				t.Fatal(err)
			}
			retry, err := f.runs.RetryRun(t.Context(), f.ws, f.actor, original)
			if outcome == "running" || outcome == "completed" {
				if !errors.Is(err, service.ErrRunNotRetryable) {
					t.Fatalf("retry error = %v", err)
				}
				return
			}
			if err != nil || retry.Status != "queued" || retry.TriggerKind != "retry" || retry.Attempt != 2 ||
				retry.IssueID != pgconv.UUID(issue.ID) || retry.RetryOfRunID != pgconv.UUID(original) ||
				retry.TriggeredByID != f.actor.ID || retry.TriggeredByType != f.actor.Type ||
				retry.RuntimeID != pgconv.UUID(f.claim.RuntimeID) || retry.RunMode != "rpc" {
				t.Fatalf("retry = %+v, error = %v", retry, err)
			}
			inputs, err := f.q.ListRunInputs(t.Context(), db.ListRunInputsParams{WorkspaceID: f.ws, RunID: retry.ID})
			if err != nil || len(inputs) != 1 || inputs[0].SourceCommentID != input.SourceCommentID ||
				inputs[0].Status != "pending" || inputs[0].Body != input.Body {
				t.Fatalf("retry inputs = %+v, error = %v", inputs, err)
			}
			if _, err := f.runs.RetryRun(t.Context(), f.ws, f.actor, original); !errors.Is(err, service.ErrRunAlreadyRetried) {
				t.Fatalf("duplicate retry: %v", err)
			}
		})
	}
}

func TestRetryIssueRunConflicts(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		want  error
		setup func(*testing.T, runFixture, uuid.UUID)
	}{
		{"unfinished", service.ErrIssueRunAlreadyActive, func(t *testing.T, f runFixture, issue uuid.UUID) {
			f.seedRun(t, issue)
		}},
		{"archived", service.ErrAgentArchived, func(t *testing.T, f runFixture, _ uuid.UUID) {
			if _, err := f.agents.Archive(t.Context(), f.ws, f.agent); err != nil {
				t.Fatal(err)
			}
		}},
		{"unbound", service.ErrAgentUnbound, func(t *testing.T, f runFixture, _ uuid.UUID) {
			if _, err := f.pool.Exec(t.Context(), "UPDATE agents SET runtime_id = NULL WHERE id = $1", f.agent); err != nil {
				t.Fatal(err)
			}
		}},
		{"deleted issue", service.ErrIssueNotFound, func(t *testing.T, f runFixture, issue uuid.UUID) {
			if _, err := f.pool.Exec(t.Context(), "DELETE FROM issues WHERE id = $1", issue); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newRunFixture(t)
			issue := f.createRunIssue(t, "todo")
			original := f.seedRun(t, issue.ID)
			if _, err := f.runs.CancelRun(t.Context(), f.ws, original); err != nil {
				t.Fatal(err)
			}
			tc.setup(t, f, issue.ID)
			if _, err := f.runs.RetryRun(t.Context(), f.ws, f.actor, original); !errors.Is(err, tc.want) {
				t.Fatalf("retry error = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestRetryRejectsChatRun(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	chats, chat := newRunChat(t, f)
	sent, err := chats.SendMessage(t.Context(), f.ws, f.owner, chat.ID, service.SendChatMessageInput{Body: "Initial"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.runs.RetryRun(t.Context(), f.ws, f.actor, sent.Run.ID); !errors.Is(err, service.ErrRunNotFound) {
		t.Fatalf("retry chat run: %v", err)
	}
}

func TestConcurrentRetriesForOneIssue(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	issue := f.createRunIssue(t, "todo")
	originals := []uuid.UUID{f.seedRun(t, issue.ID), f.seedRun(t, issue.ID)}
	for _, id := range originals {
		if _, err := f.runs.CancelRun(t.Context(), f.ws, id); err != nil {
			t.Fatal(err)
		}
	}
	start := make(chan struct{})
	results := make(chan error, len(originals))
	for _, id := range originals {
		go func() {
			<-start
			_, err := f.runs.RetryRun(t.Context(), f.ws, f.actor, id)
			results <- err
		}()
	}
	close(start)
	first, second := <-results, <-results
	if first != nil {
		first, second = second, first
	}
	if first != nil || !errors.Is(second, service.ErrIssueRunAlreadyActive) {
		t.Fatalf("concurrent retry results = %v, %v", first, second)
	}
}
