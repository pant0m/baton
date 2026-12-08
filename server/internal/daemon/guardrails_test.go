package daemon

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"baton/server/pkg/agent"
	"baton/server/pkg/protocol"
	"github.com/google/uuid"
)

func TestBudgetTracker(t *testing.T) {
	t.Parallel()
	maxTokens := int64(1000)
	maxCost := 0.50
	tracker := NewBudgetTracker(&maxTokens, &maxCost)

	cost1 := 0.20
	exceeded, tokens, cost := tracker.Record(protocol.UsageSnapshot{
		Provider: "p1", Model: "m1",
		InputTokens: 300, OutputTokens: 100, CacheReadTokens: 50, CacheWriteTokens: 50,
		CostUSD: &cost1, ObservationSeq: 1,
	})
	if exceeded || tokens != 500 || cost != 0.20 {
		t.Fatalf("first snapshot = (%v, %d, %f), want (false, 500, 0.20)", exceeded, tokens, cost)
	}

	// Out-of-order lower observation_seq for same (provider, model) is ignored.
	costStale := 0.99
	exceeded, tokens, _ = tracker.Record(protocol.UsageSnapshot{
		Provider: "p1", Model: "m1", TotalTokens: 9999, CostUSD: &costStale, ObservationSeq: 0,
	})
	// ObservationSeq == 0 is allowed for callers that don't set seq; test explicit stale seq < current:
	tracker = NewBudgetTracker(&maxTokens, &maxCost)
	tracker.Record(protocol.UsageSnapshot{Provider: "p1", Model: "m1", TotalTokens: 600, CostUSD: &cost1, ObservationSeq: 2})
	exceeded, tokens, _ = tracker.Record(protocol.UsageSnapshot{Provider: "p1", Model: "m1", TotalTokens: 9999, CostUSD: &costStale, ObservationSeq: 1})
	if exceeded || tokens != 600 {
		t.Fatalf("stale seq snapshot = (%v, %d), want (false, 600)", exceeded, tokens)
	}

	// Second model adds to sum across (provider, model) pairs and trips token limit (600 + 450 = 1050 > 1000).
	cost2 := 0.10
	exceeded, tokens, cost = tracker.Record(protocol.UsageSnapshot{
		Provider: "p1", Model: "m2", TotalTokens: 450, CostUSD: &cost2, ObservationSeq: 1,
	})
	if !exceeded || tokens != 1050 {
		t.Fatalf("combined models = (%v, %d, %f), want (true, 1050, 0.30)", exceeded, tokens, cost)
	}

	// Cost-only trip.
	costOnlyTracker := NewBudgetTracker(nil, &maxCost)
	highCost := 0.51
	exceeded, _, _ = costOnlyTracker.Record(protocol.UsageSnapshot{
		Provider: "p2", Model: "m1", TotalTokens: 10, CostUSD: &highCost,
	})
	if !exceeded {
		t.Fatal("expected cost limit to trip")
	}
}

