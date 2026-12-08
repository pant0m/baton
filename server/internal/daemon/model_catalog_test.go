package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"baton/server/pkg/agent"
	"baton/server/pkg/protocol"
)

// listingAdapter answers ListModels from a queue of results and counts the calls.
type listingAdapter struct {
	staticSessionAdapter
	mu       sync.Mutex
	calls    int
	answers  []listAnswer
	gate     chan struct{} // when set, each ListModels waits for one receive
	verified bool
}

type listAnswer struct {
	out protocol.ListModelsResponse
	err error
}

func (a *listingAdapter) ListModels(ctx context.Context, _ agent.ListModelsOptions) (protocol.ListModelsResponse, error) {
	if a.gate != nil {
		select {
		case <-a.gate:
		case <-ctx.Done():
			return protocol.ListModelsResponse{}, ctx.Err()
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.calls++
	if len(a.answers) == 0 {
		return protocol.ListModelsResponse{}, errors.New("no more answers")
	}
	answer := a.answers[0]
	if len(a.answers) > 1 {
		a.answers = a.answers[1:]
	}
	return answer.out, answer.err
}

func (a *listingAdapter) callCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.calls
}

// checkingAdapter is a listingAdapter whose CLI names every model it runs.
type checkingAdapter struct{ *listingAdapter }

func (a checkingAdapter) ModelCheckForm(model, level string, env map[string]string) (string, string, bool) {
	if env["ROUTED"] != "" {
		return "", "", false
	}
	return model, level, true
}

func models(ids ...string) protocol.ListModelsResponse {
	out := protocol.ListModelsResponse{Models: []protocol.RuntimeModel{}}
	for _, id := range ids {
		out.Models = append(out.Models, protocol.RuntimeModel{ID: id, ModelID: id, Name: id})
	}
	return out
}

type testClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *testClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

func newTestCatalog(adapter agent.Adapter) (*modelCatalog, *testClock) {
	clock := &testClock{now: time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)}
	c := newModelCatalog(adapter, "")
	c.now = clock.Now
	return c, clock
}

func modelIDs(out protocol.ListModelsResponse) []string {
	ids := make([]string, 0, len(out.Models))
	for _, m := range out.Models {
		ids = append(ids, m.ID)
	}
	return ids
}

func TestModelCatalogServesAFreshAnswerWithoutStartingTheCLI(t *testing.T) {
	t.Parallel()
	a := &listingAdapter{answers: []listAnswer{{out: models("a")}, {out: models("b")}}}
	c, clock := newTestCatalog(a)
	for range 3 {
		out, err := c.Get(t.Context(), false)
		if err != nil || len(out.Models) != 1 || out.Models[0].ID != "a" {
			t.Fatalf("Get = %+v, %v", out, err)
		}
		clock.Advance(time.Minute)
	}
	if a.callCount() != 1 {
		t.Fatalf("ListModels ran %d times, want 1", a.callCount())
	}
}

