package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"baton/server/pkg/agent"
	"baton/server/pkg/agent/pi"
	"baton/server/pkg/protocol"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
)

const testPAT = "bat_0123456789abcdef0123456789abcdef01234567"
const testRunToken = "bat_run_abcdef0123456789abcdef0123456789abcdef01"

func fakePi(t *testing.T, script string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "fake-pi")
	if err := os.WriteFile(path, []byte("#!/bin/sh\nset -eu\nif [ \"${1-}\" = --version ]; then printf '1.6.1\\n'; exit; fi\n"+script), 0700); err != nil {
		t.Fatal(err)
	}
	return path
}

func readRequest[T any](t *testing.T, r *http.Request) (in T) {
	t.Helper()
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		t.Error(err)
	}
	return in
}

func respond(t *testing.T, w http.ResponseWriter, data any) {
	t.Helper()
	if err := json.NewEncoder(w).Encode(data); err != nil {
		t.Error(err)
	}
}

func receive[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case value := <-ch:
		return value
	case <-time.After(8 * time.Second):
		t.Fatal("timed out waiting for daemon")
		var zero T
		return zero
	}
}

func TestDaemonRunLifecycle(t *testing.T) {
	for _, mode := range []string{"complete", "start rejected", "start mismatched", "workspace moved before launch", "events rejected", "usage rejected", "WS cancel", "HTTP cancel", "WS cancel while waiting", "HTTP cancel while waiting"} {
		t.Run(mode, func(t *testing.T) {
			waiting := strings.Contains(mode, "while waiting")
			httpCancel := strings.HasPrefix(mode, "HTTP")
			wsCancel := strings.HasPrefix(mode, "WS")
			runID, runtimeID, agentID, workspaceID := uuid.New(), uuid.New(), uuid.New(), uuid.New()
			holderID := uuid.New()
			work, err := canonicalPath(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			marker := filepath.Join(work, "pi-started")
			cfg := Config{PAT: testPAT, WorkspaceID: workspaceID.String(), DataDir: t.TempDir(),
				BrowseRoot: work, MachineName: "test", MaxConcurrency: 2,
				SkillScanDirs: []string{}, LocalUserConfigDir: t.TempDir(),
				PollInterval: time.Hour, WSHeartbeatInterval: 100 * time.Millisecond, RunHeartbeatInterval: 30 * time.Millisecond}
			writeTestFile(t, filepath.Join(cfg.DataDir, "sessions", agentID.String(), "resume.jsonl"), piSessionHeaderLine(t, "resume", work))
			body := `
/bin/cat > prompt.txt
test "${BATON_RUN_TOKEN-}" = "` + testRunToken + `"
test -z "${BATON_TOKEN-}"
test "${BATON_WORKSPACE_ID-}" = "` + workspaceID.String() + `"
printf '%s\n' "$@" > args.txt
printf '%s' "$BATON_RUN_ID" > pi-started
printf '%s\n' '{"type":"session","id":"fake-session"}'
`
			if mode == "complete" || strings.HasSuffix(mode, "rejected") && mode != "start rejected" {
				body += `printf '%s\n' '{"type":"message_end","message":{"role":"assistant","provider":"test","model":"test","stopReason":"stop","content":[{"type":"text","text":"` + testRunToken + `"}],"usage":{"input":2,"output":3,"totalTokens":5}}}' '{"type":"agent_settled"}'`
			} else {
				body += "\nexec /bin/sleep 30\n"
			}
			cfg.Binaries = map[string]string{"pi": fakePi(t, body)}
			t.Setenv("BATON_TOKEN", testPAT)

			finished := make(chan protocol.FinishRunRequest, 2)
			gate := make(chan struct{}, 1)
			var claims, starts, postCalls, reports, updates atomic.Int32
			acceptedBatch := make(chan []byte, 1)
			holderStarted := make(chan struct{}, 1)
			var acked atomic.Int64
			ackSeen := make(chan protocol.HeartbeatPayload, 8)
			var machineID atomic.Value
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "Bearer "+testPAT || r.Header.Get("X-Workspace-ID") != workspaceID.String() {
					t.Error("incorrect daemon authorization headers")
				}
				switch r.URL.Path {
				case "/api/daemon/register":
					in := readRequest[protocol.RegisterRequest](t, r)
					machineID.Store(in.MachineID)
					if in.BootID == uuid.Nil || len(in.DaemonSecret) != 64 || !slices.Equal(in.Runtimes, []protocol.RegisterRuntimeSpec{{CLIKind: "pi", CLIVersion: "1.6.1", MaxConcurrency: 2, Capabilities: protocol.RuntimeCapabilities{LocalWorktree: true, MidRunInput: true}}}) {
						t.Error("incorrect daemon registration")
					}
					respond(t, w, protocol.RegisterResponse{Runtimes: []protocol.RegisteredRuntime{{ID: runtimeID, Generation: 1}}})
				case "/api/daemon/ws":
					if httpCancel {
						w.WriteHeader(http.StatusServiceUnavailable)
						return
					}
					if r.Header.Get("Origin") != "" || r.URL.RawQuery != "generation=1&runtime_id="+runtimeID.String() {
						t.Error("incorrect WebSocket handshake")
					}
					conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
					if err != nil {
						t.Error(err)
						return
					}
					defer conn.Close()
					for {
						var message protocol.Envelope
						if err := conn.ReadJSON(&message); err != nil {
							return
						}
						var payload protocol.HeartbeatPayload
						if message.Type != protocol.TypeHeartbeat || json.Unmarshal(message.Payload, &payload) != nil ||
							payload.RuntimeID != runtimeID || payload.Generation != 1 {
							t.Error("invalid daemon WebSocket heartbeat")
							return
						}
						select {
						case ackSeen <- payload:
						default:
						}
						if conn.WriteJSON(frame(protocol.TypeHeartbeatAck, "", protocol.HeartbeatAckPayload{Online: true})) != nil {
							return
						}
						if wsCancel && slices.Contains(payload.ActiveRunIDs, runID) {
							ready := false
							if waiting {
								select {
								case <-gate:
									ready = true
								default:
								}
							} else {
								_, err := os.Stat(marker)
								ready = err == nil
							}
							if ready && conn.WriteJSON(frame(protocol.TypeCancelRun, "", protocol.CancelRunPayload{RunID: runID})) != nil {
								return
							}
						}
					}
				case "/api/daemon/runs/claim":
					in := readRequest[protocol.ClaimRequest](t, r)
					if in.RuntimeID != runtimeID || in.Generation != 1 {
						t.Error("incorrect claim fence")
					}
					n := claims.Add(1)
					id := runID
					if waiting && n == 1 {
						id = holderID
					} else if waiting && n == 2 {
						select {
						case <-holderStarted:
						case <-r.Context().Done():
							return
						}
					} else if (!waiting && n > 1) || (waiting && n > 2) {
						w.WriteHeader(http.StatusNoContent)
						return
					}
					respond(t, w, protocol.RunExecutionBundle{
						Run:      protocol.RunDescriptor{ID: id, AgentID: agentID, WorkspaceID: workspaceID, SessionID: "resume", RunMode: "json"},
						RunToken: testRunToken,
						Issue:    protocol.IssueSnapshot{Identifier: "TEST-2", Title: "A task", StatusKey: "in_progress", Priority: "high", Description: "task description"},
						Project: &protocol.ProjectSnapshot{Name: "Test project", Resources: []protocol.ProjectResourceSnapshot{
							{Kind: "local_directory", Path: work, MachineID: machineID.Load().(string)},
						}},
						Skills: []protocol.SkillBundle{{Name: "test-skill", Content: "Run skill"}},
					})
				default:
					id := runID
					if strings.Contains(r.URL.Path, holderID.String()) {
						id = holderID
					}
					switch r.URL.Path {
					case runRoute(id, "start"):
						in := readRequest[protocol.StartRunRequest](t, r)
						if in.RuntimeID != runtimeID || in.Generation != 1 {
							t.Error("incorrect start fence")
						}
						if in.ContextAck == nil || *in.ContextAck != (protocol.RunContextAck{
							WorkspaceStrategy: "local_in_place", StagedSkillCount: 1, SessionResumed: true,
						}) {
							t.Errorf("incorrect start context acknowledgement: %+v", in.ContextAck)
						}
						starts.Add(1)
						if waiting && id != holderID {
							t.Error("waiting run reached start")
						}
						if mode == "start rejected" {
							w.WriteHeader(http.StatusConflict)
							fmt.Fprint(w, `{"error":{"code":"run_not_startable"}}`)
							return
						}
						if mode == "start mismatched" {
							id = uuid.New()
						}
						if mode == "workspace moved before launch" {
							if err := os.Rename(work, work+"-moved"); err != nil {
								t.Error(err)
							}
							if err := os.Mkdir(work, 0700); err != nil {
								t.Error(err)
							}
						}
						respond(t, w, protocol.StartRunResponse{RunID: id, Status: "running"})
					case runRoute(id, "directory-wait"):
						in := readRequest[protocol.DirectoryWaitRequest](t, r)
						if !waiting || id != runID || !in.Waiting || in.BlockerRunID != holderID {
							t.Errorf("unexpected directory wait report: %+v", in)
						}
						w.WriteHeader(http.StatusNoContent)
					case runRoute(id, "heartbeat"):
						_ = readRequest[protocol.RunHeartbeatRequest](t, r)
						_, markerErr := os.Stat(marker)
						ready := id == runID && markerErr == nil
						if ready && waiting {
							select {
							case gate <- struct{}{}:
							default:
							}
						}
						respond(t, w, protocol.RunHeartbeatResponse{RunID: id, Status: "running", LeaseUntil: time.Now().Add(runLease), CancelRequested: ready && httpCancel})
					case runRoute(id, "events"):
						body, err := io.ReadAll(r.Body)
						if err != nil || bytes.Contains(body, []byte(testRunToken)) || bytes.Contains(body, []byte(testPAT)) {
							t.Error("event body failed to read or leaked a token")
						}
						var in protocol.EventsBatchRequest
						if err := json.Unmarshal(body, &in); err != nil || len(in.Events) == 0 {
							t.Error("invalid event batch", err)
							w.WriteHeader(400)
							return
						}
						if mode == "events rejected" {
							w.WriteHeader(http.StatusUnprocessableEntity)
							return
						}
						switch postCalls.Add(1) {
						case 1:
							acceptedBatch <- body
							w.WriteHeader(http.StatusServiceUnavailable)
							return
						case 2:
							if !bytes.Equal(<-acceptedBatch, body) {
								t.Error("event batch changed during retry")
							}
							respond(t, w, protocol.EventsBatchResponse{AckedSeq: 0})
							return
						}
						for _, event := range in.Events {
							if event.Seq != acked.Add(1) {
								t.Error("event sequence is not contiguous")
							}
						}
						respond(t, w, protocol.EventsBatchResponse{AckedSeq: acked.Load()})
					case runRoute(id, "usage"):
						in := readRequest[protocol.UsageReportRequest](t, r)
						if len(in.Usage) != 1 || in.Usage[0].TotalTokens != 5 {
							t.Errorf("incorrect usage: %+v", in.Usage)
						}
						reports.Add(1)
						if mode == "usage rejected" {
							w.WriteHeader(http.StatusUnprocessableEntity)
							return
						}
						w.WriteHeader(http.StatusNoContent)
					case runRoute(id, "session"):
						in := readRequest[protocol.SessionUpdateRequest](t, r)
						if r.Method != "PUT" || in.SessionID != "fake-session" {
							t.Error("incorrect session update")
						}
						updates.Add(1)
						if waiting && id == holderID {
							holderStarted <- struct{}{}
						}
						w.WriteHeader(http.StatusNoContent)
					case runRoute(id, "finish"):
						in := readRequest[protocol.FinishRunRequest](t, r)
						if mode == "complete" && (acked.Load() < 1 || reports.Load() < 1 || updates.Load() < 1 || in.SessionID != "fake-session") {
							t.Error("finish arrived before event, usage, and session delivery")
						}
						respond(t, w, protocol.FinishRunResponse{RunID: id, Status: in.Outcome})
						if id == runID {
							finished <- in
						}
					default:
						t.Errorf("unexpected request %s", r.URL)
						w.WriteHeader(500)
					}
				}
			}))
			defer server.Close()
			cfg.APIURL = server.URL
			ctx, cancel := context.WithCancel(t.Context())
			done := make(chan error, 1)
			defer cancel()
			go func() { done <- Run(ctx, cfg) }()
			in := receive(t, finished)
			cancel()
			if err := receive(t, done); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Join(cfg.DataDir, runActivityFile)); !os.IsNotExist(err) {
				t.Fatalf("a clean exit left the run activity file: %v", err)
			}
			want := "cancelled"
			if mode == "complete" {
				want = "completed"
				if postCalls.Load() < 3 {
					t.Fatal("did not retry transient errors and low acknowledgements")
				}
				for file, expected := range map[string][]string{
					"prompt.txt": {"TEST-2", "task description", "high", "in_progress", "Test project", "BATON_CLI"},
					"args.txt":   {"--session-id\nresume", "--session-dir", "--no-approve", "--skill"},
				} {
					data, err := os.ReadFile(filepath.Join(work, file))
					for _, text := range expected {
						if err != nil || !strings.Contains(string(data), text) {
							t.Errorf("%s missing %q: %v", file, text, err)
						}
					}
				}
			}
			if mode == "start mismatched" || mode == "events rejected" || mode == "usage rejected" {
				want = "failed"
				if in.FailureKind != "transient" {
					t.Fatalf("expected transient failure, got %+v", in)
				}
			}
			if mode == "workspace moved before launch" {
				want = "failed"
				if in.FailureKind != "permanent" || !strings.Contains(in.FailureMessage, "workspace directory changed") {
					t.Fatalf("expected permanent workspace identity failure, got %+v", in)
				}
				if _, err := os.Stat(filepath.Join(work+"-moved", "pi-started")); !os.IsNotExist(err) {
					t.Fatalf("Pi started in the moved checkout: %v", err)
				}
			}
			if in.Outcome != want || starts.Load() != 1 {
				t.Fatalf("outcome %s with %d starts, want %s with one start", in.Outcome, starts.Load(), want)
			}
			if mode == "start rejected" || mode == "start mismatched" || mode == "workspace moved before launch" {
				if _, err := os.Stat(marker); !os.IsNotExist(err) {
					t.Fatal("Pi ran after start was rejected")
				}
			}
			if wsCancel {
				_ = receive(t, ackSeen)
			}
			id, err := loadIdentity(cfg.DataDir)
			if err != nil || id.LastGeneration == nil || *id.LastGeneration != 1 {
				t.Fatalf("generation was not persisted: %v", err)
			}
			if _, err := os.Stat(filepath.Join(work, skillBase)); !os.IsNotExist(err) {
				t.Fatalf("daemon left skills behind: %v", err)
			}
		})
	}
}