func toolStartPayload(t *testing.T, name, rawArgs string) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(map[string]any{
		"callId": uuid.NewString(),
		"name":   name,
		"args":   json.RawMessage(rawArgs),
	})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestDoomLoopDetectorPatternsAndCanonicalJSON(t *testing.T) {
	t.Parallel()
	det := NewDoomLoopDetector(true)

	// 4 identical calls with reordered JSON keys and varying whitespace must hash identically and trip on the 4th.
	variants := []string{
		`{"b": 1, "a": {"y": "hello", "x": [1, 2]}}`,
		`{"a":{"x":[1,2],"y":"hello"},"b":1}`,
		`{ "a" : { "y": "hello", "x": [ 1, 2 ] }, "b": 1 }`,
		`{"b":1,"a":{"x":[1,2],"y":"hello"}}`,
	}
	for i, args := range variants {
		tripped := det.InspectEvent(protocol.EventKindToolStart, toolStartPayload(t, "exec_cmd", args))
		want := i == 3
		if tripped != want {
			t.Fatalf("call %d tripped = %v, want %v", i+1, tripped, want)
		}
	}

	// Reset and test 3 alternating cycles: A, B, A, B, A, B (6 calls).
	det.ResetWindow()
	callA := toolStartPayload(t, "read_file", `{"path":"a.go"}`)
	callB := toolStartPayload(t, "grep_search", `{"pattern":"foo"}`)
	seq := []json.RawMessage{callA, callB, callA, callB, callA, callB}
	for i, p := range seq {
		tripped := det.InspectEvent(protocol.EventKindToolStart, p)
		want := i == 5
		if tripped != want {
			t.Fatalf("alternating call %d tripped = %v, want %v", i+1, tripped, want)
		}
	}

	// Disabled detector never trips.
	disabled := NewDoomLoopDetector(false)
	for range 8 {
		if disabled.InspectEvent(protocol.EventKindToolStart, callA) {
			t.Fatal("disabled detector tripped")
		}
	}
}

