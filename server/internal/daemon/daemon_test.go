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
	for _, mode := range []string{"complete", "start rejected", "WS cancel", "HTTP cancel", "WS cancel while waiting", "HTTP cancel while waiting"} {
		t.Run(mode, func(t *testing.T) {
			waiting := strings.Contains(mode, "while waiting")
			httpCancel := strings.HasPrefix(mode, "HTTP")
			wsCancel := strings.HasPrefix(mode, "WS")
			runID, runtimeID, agentID, workspaceID := uuid.New(), uuid.New(), uuid.New(), uuid.New()
			holderID := uuid.New()
			work := t.TempDir()
			marker := filepath.Join(work, "pi-started")
			cfg := Config{PAT: testPAT, WorkspaceID: workspaceID.String(), DataDir: t.TempDir(),
				BrowseRoot: work, MachineName: "test", MaxConcurrency: 2,
				SkillScanDirs: []string{}, LocalUserConfigDir: t.TempDir(),
				PollInterval: time.Hour, WSHeartbeatInterval: 100 * time.Millisecond, RunHeartbeatInterval: 30 * time.Millisecond}
			body := `
/bin/cat > prompt.txt
test "${BATON_RUN_TOKEN-}" = "` + testRunToken + `"
test -z "${BATON_TOKEN-}"
test "${BATON_WORKSPACE_ID-}" = "` + workspaceID.String() + `"
printf '%s\n' "$@" > args.txt
printf '%s' "$BATON_RUN_ID" > pi-started
printf '%s\n' '{"type":"session","id":"fake-session"}'
`
			if mode == "complete" {
				body += `printf '%s\n' '{"type":"message_end","message":{"role":"assistant","provider":"test","model":"test","stopReason":"stop","content":[{"type":"text","text":"` + testRunToken + `"}],"usage":{"input":2,"output":3,"totalTokens":5}}}' '{"type":"agent_settled"}'`
			} else {
				body += "\nexec /bin/sleep 30\n"
			}
			cfg.PiBinary = fakePi(t, body)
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
					if in.BootID == uuid.Nil || len(in.DaemonSecret) != 64 || !slices.Equal(in.Runtimes, []protocol.RegisterRuntimeSpec{{CLIKind: "pi", CLIVersion: "1.6.1", MaxConcurrency: 2}}) {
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
						Run:      protocol.RunDescriptor{ID: id, AgentID: agentID, WorkspaceID: workspaceID, SessionID: "resume"},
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
						starts.Add(1)
						if waiting && id != holderID {
							t.Error("waiting run reached start")
						}
						if mode == "start rejected" {
							w.WriteHeader(http.StatusConflict)
							fmt.Fprint(w, `{"error":{"code":"run_not_startable"}}`)
							return
						}
						respond(t, w, protocol.StartRunResponse{RunID: id, Status: "running"})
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
						respond(t, w, protocol.RunHeartbeatResponse{RunID: id, CancelRequested: ready && httpCancel})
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
			want := "cancelled"
			if mode == "complete" {
				want = "completed"
				if postCalls.Load() < 3 {
					t.Fatal("did not retry transient errors and low acknowledgements")
				}
				for file, expected := range map[string][]string{
					"prompt.txt": {"TEST-2", "task description", "high", "in_progress", "Test project", "baton_*"},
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
			if in.Outcome != want || starts.Load() != 1 {
				t.Fatalf("outcome %s with %d starts, want %s with one start", in.Outcome, starts.Load(), want)
			}
			if mode == "start rejected" {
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
	rt, err := register(t.Context(), client, cfg, id, agent.ProbeInfo{CLIKind: "pi", Version: "1.6.1"})
	if err != nil || rt.ID != runtimeID || rt.Generation != 5 {
		t.Fatalf("registration failed: %+v %v", rt, err)
	}
	_, err = client.Claim(t.Context(), rt.ID, rt.Generation)
	if err == nil || strings.Count(err.Error(), "[REDACTED]") != 3 {
		t.Fatal("daemon client did not redact credentials from the server error")
	}
}