func TestRegisterRecoversStaleGenerationAndRedactsErrors(t *testing.T) {
	t.Parallel()
	var firstBoot uuid.UUID
	var registrations int
	data := t.TempDir()
	id, err := loadIdentity(data)
	if err != nil {
		t.Fatal(err)
	}
	last := int64(3)
	id.LastGeneration = &last
	runtimeID := uuid.New()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/daemon/register":
			in := readRequest[protocol.RegisterRequest](t, r)
			registrations++
			if registrations == 1 {
				firstBoot = in.BootID
				if in.ExpectedGeneration == nil || *in.ExpectedGeneration != 3 {
					t.Error("did not use saved generation")
				}
				w.WriteHeader(409)
				fmt.Fprint(w, `{"error":{"code":"stale_generation"}}`)
				return
			}
			if in.ExpectedGeneration == nil || *in.ExpectedGeneration != 4 || in.BootID != firstBoot {
				t.Error("registration retry did not reuse the boot and refresh generation")
			}
			respond(t, w, protocol.RegisterResponse{Runtimes: []protocol.RegisteredRuntime{{ID: runtimeID, Generation: 5}}})
		case "/api/runtimes":
			respond(t, w, protocol.RegisterResponse{Runtimes: []protocol.RegisteredRuntime{{ID: runtimeID, MachineID: id.MachineID, Generation: 4}}})
		default:
			w.WriteHeader(403)
			respond(t, w, map[string]any{"error": map[string]string{"message": testPAT + " " + testRunToken + " " + id.DaemonSecret}})
		}
	}))
	defer server.Close()
	cfg := Config{APIURL: server.URL, PAT: testPAT, WorkspaceID: uuid.NewString(), DataDir: data, MaxConcurrency: 1}
	client, err := newClient(cfg, id.DaemonSecret)
	if err != nil {
		t.Fatal(err)
	}
	runtimes, err := registerAll(t.Context(), client, cfg, id, []agent.ProbeInfo{{CLIKind: "pi", Version: "1.6.1"}})
	if err != nil || len(runtimes) != 1 || runtimes[0].ID != runtimeID || runtimes[0].Generation != 5 {
		t.Fatalf("registration failed: %+v %v", runtimes, err)
	}
	rt := runtimes[0]
	_, err = client.Claim(t.Context(), rt.ID, rt.Generation)
	if err == nil || strings.Count(err.Error(), "[REDACTED]") != 3 {
		t.Fatal("daemon client did not redact credentials from the server error")
	}
}