func toolEndPayload(t *testing.T, isErr bool, snakeCase bool) json.RawMessage {
	t.Helper()
	m := map[string]any{"callId": uuid.NewString(), "name": "bash"}
	if snakeCase {
		m["is_error"] = isErr
	} else {
		m["isError"] = isErr
	}
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestDoomLoopDetectorV2EditChurnAndErrorStreak(t *testing.T) {
	t.Parallel()
	// 1. Same-target edit churn: 6 consecutive write/edit calls on the same file with differing arguments trips on the 6th.
	det := NewDoomLoopDetector(true)
	editPayloads := []json.RawMessage{
		toolStartPayload(t, "edit_file", `{"file_path":"pkg/foo.go","old":"1","new":"2"}`),
		toolStartPayload(t, "Edit", `{"path":"./pkg/foo.go","old":"2","new":"3"}`),
		toolStartPayload(t, "replace_file_content", `{"target_file":"pkg/foo.go","replacement":"4"}`),
		toolStartPayload(t, "write_file", `{"path":"pkg/foo.go","content":"5"}`),
		toolStartPayload(t, "Write", `{"file_path":"pkg/foo.go","content":"6"}`),
		toolStartPayload(t, "edit_file", `{"target_file":"pkg/foo.go","old":"6","new":"7"}`),
	}
	for i, p := range editPayloads {
		tripped := det.InspectEvent(protocol.EventKindToolStart, p)
		want := i == 5
		if tripped != want {
			t.Fatalf("edit churn step %d tripped = %v, want %v", i+1, tripped, want)
		}
	}

	// Intervening non-edit tool resets same-target edit churn counter.
	det.ResetWindow()
	for i := range 5 {
		p := toolStartPayload(t, "edit_file", `{"file_path":"pkg/bar.go","v":`+string(rune('0'+i))+`}`)
		if det.InspectEvent(protocol.EventKindToolStart, p) {
			t.Fatalf("edit %d tripped prematurely", i+1)
		}
	}
	if det.InspectEvent(protocol.EventKindToolStart, toolStartPayload(t, "bash", `{"cmd":"go test ./..."}`)) {
		t.Fatal("intervening bash call tripped")
	}
	if det.InspectEvent(protocol.EventKindToolStart, toolStartPayload(t, "edit_file", `{"file_path":"pkg/bar.go","v":9}`)) {
		t.Fatal("edit after intervening progress tripped prematurely")
	}

	// 2. Consecutive tool error streak: 5 consecutive tool_end events with isError/is_error == true trips on 5th.
	det.ResetWindow()
	for i := range 4 {
		if det.InspectEvent(protocol.EventKindToolEnd, toolEndPayload(t, true, i%2 == 1)) {
			t.Fatalf("error %d tripped prematurely", i+1)
		}
	}
	// Successful tool_end resets error streak.
	if det.InspectEvent(protocol.EventKindToolEnd, toolEndPayload(t, false, false)) {
		t.Fatal("success tool_end tripped")
	}
	for i := range 5 {
		tripped := det.InspectEvent(protocol.EventKindToolEnd, toolEndPayload(t, true, i%2 == 0))
		want := i == 4
		if tripped != want {
			t.Fatalf("error streak step %d tripped = %v, want %v", i+1, tripped, want)
		}
	}

	// 3. RunGuardrails triggers 1-shot live Steer on first error-streak trip, then aborts with run_doom_loop on second!
	ctx := t.Context()
	sess := newFakeGuardrailSession(true)
	g := NewRunGuardrails(protocol.AgentExecutionConfig{DoomLoopProtection: true}, sess, sess)
	for i := range 5 {
		if g.OnEvent(ctx, protocol.EventKindToolEnd, toolEndPayload(t, true, true)) {
			t.Fatalf("first error streak call %d terminated prematurely", i+1)
		}
	}
	g.Wait()
	if sess.cancelled.Load() || len(sess.steeredMessages()) != 1 {
		t.Fatalf("expected 1-shot live steer on first error streak: cancelled=%v steers=%d", sess.cancelled.Load(), len(sess.steeredMessages()))
	}
	for i := range 5 {
		terminated := g.OnEvent(ctx, protocol.EventKindToolEnd, toolEndPayload(t, true, false))
		if terminated != (i == 4) {
			t.Fatalf("second error streak call %d terminated = %v, want %v", i+1, terminated, i == 4)
		}
	}
	if code, _ := g.Tripped(); code != FailureCodeRunDoomLoop || !sess.cancelled.Load() {
		t.Fatalf("expected run_doom_loop cancellation on second error streak, got code=%q cancelled=%v", code, sess.cancelled.Load())
	}
}

type fakeGuardrailSession struct {
	events    chan agent.Event
	usage     chan protocol.UsageSnapshot
	sessionID chan string
	ready     chan struct{}
	settled   chan struct{}
	done      chan struct{}

	steerable bool
	mu        sync.Mutex
	steers    []string
	cancelled atomic.Bool
}

func newFakeGuardrailSession(steerable bool) *fakeGuardrailSession {
	ready := make(chan struct{})
	close(ready)
	return &fakeGuardrailSession{
		events:    make(chan agent.Event, 32),
		usage:     make(chan protocol.UsageSnapshot, 16),
		sessionID: make(chan string, 4),
		ready:     ready,
		settled:   make(chan struct{}),
		done:      make(chan struct{}),
		steerable: steerable,
	}
}

func (s *fakeGuardrailSession) Events() <-chan agent.Event          { return s.events }
func (s *fakeGuardrailSession) Usage() <-chan protocol.UsageSnapshot { return s.usage }
func (s *fakeGuardrailSession) SessionID() <-chan string            { return s.sessionID }
func (s *fakeGuardrailSession) Ready() <-chan struct{}              { return s.ready }
func (s *fakeGuardrailSession) Settled() <-chan struct{}            { return s.settled }
func (s *fakeGuardrailSession) IsSteerable() bool                   { return s.steerable && !s.cancelled.Load() }

func (s *fakeGuardrailSession) Steer(_ context.Context, _, message string) (agent.SteerOutcome, error) {
	s.mu.Lock()
	s.steers = append(s.steers, message)
	s.mu.Unlock()
	return agent.SteerDelivered, nil
}

func (s *fakeGuardrailSession) Cancel() {
	if s.cancelled.CompareAndSwap(false, true) {
		s.finish()
	}
}

func (s *fakeGuardrailSession) finish() {
	s.mu.Lock()
	defer s.mu.Unlock()
	select {
	case <-s.done:
		return
	default:
		close(s.done)
		close(s.events)
		close(s.usage)
		close(s.sessionID)
		close(s.settled)
	}
}

func (s *fakeGuardrailSession) Wait() (agent.Result, error) {
	<-s.done
	if s.cancelled.Load() {
		return agent.Result{Outcome: "cancelled"}, nil
	}
	return agent.Result{Outcome: "completed", FinalText: "done"}, nil
}

func (s *fakeGuardrailSession) steeredMessages() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, len(s.steers))
	copy(out, s.steers)
	return out
}

