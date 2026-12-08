package service_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"

	"baton/server/internal/service"
	"baton/server/internal/testutil"
	db "baton/server/pkg/db/generated"
)

func runtimeInput() service.RegisterRuntimesInput {
	return service.RegisterRuntimesInput{
		MachineID: "laptop:one", MachineName: " Laptop ", BootID: uuid.New(),
		DaemonSecret: "test-daemon-secret",
		Runtimes:     []service.RegisterRuntimeInput{{CLIKind: "test-cli", CLIVersion: "1"}},
	}
}

func TestRuntimeRegistrationFencesStaleBoots(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	q := db.New(f.pool)
	now := statusNow
	s := service.NewRuntimeService(f.pool, q, func() time.Time { return now })
	in := runtimeInput()
	register := func(in service.RegisterRuntimesInput) service.Runtime {
		t.Helper()
		out, err := s.Register(t.Context(), f.ws, f.owner, in)
		if err != nil || len(out.Runtimes) != 1 {
			t.Fatalf("register = %+v, %v", out, err)
		}
		return out.Runtimes[0]
	}
	first := register(in)
	if first.Generation != 1 || !first.Online || first.MaxConcurrency != 20 || first.MachineName != "Laptop" || first.BootID != in.BootID {
		t.Fatalf("first runtime = %+v", first)
	}
	stored, err := q.ListRuntimes(t.Context(), f.ws)
	if err != nil || len(stored) != 1 || stored[0].DaemonSecretHash != fmt.Sprintf("%x", sha256.Sum256([]byte(in.DaemonSecret))) {
		t.Fatal("stored runtime should have a SHA-256 hash")
	}
	for _, tc := range []struct {
		owner  uuid.UUID
		secret string
	}{
		{uuid.New(), in.DaemonSecret}, {f.owner, "different-daemon-secret"},
	} {
		request := in
		request.DaemonSecret = tc.secret
		// Changing the requested kind must not bypass existing machine ownership.
		request.Runtimes = []service.RegisterRuntimeInput{{CLIKind: "other-cli"}}
		if _, err := s.Register(t.Context(), f.ws, tc.owner, request); !errors.Is(err, service.ErrRuntimeForbidden) {
			t.Fatalf("wrong credentials = %v", err)
		}
	}

	var calls int
	s.OnGenerationReplaced = func(ctx context.Context, ws, id uuid.UUID, generation int64) {
		calls++
		rows, err := s.List(ctx, ws)
		if err != nil || len(rows) != 1 || rows[0].ID != id || rows[0].Generation != generation || generation != 2 {
			t.Fatalf("generation hook could not read committed runtime: %+v, %v", rows, err)
		}
	}
	publisher := &testutil.RecordingPublisher{}
	s.SetPublisher(publisher)
	now = now.Add(time.Second)
	repeat := register(in)
	if repeat.ID != first.ID || repeat.Generation != 1 || !repeat.LastHeartbeatAt.Equal(now) || calls != 0 {
		t.Fatalf("same boot registration = %+v, hook calls %d", repeat, calls)
	}
	original := in
	in.BootID = uuid.New()
	in.ExpectedGeneration = &first.Generation
	replacement := register(in)
	if replacement.ID != first.ID || replacement.Generation != 2 || calls != 1 {
		t.Fatalf("replacement = %+v, hook calls %d", replacement, calls)
	}
	if repeat := register(in); repeat.Generation != 2 || calls != 1 {
		t.Fatalf("retry with old expectation = %+v, hook calls %d", repeat, calls)
	}
	publisher.Drain()
	if _, err := s.Register(t.Context(), f.ws, f.owner, original); !errors.Is(err, service.ErrStaleGeneration) {
		t.Fatalf("delayed first registration = %v", err)
	}
	in.BootID = original.BootID
	in.Runtimes = append([]service.RegisterRuntimeInput{{CLIKind: "new-kind"}}, in.Runtimes...)
	if _, err := s.Register(t.Context(), f.ws, f.owner, in); !errors.Is(err, service.ErrStaleGeneration) {
		t.Fatalf("delayed registration = %v", err)
	}

	if events := publisher.Drain(); len(events) != 0 {
		t.Fatalf("rejected registrations published %d events", len(events))
	}

	now = now.Add(time.Minute)
	rows, err := s.List(t.Context(), f.ws)
	if err != nil || len(rows) != 1 || rows[0].BootID != replacement.BootID || !rows[0].Online || calls != 1 {
		t.Fatalf("runtime at online boundary = %+v, %v, hook calls %d", rows, err, calls)
	}
	now = now.Add(time.Nanosecond)
	rows, err = s.List(t.Context(), f.ws)
	if err != nil || len(rows) != 1 || rows[0].Online {
		t.Fatalf("runtime after online boundary = %+v, %v", rows, err)
	}
}