func TestClaimUsesLongerTimeoutAndDecodesLargeSkillBundle(t *testing.T) {
	t.Parallel()
	runID := uuid.New()
	skill := protocol.SkillBundle{Name: "large", Content: "body"}
	content := strings.Repeat("a", 1<<20)
	for i := range 8 {
		skill.Files = append(skill.Files, protocol.SkillFileBundle{RelPath: fmt.Sprint(i), Content: content})
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respond(t, w, protocol.RunExecutionBundle{
			Run: protocol.RunDescriptor{ID: runID}, Skills: []protocol.SkillBundle{skill, skill, skill, skill},
		})
	}))
	defer server.Close()
	client, err := newClient(Config{APIURL: server.URL}, "")
	if err != nil {
		t.Fatal(err)
	}
	if client.claimHTTP.Timeout != 60*time.Second || client.http.Timeout != 10*time.Second {
		t.Fatal("expected separate claim and control HTTP timeouts")
	}
	out, err := client.Claim(t.Context(), uuid.New(), 1)
	if err != nil || out.Run.ID != runID || len(out.Skills) != 4 ||
		out.Skills[3].Files[7].Content != content {
		t.Fatalf("large claim was not decoded: %v", err)
	}
}

func TestSendEventsPreservesLargeEventAndSequence(t *testing.T) {
	t.Parallel()
	var items []protocol.RunEventItem
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
		if err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			return
		}
		var in protocol.EventsBatchRequest
		if err := json.Unmarshal(body, &in); err != nil || len(in.Events) == 0 {
			t.Error("invalid event batch", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		items = append(items, in.Events...)
		respond(t, w, protocol.EventsBatchResponse{AckedSeq: in.Events[len(in.Events)-1].Seq})
	}))
	defer server.Close()
	client, err := newClient(Config{APIURL: server.URL}, "")
	if err != nil {
		t.Fatal(err)
	}
	d := daemon{client: client}
	events := make(chan agent.Event, 3)
	for _, length := range []int{600 << 10, 960 << 10, 10} {
		events <- agent.Event{Kind: "message", Payload: json.RawMessage(`{"type":"block","text":"` + strings.Repeat("a", length) + `"}`)}
	}
	close(events)
	if err := d.sendEvents(t.Context(), uuid.New(), events); err != nil {
		t.Fatal(err)
	}
	server.Close()
	if len(items) != 3 || items[0].Seq != 1 || items[0].Kind != "message" || len(items[0].Payload) < 600<<10 ||
		items[1].Seq != 2 || items[1].Kind != "error" || !bytes.Contains(items[1].Payload, []byte("event_too_large")) ||
		items[2].Seq != 3 || items[2].Kind != "message" {
		t.Fatal("event delivery changed payloads that fit or lost sequence continuity")
	}
}

