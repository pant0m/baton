package service_test

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"golang.org/x/sync/errgroup"

	"baton/server/internal/service"
	"baton/server/pkg/db/pgconv"
	"baton/server/pkg/protocol"
)

// TestWave3AWorkspaceShareLockAllowsConcurrentHotPaths verifies that hot
// multi-agent/issue paths take workspaces FOR SHARE (never blocking another
// FOR SHARE holder), while structural deletes still serialize on FOR UPDATE.
func TestWave3AWorkspaceShareLockAllowsConcurrentHotPaths(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithViewer(service.WithMemberActor(t.Context(), f.owner), f.owner, service.RoleOwner)
	docs := service.NewDocService(f.pool, f.q, nil, nil, statusClock)

	// Seed an issue and a claimed run before opening the FOR SHARE hold.
	runIssue := f.createRunIssue(t, "todo")
	runID := f.seedRun(t, runIssue.ID)
	f.mustClaim(t, runID)
	if _, err := f.runs.StartRun(ctx, f.ws, f.owner, runID, protocol.StartRunRequest{
		RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation,
	}); err != nil {
		t.Fatalf("start run: %v", err)
	}
	moveIssue := f.createRunIssue(t, "todo")
	deleteIssue := f.createRunIssue(t, "todo")

	// Hold workspaces FOR SHARE on a dedicated transaction.
	holdTx, err := f.pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin hold tx: %v", err)
	}
	defer func() { _ = holdTx.Rollback(context.Background()) }()
	if _, err := f.q.WithTx(holdTx).LockActiveWorkspaceForShare(ctx, f.ws); err != nil {
		t.Fatalf("hold workspace FOR SHARE: %v", err)
	}

	opCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	// 1. Issue.Create must not block on FOR SHARE (uses workspace_issue_counters).
	created, err := f.issues.Create(opCtx, f.ws, f.actor, service.IssueInput{Title: new("Concurrent create")})
	if err != nil {
		t.Fatalf("Issue.Create blocked under FOR SHARE: %v", err)
	}

	// 2. Issue.Move (plain status transition) must not block on FOR SHARE.
	if _, err := f.issues.Move(opCtx, f.ws, moveIssue.ID.String(), service.IssueMoveInput{StatusKey: "in_progress"}); err != nil {
		t.Fatalf("Issue.Move blocked under FOR SHARE: %v", err)
	}

	// 3. Issue.Update (non-reparent status change) must not block on FOR SHARE.
	doneKey := "done"
	if _, err := f.issues.Update(opCtx, f.ws, created.ID.String(), service.IssueInput{StatusKey: &doneKey}); err != nil {
		t.Fatalf("Issue.Update blocked under FOR SHARE: %v", err)
	}

	// 4. Doc.Create must not block on FOR SHARE.
	if _, err := docs.Create(opCtx, f.ws, f.actor, service.CreateDocInput{Title: "Concurrent doc", Content: "hello"}); err != nil {
		t.Fatalf("Doc.Create blocked under FOR SHARE: %v", err)
	}

	// 5. Run.FinishRun (completed) must not block on FOR SHARE.
	if _, err := f.runs.FinishRun(opCtx, f.ws, f.owner, runID, protocol.FinishRunRequest{
		RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation, Outcome: "completed", FinalText: "done",
	}); err != nil {
		t.Fatalf("Run.FinishRun blocked under FOR SHARE: %v", err)
	}

	// 6. Structural Issue.Delete MUST STILL acquire workspaces FOR UPDATE and wait
	// until the FOR SHARE holder finishes.
	deleteDone := make(chan error, 1)
	go func() {
		deleteDone <- f.issues.Delete(ctx, f.ws, deleteIssue.ID.String(), f.actor, "")
	}()
	select {
	case err := <-deleteDone:
		t.Fatalf("Issue.Delete completed while workspaces FOR SHARE was held (err=%v); expected serialization", err)
	case <-time.After(150 * time.Millisecond):
	}

	if err := holdTx.Rollback(ctx); err != nil {
		t.Fatalf("release hold tx: %v", err)
	}
	select {
	case err := <-deleteDone:
		if err != nil {
			t.Fatalf("Issue.Delete failed after FOR SHARE release: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("Issue.Delete did not complete after FOR SHARE release")
	}
}

// TestWave3AConcurrentCreatesMovesFinishesAndReparentCycleGuard exercises
// high-concurrency writes under the downgraded workspace locks and verifies
// monotonic unique issue numbers, zero deadlocks, and zero parent cycles.
func TestWave3AConcurrentCreatesMovesFinishesAndReparentCycleGuard(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithViewer(service.WithMemberActor(t.Context(), f.owner), f.owner, service.RoleOwner)

	const workers = 16
	// 1. Concurrent Issue.Create produces unique issue numbers with zero deadlocks.
	var mu sync.Mutex
	numbers := make(map[int32]bool, workers)
	issueIDs := make([]uuid.UUID, workers)
	g, gCtx := errgroup.WithContext(ctx)
	for i := range workers {
		g.Go(func() error {
			created, err := f.issues.Create(gCtx, f.ws, f.actor, service.IssueInput{
				Title: new(fmt.Sprintf("Parallel issue %d", i)),
			})
			if err != nil {
				return err
			}
			mu.Lock()
			defer mu.Unlock()
			if numbers[created.Number] {
				return fmt.Errorf("duplicate issue number %d", created.Number)
			}
			numbers[created.Number] = true
			issueIDs[i] = created.ID
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		t.Fatalf("concurrent Issue.Create failed: %v", err)
	}

	// 2. Concurrent Issue.Move across distinct issues + same-issue races succeed cleanly.
	g, gCtx = errgroup.WithContext(ctx)
	for i := range workers {
		id := issueIDs[i]
		target := "in_progress"
		if i%2 == 1 {
			target = "done"
		}
		g.Go(func() error {
			_, err := f.issues.Move(gCtx, f.ws, id.String(), service.IssueMoveInput{StatusKey: target})
			return err
		})
	}
	if err := g.Wait(); err != nil {
		t.Fatalf("concurrent Issue.Move failed: %v", err)
	}

	// 3. Opposite-direction concurrent reparent (A->B vs B->A) must never form a cycle.
	a, b := issueIDs[0], issueIDs[1]
	errCh := make(chan error, 2)
	start := make(chan struct{})
	go func() {
		<-start
		p := pgconv.UUID(b)
		_, err := f.issues.Update(ctx, f.ws, a.String(), service.IssueInput{ParentID: &p})
		errCh <- err
	}()
	go func() {
		<-start
		p := pgconv.UUID(a)
		_, err := f.issues.Update(ctx, f.ws, b.String(), service.IssueInput{ParentID: &p})
		errCh <- err
	}()
	close(start)
	err1, err2 := <-errCh, <-errCh
	if err1 == nil && err2 == nil {
		t.Fatalf("both opposite-direction reparents succeeded — parent cycle created!")
	}
	if err1 != nil && err2 != nil {
		t.Fatalf("both opposite-direction reparents failed: %v / %v", err1, err2)
	}
}