func TestRuntimeConcurrentFirstRegistrationBindsWholeMachine(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	q := db.New(f.pool)
	s := service.NewRuntimeService(f.pool, q, statusClock)
	start := make(chan struct{})
	results := make(chan error, 2)
	for _, kind := range []string{"first-cli", "second-cli"} {
		in := runtimeInput()
		in.Runtimes[0].CLIKind = kind
		owner := createWorkspaceUser(t, q, kind+"@example.test")
		testutil.AddWorkspaceMember(t, f.pool, f.ws, owner, "member")
		go func() {
			<-start
			_, err := s.Register(t.Context(), f.ws, owner, in)
			results <- err
		}()
	}
	close(start)
	first, second := <-results, <-results
	if first != nil {
		first, second = second, first
	}
	if first != nil || !errors.Is(second, service.ErrRuntimeForbidden) {
		t.Fatalf("concurrent registrations = %v, %v", first, second)
	}
}

func TestRuntimeRegistrationSharesMachineGeneration(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	s := service.NewRuntimeService(f.pool, db.New(f.pool), statusClock)
	in := runtimeInput()
	register := func(want int64) {
		t.Helper()
		out, err := s.Register(t.Context(), f.ws, f.owner, in)
		if err != nil || len(out.Runtimes) != len(in.Runtimes) {
			t.Fatalf("register = %+v, %v", out, err)
		}
		for _, row := range out.Runtimes {
			if row.Generation != want || row.BootID != in.BootID {
				t.Fatalf("runtime = %+v, want generation %d", row, want)
			}
		}
	}

	in.ExpectedGeneration = new(int64(1))
	if _, err := s.Register(t.Context(), f.ws, f.owner, in); !errors.Is(err, service.ErrStaleGeneration) {
		t.Fatalf("new machine with nonzero expectation = %v", err)
	}
	in.ExpectedGeneration = new(int64(0))
	register(1)

	in.BootID = uuid.New()
	in.ExpectedGeneration = new(int64(1))
	in.Runtimes = append(in.Runtimes, service.RegisterRuntimeInput{CLIKind: "second"})
	register(2)

	in.Runtimes = append(in.Runtimes, service.RegisterRuntimeInput{CLIKind: "third"})
	register(2)

	in.BootID = uuid.New()
	in.ExpectedGeneration = new(int64(2))
	allKinds := in.Runtimes
	var omitted uuid.UUID
	for _, row := range mustRuntimeList(t, s, f.ws) {
		if row.CLIKind == "third" {
			omitted = row.ID
		}
	}
	var notified bool
	s.OnGenerationReplaced = func(_ context.Context, _ uuid.UUID, id uuid.UUID, generation int64) {
		if id == omitted && generation == 3 {
			notified = true
		}
	}
	in.Runtimes = allKinds[:2]
	register(3)
	for _, row := range mustRuntimeList(t, s, f.ws) {
		if row.ID == omitted && (row.Online || row.Generation != 3 || row.BootID != in.BootID || row.LastHeartbeatAt.Unix() != 0 || !row.UpdatedAt.Equal(statusClock()) || !notified) {
			t.Fatalf("omitted runtime was not fenced: %+v, notified=%v", row, notified)
		}
	}
	in.Runtimes = allKinds
	in.ExpectedGeneration = nil
	register(3)
}

func mustRuntimeList(t *testing.T, s *service.RuntimeService, ws uuid.UUID) []service.Runtime {
	t.Helper()
	rows, err := s.List(t.Context(), ws)
	if err != nil {
		t.Fatal(err)
	}
	return rows
}