func TestSendEventsRedactsValuesAndPreservesProtocol(t *testing.T) {
	t.Parallel()
	items := make(chan []protocol.RunEventItem, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		in := readRequest[protocol.EventsBatchRequest](t, r)
		items <- in.Events
		respond(t, w, protocol.EventsBatchResponse{AckedSeq: in.Events[len(in.Events)-1].Seq})
	}))
	defer server.Close()
	client, err := newClient(Config{APIURL: server.URL}, "")
	if err != nil {
		t.Fatal(err)
	}
	d := daemon{client: client}
	bundle := &protocol.RunExecutionBundle{Agent: protocol.AgentExecutionConfig{
		EnvVars: map[string]string{"LOG_FORMAT": "text", "SECRET": "escaped\"secret", "ACTOR": "assistant"},
	}}
	// Secrets spelling "text" and "assistant" must not break canonical
	// payloads; an opaque payload has every key and string value redacted.
	events := make(chan agent.Event, 5)
	events <- agent.Event{Kind: "message", Payload: json.RawMessage(`{"type":"delta","delta":"partial text escaped\"secret"}`)}
	events <- agent.Event{Kind: "message", Payload: json.RawMessage(`{"type":"turn_end","texts":["unfinished text"],"thinkings":[]}`)}
	events <- agent.Event{Kind: "tool_start", Payload: json.RawMessage(`{"callId":"c1","name":"Bash","args":{"text":"assistant"}}`)}
	events <- agent.Event{Kind: "other", Payload: json.RawMessage(`{"type":"text","role":"assistant"}`)}
	events <- agent.Event{Kind: "message", Payload: json.RawMessage(`{not json`)}
	close(events)
	if err := d.sendEventsWithRedactor(t.Context(), uuid.New(), events, buildRunRedactor(client, bundle)); err != nil {
		t.Fatal(err)
	}
	got := receive(t, items)
	want := []string{
		`{"type":"delta","delta":"partial [REDACTED] [REDACTED]"}`,
		`{"type":"turn_end","texts":["unfinished [REDACTED]"],"thinkings":[]}`,
		`{"callId":"c1","name":"Bash","args":{"[REDACTED]":"[REDACTED]"}}`,
		`{"role":"[REDACTED]","type":"[REDACTED]"}`,
		`{"code":"invalid_event","message":"Agent event payload was omitted"}`,
	}
	if len(got) != len(want) {
		t.Fatalf("got %d events, want %d", len(got), len(want))
	}
	for i, item := range got {
		if string(item.Payload) != want[i] {
			t.Errorf("event %d = %s, want %s", i, item.Payload, want[i])
		}
	}
}