func TestRunGuardrailsSteerOnceThenTerminateOnSecondDoomLoop(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	sess := newFakeGuardrailSession(true)
	g := NewRunGuardrails(protocol.AgentExecutionConfig{DoomLoopProtection: true}, sess, sess)

	payload := toolStartPayload(t, "bash", `{"cmd":"false"}`)
	// First 4 identical calls: should steer, reset window, and NOT cancel!
	for i := range 4 {
		terminated := g.OnEvent(ctx, protocol.EventKindToolStart, payload)
		if terminated {
			t.Fatalf("first loop call %d terminated session prematurely", i+1)
		}
	}
	g.Wait()
	if sess.cancelled.Load() {
		t.Fatal("session should not be cancelled on first steerable doom-loop")
	}
	steers := sess.steeredMessages()
	if len(steers) != 1 || !strings.Contains(steers[0], "repeated") {
		t.Fatalf("steers = %v, want 1 correction message", steers)
	}
	if code, _ := g.Tripped(); code != "" {
		t.Fatalf("tripped code after first steerable loop = %q, want empty", code)
	}

	// Second 4 identical calls: must terminate with run_doom_loop!
	for i := range 4 {
		terminated := g.OnEvent(ctx, protocol.EventKindToolStart, payload)
		want := i == 3
		if terminated != want {
			t.Fatalf("second loop call %d terminated = %v, want %v", i+1, terminated, want)
		}
	}
	if !sess.cancelled.Load() {
		t.Fatal("expected session.Cancel() on second doom-loop")
	}
	if code, _ := g.Tripped(); code != FailureCodeRunDoomLoop {
		t.Fatalf("tripped code = %q, want %q", code, FailureCodeRunDoomLoop)
	}
}

func TestRunGuardrailsNonSteerableTerminatesImmediately(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	sess := newFakeGuardrailSession(false)
	g := NewRunGuardrails(protocol.AgentExecutionConfig{DoomLoopProtection: true}, sess, nil)

	payload := toolStartPayload(t, "bash", `{"cmd":"false"}`)
	for i := range 4 {
		terminated := g.OnEvent(ctx, protocol.EventKindToolStart, payload)
		if terminated != (i == 3) {
			t.Fatalf("call %d terminated = %v", i+1, terminated)
		}
	}
	if !sess.cancelled.Load() {
		t.Fatal("expected immediate cancellation on non-steerable session")
	}
	if code, _ := g.Tripped(); code != FailureCodeRunDoomLoop {
		t.Fatalf("tripped code = %q, want %q", code, FailureCodeRunDoomLoop)
	}
}

type staticSessionAdapter struct {
	kind  string
	start func(context.Context, agent.RunOptions) (agent.Session, error)
}

func (a staticSessionAdapter) Kind() string { return a.kind }
func (a staticSessionAdapter) Probe(context.Context) (agent.ProbeInfo, error) {
	return agent.ProbeInfo{CLIKind: a.kind, Version: "1.0.0", Available: true, MidRunInput: true}, nil
}
func (a staticSessionAdapter) Start(ctx context.Context, opts agent.RunOptions) (agent.Session, error) {
	return a.start(ctx, opts)
}
func (a staticSessionAdapter) GenerateDraft(context.Context, agent.GenerateOptions) (protocol.GenerateAgentResponse, error) {
	return protocol.GenerateAgentResponse{}, nil
}
func (a staticSessionAdapter) ListModels(context.Context, agent.ListModelsOptions) (protocol.ListModelsResponse, error) {
	return protocol.ListModelsResponse{}, nil
}
func (a staticSessionAdapter) ProviderStatus(context.Context, agent.ProviderStatusOptions) (protocol.ProviderStatusResponse, error) {
	return protocol.ProviderStatusResponse{}, nil
}

