//go:build unix

package daemon

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"baton/server/pkg/agent"
	"baton/server/pkg/protocol"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
)

// steerClaudeScript is a stand-in for the Claude Code CLI in stream-json input mode. It records
// every stdin line, replays the prompt, handles one input as the scenario says, and ends the
// turn once the test creates the finish file.
const steerClaudeScript = `
if [ "${1-}" = --version ]; then printf '2.1.332 (Claude Code)\n'; exit; fi
if [ "${1-} ${2-}" = "auth status" ]; then printf '%s\n' '{"loggedIn":true,"authMethod":"claude.ai"}'; exit; fi
next() { IFS= read -r line || return 1; printf '%s\n' "$line" >> "$REC/stdin.txt"; }
field() { printf '%s' "$line" | sed -n 's/.*"'"$1"'":"\([^"]*\)".*/\1/p'; }
replay() { printf '{"type":"user","uuid":"%s","isReplay":true,"session_id":"steer-sess","message":{"role":"user","content":[{"type":"text","text":"replayed"}]}}\n' "$1"; }
next
printf '%s\n' '{"type":"system","subtype":"init","session_id":"steer-sess","model":"claude-test"}'
replay "$(field uuid)"
next
case "$SCENARIO" in
replay) replay "$(field uuid)" ;;
withdraw)
  next
  printf '{"type":"control_response","response":{"subtype":"success","request_id":"%s","response":{"cancelled":true}}}\n' "$(field request_id)"
  ;;
esac
while [ ! -e "$REC/finish" ]; do sleep 0.05; done
printf '%s\n' '{"type":"result","subtype":"success","is_error":false,"result":"claude finished","session_id":"steer-sess","total_cost_usd":0.1,"usage":{"input_tokens":3,"output_tokens":4}}'
while next; do :; done
`

type steerHarness struct {
	t                *testing.T
	runID, runtimeID uuid.UUID
	inputID          uuid.UUID
	record           string
	registered       chan protocol.RegisterRequest
	steerable        chan struct{}
	steerableOnce    sync.Once
	connected        chan struct{}
	frames           chan protocol.Envelope
	drop             chan struct{}
	redeliver        atomic.Bool
	heartbeats       atomic.Int32
	acks             chan protocol.AckRunInputRequest
	ackCount         atomic.Int32
	failFirstAck     bool
	finished         chan protocol.FinishRunRequest
	done             chan error
}

func startSteerHarness(t *testing.T, scenario string, failFirstAck bool) *steerHarness {
	t.Helper()
	record := t.TempDir()
	script := fmt.Sprintf("export REC=%q SCENARIO=%q\n", record, scenario) + steerClaudeScript
	return startSteerHarnessWith(t, record, script, nil, failFirstAck)
}