func TestModelCatalogServesAStaleAnswerWhileItRefreshes(t *testing.T) {
	t.Parallel()
	a := &listingAdapter{answers: []listAnswer{{out: models("a")}, {out: models("b")}}}
	c, clock := newTestCatalog(a)
	if _, err := c.Get(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	clock.Advance(modelCatalogFreshFor)
	a.gate = make(chan struct{})
	out, err := c.Get(t.Context(), false)
	if err != nil || modelIDs(out)[0] != "a" {
		t.Fatalf("stale Get = %+v, %v; want the stale answer at once", out, err)
	}
	// A second caller during the refresh does not start another discovery.
	if out, _ := c.Get(t.Context(), false); modelIDs(out)[0] != "a" {
		t.Fatalf("second stale Get = %+v", out)
	}
	a.gate <- struct{}{}
	c.wait()
	if a.callCount() != 2 {
		t.Fatalf("ListModels ran %d times, want 2", a.callCount())
	}
	if out, _ := c.Get(t.Context(), false); modelIDs(out)[0] != "b" {
		t.Fatalf("after refresh Get = %+v, want b", out)
	}
}

func TestModelCatalogDropsAnAnswerPastItsMaximumAge(t *testing.T) {
	t.Parallel()
	a := &listingAdapter{answers: []listAnswer{{out: models("a")}, {err: errors.New("CLI gone")}}}
	c, clock := newTestCatalog(a)
	if _, err := c.Get(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	clock.Advance(modelCatalogMaxAge)
	out, err := c.Get(t.Context(), false)
	if err == nil || len(out.Models) != 0 {
		t.Fatalf("expired Get = %+v, %v; want the failed discovery, not the expired answer", out, err)
	}
}

func TestModelCatalogNeverCachesAFailedOrEmptyDiscovery(t *testing.T) {
	t.Parallel()
	a := &listingAdapter{answers: []listAnswer{{err: errors.New("not signed in")}, {out: models()}, {out: models("a")}}}
	c, _ := newTestCatalog(a)
	if _, err := c.Get(t.Context(), false); err == nil {
		t.Fatal("failed discovery returned no error")
	}
	if out, err := c.Get(t.Context(), false); err != nil || len(out.Models) != 0 {
		t.Fatalf("empty discovery = %+v, %v", out, err)
	}
	if out, err := c.Get(t.Context(), false); err != nil || modelIDs(out)[0] != "a" {
		t.Fatalf("third Get = %+v, %v; want a new discovery", out, err)
	}
	if a.callCount() != 3 {
		t.Fatalf("ListModels ran %d times, want 3", a.callCount())
	}
}

func TestModelCatalogRefreshBypassesAFreshAnswer(t *testing.T) {
	t.Parallel()
	a := &listingAdapter{answers: []listAnswer{{out: models("a")}, {out: models("b")}}}
	c, _ := newTestCatalog(a)
	if _, err := c.Get(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	out, err := c.Get(t.Context(), true)
	if err != nil || modelIDs(out)[0] != "b" || a.callCount() != 2 {
		t.Fatalf("refresh Get = %+v, %v after %d calls", out, err, a.callCount())
	}
}

func TestModelCatalogRefreshFailureKeepsTheLastAnswer(t *testing.T) {
	t.Parallel()
	a := &listingAdapter{answers: []listAnswer{{out: models("a")}, {err: errors.New("timeout")}}}
	c, _ := newTestCatalog(a)
	if _, err := c.Get(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Get(t.Context(), true); err == nil {
		t.Fatal("failed refresh returned no error")
	}
	if out, err := c.Get(t.Context(), false); err != nil || modelIDs(out)[0] != "a" {
		t.Fatalf("Get after failed refresh = %+v, %v", out, err)
	}
}

func TestListModelsRPCRefreshReachesTheCache(t *testing.T) {
	t.Parallel()
	a := &listingAdapter{answers: []listAnswer{{out: models("a")}, {out: models("b")}}}
	rpc := rpcHandler{adapter: a}
	rpc.models, _ = newTestCatalog(a)
	first := rpcDecode[protocol.ListModelsResponse](t, rpc.handle(t.Context(), protocol.RPCRequestPayload{Method: protocol.RPCListModels}))
	cached := rpcDecode[protocol.ListModelsResponse](t, rpc.handle(t.Context(), protocol.RPCRequestPayload{Method: protocol.RPCListModels}))
	params, _ := json.Marshal(protocol.ListModelsRequest{Refresh: true})
	refreshed := rpcDecode[protocol.ListModelsResponse](t, rpc.handle(t.Context(), protocol.RPCRequestPayload{Method: protocol.RPCListModels, Params: params}))
	if modelIDs(first)[0] != "a" || modelIDs(cached)[0] != "a" || modelIDs(refreshed)[0] != "b" || a.callCount() != 2 {
		t.Fatalf("first %v, cached %v, refreshed %v after %d calls", modelIDs(first), modelIDs(cached), modelIDs(refreshed), a.callCount())
	}
}

func TestCheckRunRefusesAModelOutsideAVerifiedCatalog(t *testing.T) {
	t.Parallel()
	a := checkingAdapter{&listingAdapter{answers: []listAnswer{{out: models("grok-4.7")}}}}
	c, _ := newTestCatalog(a)
	err := c.checkRun(t.Context(), "grok-9", "", nil)
	var check *agent.ModelCheckError
	if !errors.As(err, &check) || check.Code != agent.FailureCodeModelUnavailable || check.Model != "grok-9" {
		t.Fatalf("checkRun = %v, want model_unavailable", err)
	}
	if err := c.checkRun(t.Context(), "grok-4.7", "", nil); err != nil {
		t.Fatalf("listed model refused: %v", err)
	}
}

func TestCheckRunStartsWhenTheCatalogIsUnknown(t *testing.T) {
	t.Parallel()
	for name, answer := range map[string]listAnswer{
		"discovery failed": {err: errors.New("not signed in")},
		"empty catalog":    {out: models()},
	} {
		t.Run(name, func(t *testing.T) {
			c, _ := newTestCatalog(checkingAdapter{&listingAdapter{answers: []listAnswer{answer}}})
			if err := c.checkRun(t.Context(), "grok-9", "high", nil); err != nil {
				t.Fatalf("checkRun = %v, want the run to start", err)
			}
		})
	}
	t.Run("adapter without a verified list", func(t *testing.T) {
		a := &listingAdapter{answers: []listAnswer{{out: models("grok-4.7")}}}
		c, _ := newTestCatalog(a)
		if err := c.checkRun(t.Context(), "grok-9", "", nil); err != nil || a.callCount() != 0 {
			t.Fatalf("checkRun = %v after %d discoveries", err, a.callCount())
		}
	})
	t.Run("routed elsewhere", func(t *testing.T) {
		a := &listingAdapter{answers: []listAnswer{{out: models("grok-4.7")}}}
		c, _ := newTestCatalog(checkingAdapter{a})
		if err := c.checkRun(t.Context(), "grok-9", "", map[string]string{"ROUTED": "1"}); err != nil || a.callCount() != 0 {
			t.Fatalf("checkRun = %v after %d discoveries", err, a.callCount())
		}
	})
}

// A stale list may predate a CLI upgrade, so it alone never refuses a run.
func TestCheckRunConfirmsARefusalWithAFreshList(t *testing.T) {
	t.Parallel()
	a := &listingAdapter{answers: []listAnswer{{out: models("grok-4.7")}, {out: models("grok-4.7", "grok-5")}}}
	c, clock := newTestCatalog(checkingAdapter{a})
	if _, err := c.Get(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	clock.Advance(modelCatalogFreshFor)
	if err := c.checkRun(t.Context(), "grok-5", "", nil); err != nil {
		t.Fatalf("checkRun = %v, want the model the fresh list names", err)
	}
	c.wait()
}

// After a failed discovery, runs in the next minute start without waiting for another one.
func TestCheckRunDoesNotRepeatAFailedDiscoveryForEveryRun(t *testing.T) {
	t.Parallel()
	a := &listingAdapter{answers: []listAnswer{{err: errors.New("not signed in")}, {out: models("grok-4.7")}}}
	c, clock := newTestCatalog(checkingAdapter{a})
	for range 3 {
		if err := c.checkRun(t.Context(), "grok-9", "", nil); err != nil {
			t.Fatalf("checkRun = %v", err)
		}
	}
	if a.callCount() != 1 {
		t.Fatalf("ListModels ran %d times, want 1", a.callCount())
	}
	clock.Advance(modelCatalogFailureBackoff)
	if err := c.checkRun(t.Context(), "grok-9", "", nil); err == nil {
		t.Fatal("checkRun after the backoff did not use the new list")
	}
}

// A run whose model the CLI's own list does not name fails before the CLI starts, permanently and
// with a code; the same run starts when discovery fails.
func TestDaemonExecuteChecksTheModelBeforeStartingTheCLI(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name      string
		answer    listAnswer
		model     string
		level     string
		wantCode  string
		wantStart bool
	}{
		{name: "model outside the list", answer: listAnswer{out: models("grok-4.7")}, model: "grok-9", wantCode: agent.FailureCodeModelUnavailable},
		{name: "unsupported thinking level", answer: listAnswer{out: protocol.ListModelsResponse{Models: []protocol.RuntimeModel{
			{ID: "opus", ModelID: "claude-opus-5-5", ThinkingLevels: []string{"low", "high"}},
		}}}, model: "opus", level: "max", wantCode: agent.FailureCodeThinkingLevelUnsupported},
		{name: "listed alias", answer: listAnswer{out: protocol.ListModelsResponse{Models: []protocol.RuntimeModel{
			{ID: "opus", ModelID: "claude-opus-5-5", ThinkingLevels: []string{"low", "high"}},
		}}}, model: "claude-opus-5-5", level: "high", wantStart: true},
		{name: "discovery failed", answer: listAnswer{err: errors.New("not signed in")}, model: "grok-9", wantStart: true},
		{name: "empty list", answer: listAnswer{out: models()}, model: "grok-9", wantStart: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wsID, runtimeID, runID, issueID := uuid.New(), uuid.New(), uuid.New(), uuid.New()
			finishedCh := make(chan protocol.FinishRunRequest, 1)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case strings.HasSuffix(r.URL.Path, "/start"):
					respond(t, w, protocol.StartRunResponse{RunID: runID, Status: "running", StartedAt: time.Now()})
				case strings.HasSuffix(r.URL.Path, "/heartbeat"):
					respond(t, w, protocol.RunHeartbeatResponse{RunID: runID, Status: "running", LeaseUntil: time.Now().Add(time.Minute)})
				case strings.HasSuffix(r.URL.Path, "/events"):
					in := readRequest[protocol.EventsBatchRequest](t, r)
					var last int64
					if len(in.Events) > 0 {
						last = in.Events[len(in.Events)-1].Seq
					}
					respond(t, w, protocol.EventsBatchResponse{Inserted: len(in.Events), AckedSeq: last})
				case strings.HasSuffix(r.URL.Path, "/finish"):
					in := readRequest[protocol.FinishRunRequest](t, r)
					finishedCh <- in
					respond(t, w, protocol.FinishRunResponse{RunID: runID, Status: in.Outcome})
				default:
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			defer srv.Close()
			dataDir, err := canonicalPath(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			browseRoot, err := canonicalPath(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			cfg := Config{
				APIURL: srv.URL, PAT: testPAT, WorkspaceID: wsID.String(),
				DataDir: dataDir, BrowseRoot: browseRoot, MaxConcurrency: 1, RunHeartbeatInterval: time.Second,
			}
			client, err := newClient(cfg, strings.Repeat("a", 64))
			if err != nil {
				t.Fatal(err)
			}
			var started atomic.Bool
			lister := &listingAdapter{answers: []listAnswer{tc.answer}}
			lister.staticSessionAdapter = staticSessionAdapter{
				kind: agent.EngineKinds()[0],
				start: func(context.Context, agent.RunOptions) (agent.Session, error) {
					started.Store(true)
					return nil, errors.New("stop after start")
				},
			}
			adapter := checkingAdapter{lister}
			d := &daemon{
				cfg: cfg, client: client, adapter: adapter,
				runtime: protocol.RegisteredRuntime{ID: runtimeID, WorkspaceID: wsID, MachineID: "m1", MachineName: "build-mac", Generation: 1},
				skills:  SkillManager{DataDir: dataDir}, locks: &DirLocks{}, active: make(map[uuid.UUID]*activeRun),
				rpc: &rpcHandler{cfg: cfg, adapter: adapter},
			}
			agentID := uuid.New()
			bundle := &protocol.RunExecutionBundle{
				Run: protocol.RunDescriptor{
					ID: runID, WorkspaceID: wsID, Scope: "issue", IssueID: issueID,
					AgentID: agentID, RuntimeID: runtimeID, Generation: 1, RunMode: "rpc", TriggerKind: "assign",
				},
				RunToken: testRunToken,
				Issue:    protocol.IssueSnapshot{ID: issueID, Identifier: "BAT-1", Title: "Check the model"},
				Agent:    protocol.AgentExecutionConfig{ID: agentID, Name: "ModelBot", Model: tc.model, ThinkingLevel: tc.level},
			}
			d.execute(t.Context(), t.Context(), bundle, time.Now().Add(time.Minute), func(err error) {
				t.Errorf("unexpected fatal daemon error: %v", err)
			})
			fin := receive(t, finishedCh)
			if started.Load() != tc.wantStart {
				t.Fatalf("CLI started = %v, want %v", started.Load(), tc.wantStart)
			}
			if tc.wantStart {
				return
			}
			if fin.Outcome != "failed" || fin.FailureKind != agent.FailurePermanent || fin.FailureCode != tc.wantCode ||
				!strings.Contains(fin.FailureMessage, tc.model) {
				t.Fatalf("FinishRunRequest = %+v, want failed / permanent / %q naming the model", fin, tc.wantCode)
			}
		})
	}
}