func newRunTestDaemon(t *testing.T, script string, runID uuid.UUID, handle func(string, http.ResponseWriter, *http.Request)) *daemon {
	t.Helper()
	return newRunTestDaemonWithStarts(t, script, runID, handle, nil)
}

// newRunTestDaemonWithStarts also reports every decoded StartRun request on starts.
func newRunTestDaemonWithStarts(t *testing.T, script string, runID uuid.UUID, handle func(string, http.ResponseWriter, *http.Request), starts chan<- protocol.StartRunRequest) *daemon {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, action := filepath.Split(r.URL.Path)
		switch action {
		case "start":
			if starts != nil {
				starts <- readRequest[protocol.StartRunRequest](t, r)
			}
			respond(t, w, protocol.StartRunResponse{RunID: runID, Status: "running"})
		default:
			handle(action, w, r)
		}
	}))
	t.Cleanup(server.Close)
	cfg := Config{APIURL: server.URL, PAT: testPAT, DataDir: t.TempDir(), Log: io.Discard, RunHeartbeatInterval: 20 * time.Millisecond}
	client, err := newClient(cfg, "")
	if err != nil {
		t.Fatal(err)
	}
	return &daemon{cfg: cfg, client: client, runtime: protocol.RegisteredRuntime{ID: uuid.New(), MachineID: "here", Generation: 1},
		adapter: pi.Adapter{BinaryPath: fakePi(t, script), LocalUserConfigDir: t.TempDir()},
		skills:  SkillManager{DataDir: cfg.DataDir}}
}