// startSteerHarnessWith runs one daemon with script as its Claude Code CLI and hands it a single issue run.
func startSteerHarnessWith(t *testing.T, record, script string, inputs []protocol.RunInputSnapshot, failFirstAck bool) *steerHarness {
	t.Helper()
	h := &steerHarness{
		t: t, runID: uuid.New(), runtimeID: uuid.New(), inputID: uuid.New(), record: record,
		registered: make(chan protocol.RegisterRequest, 1), steerable: make(chan struct{}),
		connected: make(chan struct{}, 8), frames: make(chan protocol.Envelope, 8), drop: make(chan struct{}, 1),
		acks: make(chan protocol.AckRunInputRequest, 16), failFirstAck: failFirstAck,
		finished: make(chan protocol.FinishRunRequest, 1), done: make(chan error, 1),
	}
	workspaceID := uuid.New()
	var claims atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/daemon/register":
			select {
			case h.registered <- readRequest[protocol.RegisterRequest](t, r):
			default:
			}
			respond(t, w, protocol.RegisterResponse{Runtimes: []protocol.RegisteredRuntime{{ID: h.runtimeID, CLIKind: "claude", Generation: 1}}})
		case "/api/daemon/ws":
			h.serveSocket(w, r)
		case "/api/daemon/runs/claim":
			if claims.Add(1) > 1 {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			respond(t, w, protocol.RunExecutionBundle{
				Run:      protocol.RunDescriptor{ID: h.runID, AgentID: uuid.New(), WorkspaceID: workspaceID, IssueID: uuid.New()},
				RunToken: testRunToken,
				Issue:    protocol.IssueSnapshot{Identifier: "STEER-1", Title: "Steer Claude", StatusKey: "in_progress", Priority: "high"},
				Inputs:   inputs,
			})
		case runRoute(h.runID, "start"):
			in := readRequest[protocol.StartRunRequest](t, r)
			if in.Steerable {
				h.steerableOnce.Do(func() { close(h.steerable) })
			}
			respond(t, w, protocol.StartRunResponse{RunID: h.runID, Status: "running", Steerable: in.Steerable})
		case runRoute(h.runID, "heartbeat"):
			_ = readRequest[protocol.RunHeartbeatRequest](t, r)
			out := protocol.RunHeartbeatResponse{RunID: h.runID, Status: "running", LeaseUntil: time.Now().Add(runLease)}
			if h.redeliver.Load() {
				out.PendingInputs = []protocol.PendingRunInput{{ID: h.inputID, Text: "redelivered input"}}
			}
			h.heartbeats.Add(1)
			respond(t, w, out)
		case runRoute(h.runID, "inputs/"+h.inputID.String()+"/ack"):
			in := readRequest[protocol.AckRunInputRequest](t, r)
			h.acks <- in
			if h.ackCount.Add(1) == 1 && h.failFirstAck {
				// The server applied the acknowledgement but its response was lost.
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			respond(t, w, protocol.AckRunInputResponse{InputID: h.inputID, Status: in.Status})
		case runRoute(h.runID, "events"):
			in := readRequest[protocol.EventsBatchRequest](t, r)
			respond(t, w, protocol.EventsBatchResponse{AckedSeq: in.Events[len(in.Events)-1].Seq})
		case runRoute(h.runID, "usage"), runRoute(h.runID, "session"):
			w.WriteHeader(http.StatusNoContent)
		case runRoute(h.runID, "finish"):
			in := readRequest[protocol.FinishRunRequest](t, r)
			respond(t, w, protocol.FinishRunResponse{RunID: h.runID, Status: in.Outcome})
			h.finished <- in
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)

	cfg := Config{
		APIURL: server.URL, PAT: testPAT, WorkspaceID: workspaceID.String(), DataDir: t.TempDir(), BrowseRoot: t.TempDir(),
		MachineName: "steer-test", MaxConcurrency: 1, SkillScanDirs: []string{}, LocalUserConfigDir: t.TempDir(),
		CLIs: []string{"claude"}, Binaries: map[string]string{"claude": fakeCLI(t, "claude", script)},
		PollInterval: time.Hour, WSHeartbeatInterval: 80 * time.Millisecond, RunHeartbeatInterval: 30 * time.Millisecond,
	}
	ctx, cancel := context.WithCancel(t.Context())
	go func() { h.done <- Run(ctx, cfg) }()
	t.Cleanup(func() {
		cancel()
		<-h.done
	})
	return h
}

func (h *steerHarness) serveSocket(w http.ResponseWriter, r *http.Request) {
	conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
	if err != nil {
		h.t.Error(err)
		return
	}
	defer conn.Close()
	var mu sync.Mutex
	write := func(message protocol.Envelope) error {
		mu.Lock()
		defer mu.Unlock()
		return conn.WriteJSON(message)
	}
	closed := make(chan struct{})
	go func() {
		defer close(closed)
		for {
			var message protocol.Envelope
			if conn.ReadJSON(&message) != nil {
				return
			}
			if message.Type == protocol.TypeHeartbeat {
				_ = write(frame(protocol.TypeHeartbeatAck, "", protocol.HeartbeatAckPayload{Online: true}))
			}
		}
	}()
	h.connected <- struct{}{}
	for {
		select {
		case <-closed:
			return
		case <-h.drop:
			return
		case message := <-h.frames:
			if write(message) != nil {
				return
			}
		}
	}
}

func (h *steerHarness) sendSteer(text string) {
	h.frames <- frame(protocol.TypeSteerRun, "", protocol.SteerRunPayload{RunID: h.runID, InputID: h.inputID, Text: text})
}

// reconnectAndRedeliver drops the daemon's socket, waits for it to come back, and has the
// server offer the same input again over both the socket and the run heartbeat.
func (h *steerHarness) reconnectAndRedeliver() {
	h.t.Helper()
	h.drop <- struct{}{}
	receive(h.t, h.connected)
	h.redeliver.Store(true)
	h.sendSteer("redelivered input")
	seen := h.heartbeats.Load()
	deadline := time.Now().Add(8 * time.Second)
	for h.heartbeats.Load() < seen+4 {
		if time.Now().After(deadline) {
			h.t.Fatal("daemon stopped sending run heartbeats")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (h *steerHarness) finish() protocol.FinishRunRequest {
	h.t.Helper()
	if err := os.WriteFile(filepath.Join(h.record, "finish"), nil, 0600); err != nil {
		h.t.Fatal(err)
	}
	return receive(h.t, h.finished)
}

func (h *steerHarness) stdinLines() []string {
	h.t.Helper()
	data, err := os.ReadFile(filepath.Join(h.record, "stdin.txt"))
	if err != nil {
		h.t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(data)), "\n")
}

func (h *steerHarness) inputWrites() int {
	count := 0
	for _, line := range h.stdinLines() {
		if strings.Contains(line, `"type":"user"`) && strings.Contains(line, `"uuid":"`+h.inputID.String()+`"`) {
			count++
		}
	}
	return count
}

func TestDaemonClaudeAcknowledgedInputIsNotResentAfterReconnect(t *testing.T) {
	t.Parallel()
	h := startSteerHarness(t, "replay", true)
	registration := receive(t, h.registered)
	if len(registration.Runtimes) != 1 || registration.Runtimes[0].CLIKind != "claude" || !registration.Runtimes[0].Capabilities.MidRunInput {
		t.Fatalf("registration = %+v", registration.Runtimes)
	}
	receive(t, h.connected)
	receive(t, h.steerable)
	h.sendSteer("please also update the changelog")

	// The first acknowledgement's response is lost, so the daemon delivers it a second time.
	for range 2 {
		if ack := receive(t, h.acks); ack.Status != "delivered" || ack.FailureReason != "" {
			t.Fatalf("ack = %+v", ack)
		}
	}
	h.reconnectAndRedeliver()

	if fin := h.finish(); fin.Outcome != "completed" || fin.FinalText != "claude finished" || fin.SessionID != "steer-sess" {
		t.Fatalf("finish = %+v", fin)
	}
	if got := h.ackCount.Load(); got != 2 {
		t.Fatalf("acknowledgements = %d, want the lost one and its redelivery only", got)
	}
	lines := h.stdinLines()
	if len(lines) != 2 || h.inputWrites() != 1 || !strings.Contains(lines[1], "please also update the changelog") {
		t.Fatalf("CLI stdin = %q", lines)
	}
}

func TestDaemonClaudeUnacknowledgedInputIsWithdrawnOnceAcrossReconnect(t *testing.T) {
	previous := steerTakeUpTimeout
	steerTakeUpTimeout = 200 * time.Millisecond
	t.Cleanup(func() { steerTakeUpTimeout = previous })

	h := startSteerHarness(t, "withdraw", false)
	receive(t, h.connected)
	receive(t, h.steerable)
	h.sendSteer("never taken up")

	ack := receive(t, h.acks)
	if ack.Status != "failed" || !strings.Contains(ack.FailureReason, "withdrawn") {
		t.Fatalf("ack = %+v", ack)
	}
	h.reconnectAndRedeliver()

	if fin := h.finish(); fin.Outcome != "completed" || fin.FinalText != "claude finished" {
		t.Fatalf("finish = %+v", fin)
	}
	if got := h.ackCount.Load(); got != 1 {
		t.Fatalf("acknowledgements = %d, want 1", got)
	}
	lines := h.stdinLines()
	if len(lines) != 3 || h.inputWrites() != 1 || !strings.Contains(lines[2], `"subtype":"cancel_async_message"`) ||
		!strings.Contains(lines[2], `"message_uuid":"`+h.inputID.String()+`"`) {
		t.Fatalf("CLI stdin = %q", lines)
	}
}

type promptAckSession struct{ agent.SteerableSession }

type takeUpAckSession struct {
	agent.SteerableSession
	deferred bool
}

func (s takeUpAckSession) AcksSteerOnTakeUp() bool { return s.deferred }

func TestSteerWaitFollowsHowTheEngineAcknowledges(t *testing.T) {
	t.Parallel()
	if got := steerWait(promptAckSession{}); got != steerAckTimeout {
		t.Errorf("prompt acknowledgement wait = %s, want %s", got, steerAckTimeout)
	}
	if got := steerWait(takeUpAckSession{deferred: false}); got != steerAckTimeout {
		t.Errorf("declined take-up wait = %s, want %s", got, steerAckTimeout)
	}
	if got := steerWait(takeUpAckSession{deferred: true}); got != steerTakeUpTimeout || got <= steerAckTimeout {
		t.Errorf("take-up acknowledgement wait = %s, want %s", got, steerTakeUpTimeout)
	}
}
