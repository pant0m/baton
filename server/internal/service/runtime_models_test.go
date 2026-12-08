package service

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/protocol"
)

type modelTestRuntime struct {
	daemonRPCQueries
	row       db.Runtime
	connected bool
	calls     chan modelTestCall
}

func (r *modelTestRuntime) GetRuntime(ctx context.Context, key db.GetRuntimeParams) (db.Runtime, error) {
	if err := ctx.Err(); err != nil {
		return db.Runtime{}, err
	}
	if r.row.ID != key.ID || r.row.WorkspaceID != key.WorkspaceID {
		return db.Runtime{}, pgx.ErrNoRows
	}
	return r.row, nil
}

func (r *modelTestRuntime) IsConnected(target protocol.RuntimeTarget) bool {
	return r.connected && target.Generation == r.row.Generation
}

type modelTestCall struct {
	target protocol.RuntimeTarget
	method string
	params json.RawMessage
	reply  chan protocol.RPCResponsePayload
}

func (r *modelTestRuntime) CallRPC(ctx context.Context, target protocol.RuntimeTarget, method string, params json.RawMessage, _ time.Duration) (protocol.RPCResponsePayload, error) {
	call := modelTestCall{target: target, method: method, params: params, reply: make(chan protocol.RPCResponsePayload, 1)}
	r.calls <- call
	select {
	case reply := <-call.reply:
		return reply, nil
	case <-ctx.Done():
		return protocol.RPCResponsePayload{}, ctx.Err()
	}
}

func (c modelTestCall) answer(id string) {
	result, _ := json.Marshal(protocol.ListModelsResponse{Models: []protocol.RuntimeModel{{ID: id}}})
	c.reply <- protocol.RPCResponsePayload{OK: true, Result: result}
}

type modelCacheTest struct {
	t       *testing.T
	service *DaemonRPCService
	runtime *modelTestRuntime
	now     time.Time
	key     db.GetRuntimeParams
}

func newModelCacheTest(t *testing.T) *modelCacheTest {
	key := db.GetRuntimeParams{WorkspaceID: uuid.New(), ID: uuid.New()}
	runtime := &modelTestRuntime{
		row: db.Runtime{
			ID: key.ID, WorkspaceID: key.WorkspaceID, OwnerUserID: uuid.New(), Generation: 1, LastHeartbeatAt: time.Now(),
			SharingMode: RuntimeSharingWorkspace,
		},
		connected: true,
		calls:     make(chan modelTestCall, 8),
	}
	f := &modelCacheTest{t: t, runtime: runtime, now: runtime.row.LastHeartbeatAt, key: key}
	f.service = &DaemonRPCService{q: runtime, hub: runtime, now: func() time.Time { return f.now }, models: newRuntimeModelsCache()}
	return f
}

func (f *modelCacheTest) advance(age time.Duration) {
	f.now = f.now.Add(age)
	f.runtime.row.LastHeartbeatAt = f.now
}

type modelTestResult struct {
	response protocol.ListModelsResponse
	err      error
}

func (f *modelCacheTest) request(ctx context.Context, refresh bool) <-chan modelTestResult {
	done := make(chan modelTestResult, 1)
	go func() {
		out, err := f.service.RuntimeModels(ctx, f.key.WorkspaceID, f.key.ID, refresh)
		done <- modelTestResult{out, err}
	}()
	return done
}

func (f *modelCacheTest) result(done <-chan modelTestResult) modelTestResult {
	f.t.Helper()
	synctest.Wait()
	select {
	case result := <-done:
		return result
	default:
		f.t.Fatal("model request is still waiting for a probe")
		return modelTestResult{}
	}
}

func (f *modelCacheTest) model(done <-chan modelTestResult, id string) protocol.ListModelsResponse {
	f.t.Helper()
	result := f.result(done)
	if result.err != nil || len(result.response.Models) != 1 || result.response.Models[0].ID != id {
		f.t.Fatalf("models = %+v, %v, want %q", result.response, result.err, id)
	}
	return result.response
}

func (f *modelCacheTest) probe() modelTestCall {
	f.t.Helper()
	synctest.Wait()
	if got := len(f.runtime.calls); got != 1 {
		f.t.Fatalf("pending probes = %d, want 1", got)
	}
	call := <-f.runtime.calls
	if call.method != protocol.RPCListModels || call.target.Generation != f.runtime.row.Generation {
		f.t.Fatalf("unexpected probe: %+v", call)
	}
	return call
}

func (f *modelCacheTest) noProbe() {
	f.t.Helper()
	synctest.Wait()
	if got := len(f.runtime.calls); got != 0 {
		f.t.Fatalf("pending probes = %d, want 0", got)
	}
}

