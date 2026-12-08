package service_test

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"baton/server/internal/service"
	"baton/server/internal/testutil"
	db "baton/server/pkg/db/generated"
)

func TestRuntimeDeleteRefusesOnlineUnknownAndBusyRuntimes(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	now := statusNow
	s := service.NewRuntimeService(f.pool, db.New(f.pool), func() time.Time { return now })
	publisher := &testutil.RecordingPublisher{}
	s.SetPublisher(publisher)

	if _, err := s.Delete(t.Context(), f.ws, uuid.New()); !errors.Is(err, service.ErrRuntimeNotFound) {
		t.Fatalf("unknown runtime = %v", err)
	}
	foreign := testutil.InsertRuntime(t, f.pool, uuid.New(), f.owner, now.Add(-time.Hour))
	if _, err := s.Delete(t.Context(), f.ws, foreign); !errors.Is(err, service.ErrRuntimeNotFound) {
		t.Fatalf("other workspace runtime = %v", err)
	}
	online := testutil.InsertRuntime(t, f.pool, f.ws, f.owner, now.Add(-30*time.Second))
	if _, err := s.Delete(t.Context(), f.ws, online); !errors.Is(err, service.ErrRuntimeOnline) {
		t.Fatalf("online runtime = %v", err)
	}
	for _, status := range []string{"claimed", "running"} {
		busy := testutil.InsertRuntime(t, f.pool, f.ws, f.owner, now.Add(-time.Hour))
		agent := testutil.InsertAgent(t, f.pool, f.ws, f.owner, busy, "Busy "+status, false)
		testutil.InsertRun(t, f.pool, testutil.SeedRun{WorkspaceID: f.ws, AgentID: agent, RuntimeID: busy, Status: status, CreatedAt: now})
		if _, err := s.Delete(t.Context(), f.ws, busy); !errors.Is(err, service.ErrRuntimeInUse) {
			t.Fatalf("%s runtime = %v", status, err)
		}
		var bound int
		if err := f.pool.QueryRow(t.Context(), "SELECT count(*) FROM agents WHERE id = $1 AND runtime_id = $2", agent, busy).Scan(&bound); err != nil || bound != 1 {
			t.Fatalf("refused delete changed agent binding: %d %v", bound, err)
		}
	}
	var runtimes int
	if err := f.pool.QueryRow(t.Context(), "SELECT count(*) FROM runtimes WHERE workspace_id = $1", f.ws).Scan(&runtimes); err != nil || runtimes != 3 {
		t.Fatalf("refused deletes removed runtimes: %d %v", runtimes, err)
	}
	if events := publisher.Drain(); len(events) != 0 {
		t.Fatalf("refused deletes published %+v", events)
	}
}

func TestRuntimeDeleteUnbindsAgentsAndKeepsRunHistory(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	now := statusNow
	s := service.NewRuntimeService(f.pool, db.New(f.pool), func() time.Time { return now })
	publisher := &testutil.RecordingPublisher{}
	s.SetPublisher(publisher)

	target := testutil.InsertRuntime(t, f.pool, f.ws, f.owner, now.Add(-61*time.Second))
	keep := testutil.InsertRuntime(t, f.pool, f.ws, f.owner, now.Add(-time.Hour))
	active := testutil.InsertAgent(t, f.pool, f.ws, f.owner, target, "Active", false)
	archived := testutil.InsertAgent(t, f.pool, f.ws, f.owner, target, "Archived", true)
	elsewhere := testutil.InsertAgent(t, f.pool, f.ws, f.owner, keep, "Elsewhere", false)
	var history []uuid.UUID
	for _, status := range []string{"completed", "failed", "cancelled", "queued"} {
		history = append(history, testutil.InsertRun(t, f.pool, testutil.SeedRun{
			WorkspaceID: f.ws, AgentID: active, RuntimeID: target, Status: status, CreatedAt: now.Add(-time.Hour),
		}))
	}
	keptRun := testutil.InsertRun(t, f.pool, testutil.SeedRun{WorkspaceID: f.ws, AgentID: elsewhere, RuntimeID: keep, Status: "running", CreatedAt: now})

	got, err := s.Delete(t.Context(), f.ws, target)
	if err != nil {
		t.Fatal(err)
	}
	wantAgents := []uuid.UUID{active, archived}
	slices.SortFunc(wantAgents, func(a, b uuid.UUID) int { return slices.Compare(a[:], b[:]) })
	if got.DeletedRuntimeID != target || !slices.Equal(got.UnboundAgentIDs, wantAgents) {
		t.Fatalf("delete result = %+v, want agents %v", got, wantAgents)
	}

	var exists bool
	if err := f.pool.QueryRow(t.Context(), "SELECT EXISTS(SELECT 1 FROM runtimes WHERE id = $1)", target).Scan(&exists); err != nil || exists {
		t.Fatalf("runtime still exists: %v %v", exists, err)
	}
	for _, id := range wantAgents {
		var bound bool
		var updated time.Time
		if err := f.pool.QueryRow(t.Context(), "SELECT runtime_id IS NOT NULL, updated_at FROM agents WHERE id = $1", id).Scan(&bound, &updated); err != nil || bound || !updated.Equal(now) {
			t.Fatalf("agent %s bound=%v updated=%v err=%v", id, bound, updated, err)
		}
	}
	var otherRuntime uuid.UUID
	if err := f.pool.QueryRow(t.Context(), "SELECT runtime_id FROM agents WHERE id = $1", elsewhere).Scan(&otherRuntime); err != nil || otherRuntime != keep {
		t.Fatalf("unrelated agent binding = %v %v", otherRuntime, err)
	}
	for _, id := range history {
		var status string
		var hasRuntime bool
		if err := f.pool.QueryRow(t.Context(), "SELECT status, runtime_id IS NOT NULL FROM runs WHERE id = $1", id).Scan(&status, &hasRuntime); err != nil || hasRuntime {
			t.Fatalf("history run %s status=%s runtime=%v err=%v", id, status, hasRuntime, err)
		}
	}
	var keptRuntime uuid.UUID
	if err := f.pool.QueryRow(t.Context(), "SELECT runtime_id FROM runs WHERE id = $1", keptRun).Scan(&keptRuntime); err != nil || keptRuntime != keep {
		t.Fatalf("unrelated run runtime = %v %v", keptRuntime, err)
	}

	events := publisher.Drain()
	if len(events) != 3 || events[0].Type != service.EventRuntimeChanged || events[0].Value != target || events[0].WorkspaceID != f.ws {
		t.Fatalf("events = %+v", events)
	}
	for i, id := range wantAgents {
		if events[i+1].Type != service.EventAgentChanged || events[i+1].Value != id {
			t.Fatalf("agent event %d = %+v", i, events[i+1])
		}
	}

	// A runtime with no agents still returns an empty, non-nil list.
	bare := testutil.InsertRuntime(t, f.pool, f.ws, f.owner, now.Add(-time.Hour))
	got, err = s.Delete(t.Context(), f.ws, bare)
	if err != nil || got.UnboundAgentIDs == nil || len(got.UnboundAgentIDs) != 0 {
		t.Fatalf("bare delete = %+v %v", got, err)
	}
	if _, err := s.Delete(t.Context(), f.ws, bare); !errors.Is(err, service.ErrRuntimeNotFound) {
		t.Fatalf("second delete = %v", err)
	}
}
