package service_test

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"baton/server/internal/service"
)

func (f *commentFixture) pin(t *testing.T, id uuid.UUID, pinned bool) service.Comment {
	t.Helper()
	row, err := f.comments.Pin(t.Context(), f.ws, f.issue.Identifier, id, f.actor, pinned)
	if err != nil {
		t.Fatal(err)
	}
	return row
}

func TestPinCommentLimitKeepsFirstPinner(t *testing.T) {
	t.Parallel()
	f := newCommentFixture(t)
	root := f.createComment(t, "Decision", nil)
	reply := f.createComment(t, "Pull request link", &root.ID)
	third := f.createComment(t, "Acceptance result", nil)
	fourth := f.createComment(t, "Later note", nil)

	pinned := f.pin(t, root.ID, true)
	if !pinned.PinnedAt.Valid || !pinned.PinnedAt.Time.Equal(f.now) || pinned.PinnedByType.String != service.ActorMember || pinned.PinnedByID.Bytes != f.actor.ID {
		t.Fatalf("pin = %+v", pinned.Comment)
	}
	if pinned.Revision != root.Revision {
		t.Fatalf("pin changed revision from %d to %d", root.Revision, pinned.Revision)
	}
	f.now = f.now.Add(time.Minute)
	again := f.pin(t, root.ID, true)
	if !again.PinnedAt.Time.Equal(pinned.PinnedAt.Time) || again.PinnedByID != pinned.PinnedByID {
		t.Fatalf("re-pin replaced the first pin: %+v", again.Comment)
	}
	f.pin(t, reply.ID, true)
	f.pin(t, third.ID, true)
	if _, err := f.comments.Pin(t.Context(), f.ws, f.issue.Identifier, fourth.ID, f.actor, true); !errors.Is(err, service.ErrPinnedCommentLimit) {
		t.Fatalf("fourth pin error = %v", err)
	}
	f.pin(t, third.ID, true)
	if unpinned := f.pin(t, root.ID, false); unpinned.PinnedAt.Valid || unpinned.PinnedByType.Valid || unpinned.PinnedByID.Valid {
		t.Fatalf("unpin left %+v", unpinned.Comment)
	}
	f.pin(t, root.ID, false)
	f.pin(t, fourth.ID, true)

	other := f.createIssue(t, f.ws)
	if _, err := f.comments.Pin(t.Context(), f.ws, other.Identifier, fourth.ID, f.actor, false); !errors.Is(err, service.ErrCommentNotFound) {
		t.Fatalf("pin through another issue error = %v", err)
	}
}

func TestPinSurvivesEditAndEndsWithDelete(t *testing.T) {
	t.Parallel()
	f := newCommentFixture(t)
	root := f.createComment(t, "Root", nil)
	f.createComment(t, "Reply", &root.ID)
	single := f.createComment(t, "Single", nil)
	f.pin(t, root.ID, true)
	f.pin(t, single.ID, true)

	edited, err := f.comments.Edit(t.Context(), f.ws, root.ID, f.actor, "member", service.EditCommentInput{Body: "Root, edited", Revision: &root.Revision})
	if err != nil || !edited.PinnedAt.Valid {
		t.Fatalf("edit = %+v, %v", edited.Comment, err)
	}
	f.deleteComment(t, root.ID)
	if placeholder := f.get(t, root.ID); !placeholder.DeletedAt.Valid || placeholder.PinnedAt.Valid {
		t.Fatalf("deleted root kept its pin: %+v", placeholder.Comment)
	}
	if _, err := f.comments.Pin(t.Context(), f.ws, f.issue.Identifier, root.ID, f.actor, true); !errors.Is(err, service.ErrCommentDeleted) {
		t.Fatalf("pin deleted comment error = %v", err)
	}
	f.deleteComment(t, single.ID)
	for range 3 {
		f.pin(t, f.createComment(t, "Fresh", nil).ID, true)
	}
}

func TestRunPinsOnlyItsOwnIssue(t *testing.T) {
	t.Parallel()
	f := newCommentFixture(t)
	comment := f.createComment(t, "Root", nil)
	other := f.createIssue(t, f.ws)
	agent := service.Actor{Type: service.ActorAgent, ID: uuid.New()}
	principal := service.RunPrincipal{RunID: uuid.New(), AgentID: agent.ID, IssueID: f.issue.ID, WorkspaceID: f.ws, Scope: "issue"}

	foreign := principal
	foreign.IssueID = other.ID
	guest := principal
	guest.IsGuest = true
	for name, p := range map[string]service.RunPrincipal{"another issue": foreign, "guest": guest} {
		ctx := service.WithRunPrincipal(t.Context(), p, "")
		if _, err := f.comments.Pin(ctx, f.ws, f.issue.Identifier, comment.ID, agent, true); !errors.Is(err, service.ErrRunForbidden) {
			t.Errorf("%s: pin error = %v", name, err)
		}
	}
	pinned, err := f.comments.Pin(service.WithRunPrincipal(t.Context(), principal, ""), f.ws, f.issue.Identifier, comment.ID, agent, true)
	if err != nil || pinned.PinnedByType.String != service.ActorAgent || pinned.PinnedByID.Bytes != agent.ID {
		t.Fatalf("run pin = %+v, %v", pinned.Comment, err)
	}
}