func TestRunCancelsLocallyWhenHeartbeatLeaseExpires(t *testing.T) {
	t.Parallel()
	for _, waiting := range []bool{false, true} {
		t.Run(fmt.Sprint("waiting=", waiting), func(t *testing.T) {
			work, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			marker := filepath.Join(work, "started")
			runID := uuid.New()
			var heartbeats atomic.Int32
			d := newRunTestDaemon(t, "touch started\nexec /bin/sleep 30", runID, func(action string, w http.ResponseWriter, r *http.Request) {
				if action == "directory-wait" && waiting {
					w.WriteHeader(http.StatusNoContent)
					return
				}
				if action != "heartbeat" {
					t.Errorf("unexpected %s after lease loss", action)
					w.WriteHeader(500)
					return
				}
				_ = readRequest[protocol.RunHeartbeatRequest](t, r)
				switch heartbeats.Add(1) {
				case 1:
					// Exercise expiry while the process is running regardless of launch speed.
					for !waiting {
						if _, err := os.Stat(marker); err == nil {
							break
						}
						if !waitContext(r.Context(), 10*time.Millisecond) {
							return
						}
					}
					respond(t, w, protocol.RunHeartbeatResponse{RunID: runID, Status: "claimed", LeaseUntil: time.Now().Add(450 * time.Millisecond)})
				case 2:
					respond(t, w, protocol.RunHeartbeatResponse{RunID: uuid.New(), Status: "running", LeaseUntil: time.Now().Add(3 * time.Minute)})
				case 3:
					w.WriteHeader(http.StatusServiceUnavailable)
				default:
					<-r.Context().Done()
				}
			})
			d.cfg.BrowseRoot = work
			bundle := &protocol.RunExecutionBundle{Run: protocol.RunDescriptor{ID: runID, RunMode: "json"},
				Project: &protocol.ProjectSnapshot{Resources: []protocol.ProjectResourceSnapshot{
					{Kind: "local_directory", Path: work, MachineID: d.runtime.MachineID},
				}}}
			if waiting {
				release, err := d.dirLocks().Acquire(t.Context(), work)
				if err != nil {
					t.Fatal(err)
				}
				defer release()
			}
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			begin := time.Now()
			d.execute(ctx, ctx, bundle, begin.Add(runLease), func(err error) { t.Error(err) })
			if ctx.Err() != nil || time.Since(begin) > 2*time.Second || heartbeats.Load() < 3 {
				t.Fatal("run outlived its last valid lease")
			}
			_, err = os.Stat(marker)
			if waiting && !os.IsNotExist(err) || !waiting && err != nil {
				t.Fatalf("unexpected Pi launch state: %v", err)
			}
		})
	}
}

