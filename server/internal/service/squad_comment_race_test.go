package service_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"baton/server/internal/service"
)

func TestLeaderCommentChecksParentAfterLock(t *testing.T) {
	t.Parallel()
	f := newSquadChildrenFixture(t)
	ctx, cancel := context.WithTimeout(f.leaderCtx, 5*time.Second)
	defer cancel()

	tx, pid := f.lockRunTestRow(t, ctx, "SELECT pg_backend_pid() FROM issues WHERE workspace_id=$1 AND id=$2 FOR UPDATE", f.child.ID)
	if _, err := tx.Exec(ctx, "UPDATE issues SET parent_id=NULL WHERE workspace_id=$1 AND id=$2", f.ws, f.child.ID); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := f.comments.CreateWithRouting(ctx, f.ws, f.child.Identifier, f.leader, service.CreateCommentInput{Body: "Check this part"})
		done <- err
	}()
	f.waitRunLock(t, ctx, pid, 1)
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, service.ErrRunForbidden) {
			t.Fatalf("comment after child was detached = %v, want forbidden", err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}