func TestDaemonExecuteReportsBudgetAndDoomLoopFailureCodes(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		wantCode string
		drive    func(t *testing.T, sess *fakeGuardrailSession)
		agentCfg protocol.AgentExecutionConfig
	}{
		{
			name:     "budget exceeded",
			wantCode: FailureCodeRunBudgetExceeded,
			agentCfg: func() protocol.AgentExecutionConfig {
				limit := int64(100)
				return protocol.AgentExecutionConfig{ID: uuid.New(), Name: "BudgetBot", MaxRunTokens: &limit, DoomLoopProtection: true}
			}(),
			drive: func(_ *testing.T, sess *fakeGuardrailSession) {
				sess.usage <- protocol.UsageSnapshot{Provider: "test", Model: "m1", TotalTokens: 150, ObservationSeq: 1}
			},
		},
		{
			name:     "doom loop non-steerable",
			wantCode: FailureCodeRunDoomLoop,
			agentCfg: protocol.AgentExecutionConfig{ID: uuid.New(), Name: "LoopBot", DoomLoopProtection: true},
			drive: func(t *testing.T, sess *fakeGuardrailSession) {
				p := toolStartPayload(t, "bash", `{"cmd":"echo stuck"}`)
				for range 4 {
					sess.events <- agent.Event{Kind: protocol.EventKindToolStart, Payload: p, CreatedAt: time.Now()}
				}
			},
		},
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
				case strings.HasSuffix(r.URL.Path, "/usage"):
					w.WriteHeader(http.StatusNoContent)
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
				DataDir: dataDir, BrowseRoot: browseRoot, MaxConcurrency: 1,
				RunHeartbeatInterval: time.Second,
			}
			client, err := newClient(cfg, strings.Repeat("a", 64))
			if err != nil {
				t.Fatal(err)
			}
			engineKind := agent.EngineKinds()[0]
			d := &daemon{
				cfg:     cfg,
				client:  client,
				runtime: protocol.RegisteredRuntime{ID: runtimeID, WorkspaceID: wsID, MachineID: "m1", Generation: 1},
				skills:  SkillManager{DataDir: dataDir},
				locks:   &DirLocks{},
				active:  make(map[uuid.UUID]*activeRun),
				adapter: staticSessionAdapter{
					kind: engineKind,
					start: func(_ context.Context, _ agent.RunOptions) (agent.Session, error) {
						sess := newFakeGuardrailSession(false)
						go tc.drive(t, sess)
						return sess, nil
					},
				},
			}

			bundle := &protocol.RunExecutionBundle{
				Run: protocol.RunDescriptor{
					ID: runID, WorkspaceID: wsID, Scope: "issue", IssueID: issueID,
					AgentID: tc.agentCfg.ID, RuntimeID: runtimeID, Generation: 1, RunMode: "rpc", TriggerKind: "assign",
				},
				RunToken: testRunToken,
				Issue:    protocol.IssueSnapshot{ID: issueID, Identifier: "BAT-1", Title: "Test guardrail"},
				Agent:    tc.agentCfg,
			}
			d.execute(t.Context(), t.Context(), bundle, time.Now().Add(time.Minute), func(err error) {
				t.Errorf("unexpected fatal daemon error: %v", err)
			})

			fin := receive(t, finishedCh)
			if fin.Outcome != "failed" || fin.FailureKind != "permanent" || fin.FailureCode != tc.wantCode {
				t.Fatalf("FinishRunRequest = %+v, want failed / permanent / %q", fin, tc.wantCode)
			}
		})
	}
}