func TestRunDeliveryFencesAndSessionValidation(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		action, code string
		status       int
	}{
		{"usage", "stale_generation", http.StatusConflict},
		{"session", "forbidden", http.StatusForbidden},
		{"events", "run_not_active", http.StatusConflict},
		{"session", "validation_failed", http.StatusUnprocessableEntity},
		{"", "", 0},
	} {
		t.Run(fmt.Sprint(tc.action, "-", tc.status), func(t *testing.T) {
			runID := uuid.New()
			script := `/bin/cat >/dev/null
printf '%s\n' '{"type":"session","id":"` + strings.Repeat("x", 257) + `"}' '{"type":"session","id":"bad\u0001id"}' '{"type":"session","id":"accepted"}'
printf '%s\n' '{"type":"message_end","message":{"role":"assistant","provider":"test","model":"test","stopReason":"stop","content":[{"type":"text","text":"done"}],"usage":{"input":2,"output":3,"totalTokens":5}}}' '{"type":"agent_settled"}'
`
			finished := make(chan protocol.FinishRunRequest, 1)
			var updates atomic.Int32
			d := newRunTestDaemon(t, script, runID, func(action string, w http.ResponseWriter, r *http.Request) {
				if action == "session" {
					updates.Add(1)
					if in := readRequest[protocol.SessionUpdateRequest](t, r); in.SessionID != "accepted" {
						t.Errorf("attempted to post invalid session ID %q", in.SessionID)
					}
				}
				if action == tc.action {
					w.WriteHeader(tc.status)
					respond(t, w, map[string]any{"error": map[string]string{"code": tc.code}})
					return
				}
				switch action {
				case "heartbeat":
					respond(t, w, protocol.RunHeartbeatResponse{RunID: runID, Status: "running", LeaseUntil: time.Now().Add(runLease)})
				case "events":
					in := readRequest[protocol.EventsBatchRequest](t, r)
					respond(t, w, protocol.EventsBatchResponse{AckedSeq: in.Events[len(in.Events)-1].Seq})
				case "usage", "session":
					w.WriteHeader(http.StatusNoContent)
				case "finish":
					in := readRequest[protocol.FinishRunRequest](t, r)
					respond(t, w, protocol.FinishRunResponse{RunID: runID, Status: in.Outcome})
					finished <- in
				}
			})
			fenced := make(chan error, 3)
			d.execute(t.Context(), t.Context(), &protocol.RunExecutionBundle{Run: protocol.RunDescriptor{ID: runID, RunMode: "json"}},
				time.Now().Add(runLease), func(err error) { fenced <- err })
			switch tc.status {
			case http.StatusConflict, http.StatusForbidden:
				wantFence := tc.action != "events"
				if len(finished) != 0 || (len(fenced) == 1) != wantFence {
					t.Fatalf("server refusal did not stop delivery and finish: fences=%d finishes=%d", len(fenced), len(finished))
				}
			default:
				wantSession, wantOutcome := "accepted", "completed"
				if tc.status != 0 {
					wantSession, wantOutcome = "", "failed"
				}
				in := receive(t, finished)
				if updates.Load() != 1 || in.SessionID != wantSession || in.Outcome != wantOutcome || len(fenced) != 0 {
					t.Fatalf("unexpected finish after session delivery: %+v with %d updates", in, updates.Load())
				}
			}
		})
	}
}