func (f *modelCacheTest) seed() protocol.ListModelsResponse {
	f.t.Helper()
	first := f.request(f.t.Context(), false)
	call := f.probe()
	if string(call.params) != "null" {
		f.t.Fatalf("plain probe params = %s", call.params)
	}
	call.answer("old")
	return f.model(first, "old")
}

func TestRuntimeModelsCache(t *testing.T) {
	t.Parallel()
	t.Run("fresh and force refresh", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newModelCacheTest(t)
			f.seed().Models[0].ID = "caller mutation"
			f.advance(time.Minute - time.Nanosecond)
			f.model(f.request(t.Context(), false), "old")
			f.noProbe()

			forced := f.request(t.Context(), true)
			// The executor keeps its own cache, so a forced refresh asks it to skip that one too.
			call := f.probe()
			if string(call.params) != `{"refresh":true}` {
				t.Fatalf("forced probe params = %s", call.params)
			}
			call.answer("new")
			f.model(forced, "new")
			f.model(f.request(t.Context(), false), "new")
			f.noProbe()
		})
	})
	t.Run("stale refresh survives cancellation", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newModelCacheTest(t)
			f.seed()
			f.advance(time.Minute)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			f.model(f.request(ctx, false), "old")
			call := f.probe()
			cancel()
			f.model(f.request(t.Context(), false), "old")
			f.noProbe()
			call.answer("new")
			f.service.models.probes.Wait()
			f.model(f.request(t.Context(), false), "new")
			f.noProbe()
		})
	})
	t.Run("concurrent miss has independent waiters", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newModelCacheTest(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			first := f.request(ctx, false)
			call := f.probe()
			second := f.request(t.Context(), false)
			third := f.request(t.Context(), true)
			f.noProbe()
			cancel()
			if err := f.result(first).err; !errors.Is(err, context.Canceled) {
				t.Fatalf("canceled waiter = %v", err)
			}
			call.answer("shared")
			f.model(second, "shared")
			f.model(third, "shared")
			f.noProbe()
		})
	})
	t.Run("failed refresh preserves snapshot", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newModelCacheTest(t)
			f.seed()
			f.advance(time.Minute)
			f.model(f.request(t.Context(), false), "old")
			f.probe().reply <- protocol.RPCResponsePayload{Error: &protocol.RPCError{Code: "list_models_failed"}}
			f.service.models.probes.Wait()
			f.model(f.request(t.Context(), false), "old")
			f.probe().answer("new")
			f.service.models.probes.Wait()
		})
	})
	t.Run("generation change fences in-flight reply", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newModelCacheTest(t)
			f.seed()
			f.advance(time.Minute)
			f.model(f.request(t.Context(), false), "old")
			old := f.probe()
			f.runtime.row.Generation++
			current := f.request(t.Context(), false)
			f.noProbe()
			old.answer("superseded")
			call := f.probe()
			if cached := f.service.models.snapshots[f.key].response.Models; len(cached) != 1 || cached[0].ID != "old" {
				t.Fatalf("superseded reply changed cached models: %+v", cached)
			}
			call.answer("current")
			f.model(current, "current")
			f.model(f.request(t.Context(), false), "current")
		})
	})
	t.Run("expired snapshots are pruned", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newModelCacheTest(t)
			f.seed()
			otherKey := db.GetRuntimeParams{WorkspaceID: f.key.WorkspaceID, ID: uuid.New()}
			f.service.models.snapshots[otherKey] = f.service.models.snapshots[f.key]
			f.advance(24 * time.Hour)
			current := f.request(t.Context(), false)
			call := f.probe()
			if len(f.service.models.snapshots) != 0 {
				t.Fatal("expired snapshots were retained")
			}
			call.answer("current")
			f.model(current, "current")
		})
	})
	t.Run("offline and deleted runtimes cannot use snapshots", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newModelCacheTest(t)
			f.seed()
			f.runtime.connected = false
			if err := f.result(f.request(t.Context(), false)).err; !errors.Is(err, ErrRuntimeOffline) {
				t.Fatalf("disconnected runtime = %v", err)
			}
			f.runtime.connected = true
			f.runtime.row.LastHeartbeatAt = f.now.Add(-time.Hour)
			if err := f.result(f.request(t.Context(), false)).err; !errors.Is(err, ErrRuntimeOffline) {
				t.Fatalf("expired heartbeat = %v", err)
			}
			f.runtime.row.ID = uuid.Nil
			if err := f.result(f.request(t.Context(), false)).err; !errors.Is(err, ErrRuntimeNotFound) {
				t.Fatalf("deleted runtime = %v", err)
			}
			if _, exists := f.service.models.snapshots[f.key]; exists {
				t.Fatal("snapshot for deleted runtime was retained")
			}
			f.noProbe()
		})
	})
}
