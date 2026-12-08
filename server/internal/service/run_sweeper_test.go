package service_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"baton/server/internal/service"
	"baton/server/internal/testutil"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
	"baton/server/pkg/protocol"
)

func TestRunSweeperRecoversStaleAndMissedGenerationAndAnnouncesOffline(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	var elapsed atomic.Int64
	now := func() time.Time { return statusClock().Add(time.Duration(elapsed.Load())) }
	f.runs = service.NewRunService(f.pool, f.q, now)
	runtimes := service.NewRuntimeService(f.pool, f.q, now)
	publisher := new(testutil.RecordingPublisher)
	runtimes.SetPublisher(publisher)

	stale := f.seedRun(t, f.createRunIssue(t, "in_progress").ID)
	staleBundle, err := f.runs.Claim(t.Context(), f.ws, f.owner, f.claim)
	if err != nil || staleBundle == nil || staleBundle.Run.ID != stale {
		t.Fatalf("claim stale candidate: %v", err)
	}
	supersededRuntime, err := runtimes.Register(t.Context(), f.ws, f.owner, func() service.RegisterRuntimesInput {
		in := runtimeInput()
		in.MachineID = "another-machine"
		return in
	}())
	if err != nil {
		t.Fatal(err)
	}
	rt := supersededRuntime.Runtimes[0]
	superseded := f.seedRun(t, f.createRunIssue(t, "in_progress").ID)
	if _, err := f.pool.Exec(t.Context(), `UPDATE runs SET status='claimed', runtime_id=$3, generation=$4, last_heartbeat_at=$5
		WHERE workspace_id=$1 AND id=$2`, f.ws, superseded, rt.ID, rt.Generation, now().Add(3*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(t.Context(), "UPDATE runtimes SET generation=generation+1 WHERE workspace_id=$1 AND id=$2", f.ws, rt.ID); err != nil {
		t.Fatal(err)
	}
	publisher.Drain()
	sweeper := service.NewRunSweeper(f.runs, runtimes, nil, 10*time.Millisecond, 0)
	startSweeper(t, sweeper)
	elapsed.Store(int64(3*time.Minute + time.Second))

	waitForRecoveredRun(t, f, stale, "run failed (runtime heartbeat expired)")
	waitForRecoveredRun(t, f, superseded, "run failed (runtime generation replaced)")
	if _, err := f.runs.AuthenticateRunToken(t.Context(), staleBundle.RunToken); !errors.Is(err, service.ErrInvalidRunToken) {
		t.Fatalf("orphaned token still usable: %v", err)
	}
	count := func() int {
		n := 0
		for _, event := range publisher.Drain() {
			if event.Type == service.EventRuntimeChanged && event.WorkspaceID == f.ws && event.Value == f.claim.RuntimeID {
				n++
			}
		}
		return n
	}
	if got := count(); got != 1 {
		t.Fatalf("offline notification count = %d", got)
	}
	// Move the clock through three more sweep windows.
	for range 3 {
		elapsed.Add(int64(time.Second))
		time.Sleep(20 * time.Millisecond)
	}
	if got := count(); got != 0 {
		t.Fatalf("offline notification repeated %d times", got)
	}
}

func TestRunSweeperRecoversImmediatelyAfterRegistration(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	runtimes := service.NewRuntimeService(f.pool, f.q, statusClock)
	sweeper := service.NewRunSweeper(f.runs, runtimes, nil, time.Hour, 0)
	startSweeper(t, sweeper)
	runtimes.OnGenerationReplaced = func(_ context.Context, wsID, runtimeID uuid.UUID, generation int64) {
		sweeper.OnGenerationReplaced(wsID, runtimeID, generation)
	}
	id := f.seedRun(t, f.createRunIssue(t, "in_progress").ID)
	bundle, err := f.runs.Claim(t.Context(), f.ws, f.owner, protocol.ClaimRequest{
		RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation,
	})
	if err != nil || bundle == nil {
		t.Fatalf("initial claim: %v", err)
	}
	in := runtimeInput()
	in.ExpectedGeneration = &f.claim.Generation
	if _, err := runtimes.Register(t.Context(), f.ws, f.owner, in); err != nil {
		t.Fatal(err)
	}
	waitForRecoveredRun(t, f, id, "run failed (runtime generation replaced)")
}

func startSweeper(t *testing.T, sweeper *service.RunSweeper) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := sweeper.Start(ctx)
	t.Cleanup(func() {
		cancel()
		<-done
	})
}

func waitForRecoveredRun(t *testing.T, f runFixture, id uuid.UUID, reason string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		row, err := f.runs.Get(ctx, f.ws, id)
		if err != nil {
			t.Fatal(err)
		}
		if row.Status == "failed" {
			if row.FailureKind != "transient" || row.FailureMessage != reason {
				t.Fatalf("orphan failure = %q %q", row.FailureKind, row.FailureMessage)
			}
			retry, err := f.q.GetRunRetry(ctx, db.GetRunRetryParams{WorkspaceID: f.ws, RetryOfRunID: pgconv.UUID(id)})
			if err != nil || retry == uuid.Nil {
				t.Fatalf("missing retry: %v", err)
			}
			return
		}
		select {
		case <-ctx.Done():
			t.Fatal("run was not recovered")
		case <-ticker.C:
		}
	}
}

func TestRunSweeperGenerationReplacementKeepsChatEventsPrivate(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	chats, chat := newRunChat(t, f)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	sent, err := chats.SendMessage(ctx, f.ws, f.owner, chat.ID, service.SendChatMessageInput{Body: "Private prompt"})
	if err != nil {
		t.Fatal(err)
	}
	f.mustClaim(t, sent.Run.ID)
	publisher := &testutil.RecordingPublisher{}
	f.runs.SetPublisher(publisher)
	retries := make(chan struct{}, 1)
	f.runs.OnRunQueued = func(uuid.UUID, uuid.UUID) { retries <- struct{}{} }
	runtimes := service.NewRuntimeService(f.pool, f.q, statusClock)
	sweeper := service.NewRunSweeper(f.runs, runtimes, nil, time.Hour, 0)
	startSweeper(t, sweeper)
	runtimes.OnGenerationReplaced = func(_ context.Context, ws, runtime uuid.UUID, generation int64) {
		sweeper.OnGenerationReplaced(ws, runtime, generation)
	}
	in := runtimeInput()
	in.ExpectedGeneration = &f.claim.Generation
	if _, err := runtimes.Register(ctx, f.ws, f.owner, in); err != nil {
		t.Fatal(err)
	}
	select {
	case <-retries:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	events := publisher.Drain()
	if len(events) < 2 {
		t.Fatalf("expected failed and retry run events, got %+v", events)
	}
	for _, event := range events {
		if event.UserID == nil || *event.UserID != f.owner {
			t.Fatalf("unscoped chat event %+v", event)
		}
	}
	detail, err := chats.Get(ctx, f.ws, f.owner, chat.ID, service.ChatGetInput{})
	if err != nil || len(detail.QueuedRuns) != 1 || detail.QueuedRuns[0].ChatTurnSeq.Int64 != 1 || detail.ActiveRun != nil {
		t.Fatalf("chat retry = %+v, %v", detail, err)
	}
}