func TestRunUsesLocalWorktreeWithDirtyCheckout(t *testing.T) {
	t.Parallel()
	source, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	runID := uuid.New()
	finished := make(chan protocol.FinishRunRequest, 1)
	starts := make(chan protocol.StartRunRequest, 4)
	d := newRunTestDaemonWithStarts(t, `
/bin/cat >/dev/null
/bin/cat tracked.txt > pi-saw.txt
printf scratch > "$BATON_ATTACHMENT_DIR/tracked.txt"
printf '%s\n' '{"type":"message_end","message":{"role":"assistant","stopReason":"stop","content":[{"type":"text","text":"done"}]}}' '{"type":"agent_settled"}'
`, runID, func(action string, w http.ResponseWriter, r *http.Request) {
		switch action {
		case "heartbeat":
			respond(t, w, protocol.RunHeartbeatResponse{RunID: runID, Status: "running", LeaseUntil: time.Now().Add(runLease)})
		case "events":
			in := readRequest[protocol.EventsBatchRequest](t, r)
			respond(t, w, protocol.EventsBatchResponse{AckedSeq: in.Events[len(in.Events)-1].Seq})
		case "diff":
			in := readRequest[protocol.UploadRunDiffRequest](t, r)
			respond(t, w, protocol.UploadRunDiffResponse{
				RunID:          runID,
				FileCount:      len(in.Files),
				TotalAdditions: in.TotalAdditions,
				TotalDeletions: in.TotalDeletions,
				Truncated:      in.Truncated,
				SecretRedacted: in.SecretRedacted,
			})
		case "finish":
			in := readRequest[protocol.FinishRunRequest](t, r)
			respond(t, w, protocol.FinishRunResponse{RunID: runID, Status: in.Outcome})
			finished <- in
		default:
			t.Errorf("unexpected request %s", action)
			w.WriteHeader(400)
		}
	}, starts)
	d.cfg.BrowseRoot = source
	tracked := filepath.Join(source, "tracked.txt")
	writeTestFile(t, tracked, "committed")
	for _, args := range [][]string{
		{"init", "-b", "main"},
		{"add", "--", "tracked.txt"},
		{"-c", "user.name=Test", "-c", "user.email=test@example.test", "commit", "-m", "first"},
	} {
		if _, err := workspaceGit(WorkspaceConfig{}).Output(t.Context(), "", append([]string{"-C", source}, args...)...); err != nil {
			t.Fatal(err)
		}
	}
	writeTestFile(t, tracked, "dirty original")
	bundle := &protocol.RunExecutionBundle{
		Run:   protocol.RunDescriptor{ID: runID, WorkspaceID: uuid.New(), IssueID: uuid.New(), AgentID: uuid.New(), RunMode: "json"},
		Issue: protocol.IssueSnapshot{ID: uuid.New(), Identifier: "BAT-7"},
		Agent: protocol.AgentExecutionConfig{Name: "Builder"},
		Project: &protocol.ProjectSnapshot{ID: uuid.New(), Resources: []protocol.ProjectResourceSnapshot{
			{Kind: "local_directory", Mode: "worktree", Path: source, MachineID: d.runtime.MachineID},
		}},
	}
	d.execute(t.Context(), t.Context(), bundle, time.Now().Add(runLease), func(err error) { t.Error(err) })
	in := receive(t, finished)
	if in.Outcome != "completed" {
		t.Fatalf("worktree run failed: %+v", in)
	}
	if in.BranchName != "baton/builder/bat-7" {
		t.Fatalf("branch_name = %q, want baton/builder/bat-7", in.BranchName)
	}
	start := receive(t, starts)
	if start.ContextAck == nil || *start.ContextAck != (protocol.RunContextAck{
		WorkspaceStrategy: "local_worktree", WorktreeBranch: "baton/builder/bat-7", StagedSkillCount: 0, SessionResumed: false,
	}) {
		t.Fatalf("worktree start context acknowledgement = %+v", start.ContextAck)
	}
	if got, err := os.ReadFile(tracked); err != nil || string(got) != "dirty original" {
		t.Fatalf("original tracked.txt = %q: %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(source, "pi-saw.txt")); !os.IsNotExist(err) {
		t.Fatal("Pi wrote into the original checkout")
	}
	dirs, err := filepath.Glob(filepath.Join(d.cfg.DataDir, "sessions", bundle.Run.AgentID.String(), ".attachments-*"))
	if err != nil || len(dirs) != 0 {
		t.Fatalf("attachment scratch directories after run: %v (%v)", dirs, err)
	}
	delivered, err := workspaceGit(WorkspaceConfig{}).Output(t.Context(), "", "-C", source, "show", in.BranchName+":pi-saw.txt")
	if err != nil || delivered != "dirty original" {
		t.Fatalf("delivered pi-saw.txt on %s = %q, err=%v", in.BranchName, delivered, err)
	}
}

func TestRunShutdownSkipsFinishWithPendingEvents(t *testing.T) {
	t.Parallel()
	runID := uuid.New()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	d := newRunTestDaemon(t, `
/bin/cat >/dev/null
printf '%s\n' '{"type":"message_end","message":{"role":"assistant","stopReason":"stop","content":[{"type":"text","text":"done"}]}}' '{"type":"agent_settled"}'
`, runID, func(action string, w http.ResponseWriter, r *http.Request) {
		switch action {
		case "heartbeat":
			respond(t, w, protocol.RunHeartbeatResponse{RunID: runID, Status: "running", LeaseUntil: time.Now().Add(runLease)})
		case "events":
			_ = readRequest[protocol.EventsBatchRequest](t, r)
			cancel()
			w.WriteHeader(http.StatusServiceUnavailable)
		default:
			t.Errorf("unexpected %s during daemon shutdown", action)
			w.WriteHeader(400)
		}
	})
	d.execute(ctx, ctx, &protocol.RunExecutionBundle{Run: protocol.RunDescriptor{ID: runID, RunMode: "json"}},
		time.Now().Add(runLease), func(err error) { t.Error(err) })
	if ctx.Err() == nil {
		t.Fatal("did not exercise shutdown during event delivery")
	}
}
