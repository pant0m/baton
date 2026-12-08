//go:build unix

package daemon

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"baton/server/pkg/agent"
	"baton/server/pkg/protocol"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
)

func TestPrepareSessionResumeRelocatesPrivateSessionAcrossWorktrees(t *testing.T) {
	t.Parallel()
	sessionDir, err := canonicalPath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	wt1, err := canonicalPath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	wt2, err := canonicalPath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	sessionID := "sess-wt-relocate"
	file := filepath.Join(sessionDir, "2026-12-01_"+sessionID+".jsonl")
	writeTestFile(t, file, piSessionHeaderLine(t, sessionID, wt1)+"{\"type\":\"message\",\"text\":\"keep me\"}\n")

	// Without relocate (in_place mode), mismatched workDir must still be rejected.
	if agent.PrepareSessionResume(agent.KindPi, sessionDir, sessionID, wt2, false, hasLocalSession) {
		t.Fatal("PrepareSessionResume with relocate=false unexpectedly matched wrong cwd")
	}

	// With relocate=true (local_worktree continuation), header.Cwd is retargeted to wt2 and hasLocalSession succeeds!
	if !agent.PrepareSessionResume(agent.KindPi, sessionDir, sessionID, wt2, true, hasLocalSession) {
		t.Fatal("PrepareSessionResume with relocate=true failed to relocate session across worktrees")
	}
	if !hasLocalSession(sessionDir, sessionID, wt2) {
		t.Fatal("hasLocalSession still false after relocation")
	}
}

func TestDaemonRunnerReusesWarmClaudeProcessAcrossTurnsAndClosesOnShutdown(t *testing.T) {
	t.Parallel()
	recordDir := t.TempDir()
	script := `
if [ "${1-}" = --version ]; then printf '2.1.332 (Claude Code)\n'; exit; fi
if [ "${1-} ${2-}" = "auth status" ]; then printf '%s\n' '{"loggedIn":true,"authMethod":"claude.ai"}'; exit; fi
printf '%s\n' "$$" >> "` + recordDir + `/pids.txt"
field() { printf '%s' "$1" | sed -n 's/.*"'"$2"'":"\([^"]*\)".*/\1/p'; }
read_env_var() { sed -n 's/^'"$1"'=//p' "$BATON_RUN_ENV_FILE" | tail -n 1; }
printf '{"type":"system","subtype":"init","session_id":"daemon-warm-sess","model":"claude-sonnet-4-6"}\n'
turn=0
while IFS= read -r line; do
  [ -n "$line" ] || continue
  case "$line" in
    *'"type":"user"'*) ;;
    *) continue ;;
  esac
  turn=$((turn + 1))
  uuid=$(field "$line" uuid)
  tok=$(read_env_var BATON_RUN_TOKEN)
  printf '%s\n' "$tok" >> "` + recordDir + `/tokens.txt"
  printf '{"type":"user","uuid":"%s","isReplay":true,"session_id":"daemon-warm-sess","message":{"role":"user","content":[{"type":"text","text":"replayed"}]}}\n' "$uuid"
  printf '{"type":"assistant","session_id":"daemon-warm-sess","message":{"model":"claude-sonnet-4-6","content":[{"type":"text","text":"turn-%d pid-%s"}]}}\n' "$turn" "$$"
  printf '{"type":"result","subtype":"success","is_error":false,"result":"turn-%d pid-%s","session_id":"daemon-warm-sess","total_cost_usd":0.1,"usage":{"input_tokens":5,"output_tokens":3}}\n' "$turn" "$$"
done
`

	runtimeID := uuid.New()
	workspaceID := uuid.New()
	agentID := uuid.New()
	issueID := uuid.New()
	run1ID := uuid.New()
	run2ID := uuid.New()
	tok1 := "bat_run_1111111111111111111111111111111111111111"
	tok2 := "bat_run_2222222222222222222222222222222222222222"

	var claims atomic.Int32
	// A run parks its process only if it began with the socket connected.
	var socketUp atomic.Bool
	finished := make(chan protocol.FinishRunRequest, 2)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/daemon/register":
			respond(t, w, protocol.RegisterResponse{
				Runtimes: []protocol.RegisteredRuntime{{ID: runtimeID, CLIKind: agent.KindClaude, Generation: 1}},
			})
		case "/api/daemon/ws":
			conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
			if err != nil {
				return
			}
			defer conn.Close()
			for {
				var msg protocol.Envelope
				if conn.ReadJSON(&msg) != nil {
					return
				}
				socketUp.Store(true)
				if msg.Type == protocol.TypeHeartbeat {
					_ = conn.WriteJSON(frame(protocol.TypeHeartbeatAck, "", protocol.HeartbeatAckPayload{Online: true}))
				}
			}
		case "/api/daemon/runs/claim":
			if !socketUp.Load() {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			switch claims.Add(1) {
			case 1:
				respond(t, w, protocol.RunExecutionBundle{
					Run:      protocol.RunDescriptor{ID: run1ID, AgentID: agentID, WorkspaceID: workspaceID, IssueID: issueID},
					RunToken: tok1,
					Issue:    protocol.IssueSnapshot{ID: issueID, Identifier: "WARM-1", Title: "Turn 1", StatusKey: "in_progress", Priority: "high"},
				})
			case 2:
				respond(t, w, protocol.RunExecutionBundle{
					Run:      protocol.RunDescriptor{ID: run2ID, AgentID: agentID, WorkspaceID: workspaceID, IssueID: issueID, SessionID: "daemon-warm-sess"},
					RunToken: tok2,
					Issue:    protocol.IssueSnapshot{ID: issueID, Identifier: "WARM-1", Title: "Turn 2", StatusKey: "in_progress", Priority: "high"},
				})
			default:
				w.WriteHeader(http.StatusNoContent)
			}
		case runRoute(run1ID, "start"), runRoute(run2ID, "start"):
			in := readRequest[protocol.StartRunRequest](t, r)
			runID := run1ID
			if strings.Contains(r.URL.Path, run2ID.String()) {
				runID = run2ID
			}
			respond(t, w, protocol.StartRunResponse{RunID: runID, Status: "running", Steerable: in.Steerable})
		case runRoute(run1ID, "heartbeat"), runRoute(run2ID, "heartbeat"):
			runID := run1ID
			if strings.Contains(r.URL.Path, run2ID.String()) {
				runID = run2ID
			}
			respond(t, w, protocol.RunHeartbeatResponse{RunID: runID, Status: "running", LeaseUntil: time.Now().Add(runLease)})
		case runRoute(run1ID, "events"), runRoute(run2ID, "events"):
			in := readRequest[protocol.EventsBatchRequest](t, r)
			respond(t, w, protocol.EventsBatchResponse{AckedSeq: in.Events[len(in.Events)-1].Seq})
		case runRoute(run1ID, "usage"), runRoute(run2ID, "usage"), runRoute(run1ID, "session"), runRoute(run2ID, "session"):
			w.WriteHeader(http.StatusNoContent)
		case runRoute(run1ID, "finish"), runRoute(run2ID, "finish"):
			in := readRequest[protocol.FinishRunRequest](t, r)
			respond(t, w, protocol.FinishRunResponse{Status: in.Outcome, KeepSession: true})
			finished <- in
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	cfg := Config{
		APIURL:               server.URL,
		PAT:                  testPAT,
		WorkspaceID:          workspaceID.String(),
		DataDir:              t.TempDir(),
		BrowseRoot:           t.TempDir(),
		MachineName:          "warm-daemon-test",
		MaxConcurrency:       1,
		SkillScanDirs:        []string{},
		LocalUserConfigDir:   t.TempDir(),
		CLIs:                 []string{agent.KindClaude},
		Binaries:             map[string]string{agent.KindClaude: fakeCLI(t, agent.KindClaude, script)},
		PollInterval:         40 * time.Millisecond,
		WSHeartbeatInterval:  80 * time.Millisecond,
		RunHeartbeatInterval: 40 * time.Millisecond,
	}

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- Run(ctx, cfg) }()

	fin1 := receive(t, finished)
	fin2 := receive(t, finished)
	if fin1.Outcome != "completed" || fin1.SessionID != "daemon-warm-sess" {
		t.Fatalf("fin1 = %+v", fin1)
	}
	if fin2.Outcome != "completed" || fin2.SessionID != "daemon-warm-sess" {
		t.Fatalf("fin2 = %+v", fin2)
	}

	pidsRaw, err := os.ReadFile(filepath.Join(recordDir, "pids.txt"))
	if err != nil {
		t.Fatal(err)
	}
	pids := strings.Split(strings.TrimSpace(string(pidsRaw)), "\n")
	if len(pids) != 1 {
		t.Fatalf("expected daemon warm pool to spawn 1 OS PID across 2 runs, got %v", pids)
	}
	pid, err := strconv.Atoi(pids[0])
	if err != nil || pid <= 0 {
		t.Fatalf("invalid pid %q: %v", pids[0], err)
	}

	tokensRaw, err := os.ReadFile(filepath.Join(recordDir, "tokens.txt"))
	if err != nil {
		t.Fatal(err)
	}
	tokens := strings.Split(strings.TrimSpace(string(tokensRaw)), "\n")
	if len(tokens) != 2 || tokens[0] != tok1 || tokens[1] != tok2 {
		t.Fatalf("tokens across warm daemon runs = %v, want [%s, %s]", tokens, tok1, tok2)
	}

	// Shut down daemon and assert parked warm process is terminated!
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("daemon Run returned error: %v", err)
	}
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if syscall.Kill(pid, 0) == syscall.ESRCH {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("parked warm PID %d survived daemon shutdown", pid)
}

func TestWarmSessionClosedWhenTaskCompletedDuringTurn(t *testing.T) {
	t.Parallel()
	// The run may be claimed before or after the daemon socket connects. In
	// both orders the reply to FinishRun decides whether the process stays.
	t.Run("socket connects first", func(t *testing.T) { warmSessionClosedWhenTaskCompletedDuringTurn(t, true) })
	t.Run("run is claimed first", func(t *testing.T) { warmSessionClosedWhenTaskCompletedDuringTurn(t, false) })
}

func warmSessionClosedWhenTaskCompletedDuringTurn(t *testing.T, socketFirst bool) {
	recordDir := t.TempDir()
	runtimeID := uuid.New()
	workspaceID := uuid.New()
	agentID := uuid.New()
	issueID := uuid.New()
	runID := uuid.New()
	tok := "bat_run_3333333333333333333333333333333333333333"

	wsOutgoing := make(chan protocol.Envelope, 4)
	finished := make(chan protocol.FinishRunRequest, 1)
	var claimed, socketUp atomic.Bool

	var serverURL string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/daemon/register":
			respond(t, w, protocol.RegisterResponse{
				Runtimes: []protocol.RegisteredRuntime{{ID: runtimeID, CLIKind: agent.KindClaude, Generation: 1}},
			})
		case "/api/daemon/ws":
			for !socketFirst && !claimed.Load() && r.Context().Err() == nil {
				time.Sleep(5 * time.Millisecond)
			}
			conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
			if err != nil {
				return
			}
			defer conn.Close()
			doneWrite := make(chan struct{})
			defer close(doneWrite)
			go func() {
				for {
					select {
					case <-doneWrite:
						return
					case msg := <-wsOutgoing:
						_ = conn.WriteJSON(msg)
					}
				}
			}()
			for {
				var msg protocol.Envelope
				if conn.ReadJSON(&msg) != nil {
					return
				}
				socketUp.Store(true)
				if msg.Type == protocol.TypeHeartbeat {
					wsOutgoing <- frame(protocol.TypeHeartbeatAck, "", protocol.HeartbeatAckPayload{Online: true})
				}
			}
		case "/api/daemon/runs/claim":
			if socketFirst && !socketUp.Load() || !claimed.CompareAndSwap(false, true) {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			respond(t, w, protocol.RunExecutionBundle{
				Run:      protocol.RunDescriptor{ID: runID, AgentID: agentID, WorkspaceID: workspaceID, IssueID: issueID},
				RunToken: tok,
				Issue:    protocol.IssueSnapshot{ID: issueID, Identifier: "WARM-6", Title: "Move to done mid-turn", StatusKey: "in_progress", Priority: "high"},
			})
		case "/agent/move-done":
			// Simulates the agent moving its task to done during its own turn:
			// CloseSession arrives while the session is still in use and Evict finds nothing.
			wsOutgoing <- frame(protocol.TypeCloseSession, "", "daemon-done-sess")
			w.WriteHeader(http.StatusNoContent)
		case runRoute(runID, "start"):
			in := readRequest[protocol.StartRunRequest](t, r)
			respond(t, w, protocol.StartRunResponse{RunID: runID, Status: "running", Steerable: in.Steerable})
		case runRoute(runID, "heartbeat"):
			respond(t, w, protocol.RunHeartbeatResponse{RunID: runID, Status: "running", LeaseUntil: time.Now().Add(runLease)})
		case runRoute(runID, "events"):
			in := readRequest[protocol.EventsBatchRequest](t, r)
			respond(t, w, protocol.EventsBatchResponse{AckedSeq: in.Events[len(in.Events)-1].Seq})
		case runRoute(runID, "usage"), runRoute(runID, "session"):
			w.WriteHeader(http.StatusNoContent)
		case runRoute(runID, "finish"):
			in := readRequest[protocol.FinishRunRequest](t, r)
			respond(t, w, protocol.FinishRunResponse{RunID: runID, Status: in.Outcome})
			finished <- in
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	serverURL = server.URL

	script := `
if [ "${1-}" = --version ]; then printf '2.1.332 (Claude Code)\n'; exit; fi
if [ "${1-} ${2-}" = "auth status" ]; then printf '%s\n' '{"loggedIn":true,"authMethod":"claude.ai"}'; exit; fi
printf '%s\n' "$$" >> "` + recordDir + `/pids.txt"
field() { printf '%s' "$1" | sed -n 's/.*"'"$2"'":"\([^"]*\)".*/\1/p'; }
printf '{"type":"system","subtype":"init","session_id":"daemon-done-sess","model":"claude-sonnet-4-6"}\n'
while IFS= read -r line; do
  [ -n "$line" ] || continue
  case "$line" in
    *'"type":"user"'*) ;;
    *) continue ;;
  esac
  uuid=$(field "$line" uuid)
  printf '{"type":"user","uuid":"%s","isReplay":true,"session_id":"daemon-done-sess","message":{"role":"user","content":[{"type":"text","text":"replayed"}]}}\n' "$uuid"
  curl -fsS -X POST "` + serverURL + `/agent/move-done" >/dev/null
  sleep 0.15
  printf '{"type":"assistant","session_id":"daemon-done-sess","message":{"model":"claude-sonnet-4-6","content":[{"type":"text","text":"moved to done"}]}}\n'
  printf '{"type":"result","subtype":"success","is_error":false,"result":"moved to done","session_id":"daemon-done-sess","total_cost_usd":0.1,"usage":{"input_tokens":5,"output_tokens":3}}\n'
done
`

	cfg := Config{
		APIURL:               server.URL,
		PAT:                  testPAT,
		WorkspaceID:          workspaceID.String(),
		DataDir:              t.TempDir(),
		BrowseRoot:           t.TempDir(),
		MachineName:          "warm-done-test",
		MaxConcurrency:       1,
		SkillScanDirs:        []string{},
		LocalUserConfigDir:   t.TempDir(),
		CLIs:                 []string{agent.KindClaude},
		Binaries:             map[string]string{agent.KindClaude: fakeCLI(t, agent.KindClaude, script)},
		PollInterval:         40 * time.Millisecond,
		WSHeartbeatInterval:  80 * time.Millisecond,
		RunHeartbeatInterval: 40 * time.Millisecond,
	}

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- Run(ctx, cfg) }()
	defer func() {
		cancel()
		<-done
	}()

	fin := receive(t, finished)
	if fin.Outcome != "completed" || fin.SessionID != "daemon-done-sess" {
		t.Fatalf("fin = %+v", fin)
	}

	pidsRaw, err := os.ReadFile(filepath.Join(recordDir, "pids.txt"))
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(pidsRaw)))
	if err != nil || pid <= 0 {
		t.Fatalf("invalid pid %q: %v", string(pidsRaw), err)
	}

	// Without shutting down the daemon, the warm launch must be closed immediately
	// rather than parked for 15 minutes because FinishRun did not keep the session.
	// A loaded CI runner can take seconds to reap the evicted process.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if syscall.Kill(pid, 0) == syscall.ESRCH {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("warm process PID %d stayed parked after task completed during its own turn", pid)
}

func TestCustomRuntimeProfileWarmSessionEvictionAndProfileFingerprint(t *testing.T) {
	t.Parallel()
	recordDir := t.TempDir()
	runtimeID := uuid.New()
	workspaceID := uuid.New()
	agentID := uuid.New()
	issueID := uuid.New()
	runID := uuid.New()
	tok := "bat_run_4444444444444444444444444444444444444444"

	script := `
if [ "${1-}" = --version ]; then printf '2.1.332 (Claude Code)\n'; exit; fi
if [ "${1-} ${2-}" = "auth status" ]; then printf '%s\n' '{"loggedIn":true,"authMethod":"claude.ai"}'; exit; fi
printf '%s\n' "$$" >> "` + recordDir + `/pids.txt"
field() { printf '%s' "$1" | sed -n 's/.*"'"$2"'":"\([^"]*\)".*/\1/p'; }
printf '{"type":"system","subtype":"init","session_id":"prof-warm-sess","model":"claude-sonnet-4-6"}\n'
while IFS= read -r line; do
  [ -n "$line" ] || continue
  case "$line" in
    *'"type":"user"'*) ;;
    *) continue ;;
  esac
  uuid=$(field "$line" uuid)
  printf '{"type":"user","uuid":"%s","isReplay":true,"session_id":"prof-warm-sess","message":{"role":"user","content":[{"type":"text","text":"replayed"}]}}\n' "$uuid"
  printf '{"type":"assistant","session_id":"prof-warm-sess","message":{"model":"claude-sonnet-4-6","content":[{"type":"text","text":"profile turn"}]}}\n'
  printf '{"type":"result","subtype":"success","is_error":false,"result":"profile turn","session_id":"prof-warm-sess","total_cost_usd":0.1,"usage":{"input_tokens":5,"output_tokens":3}}\n'
done
`
	fakeClaudeBin := fakeCLI(t, agent.KindClaude, script)

	wsOutgoing := make(chan protocol.Envelope, 4)
	wsConnected := make(chan struct{}, 1)
	finished := make(chan protocol.FinishRunRequest, 1)
	var claimed atomic.Bool

	// A run parks its process only if it began with the socket connected.
	var socketUp atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/daemon/runtime-profiles":
			respond(t, w, protocol.ResolveDaemonRuntimeProfilesResponse{
				Profiles: []protocol.DaemonRuntimeProfile{{
					ID:             uuid.New(),
					Name:           "Corp Claude",
					Slug:           "corp_claude",
					RuntimeKey:     "prof_corp_claude",
					ProtocolFamily: agent.KindClaude,
					CommandPath:    fakeClaudeBin,
				}},
			})
		case "/api/daemon/register":
			respond(t, w, protocol.RegisterResponse{
				Runtimes: []protocol.RegisteredRuntime{{ID: runtimeID, CLIKind: "prof_corp_claude", Generation: 1}},
			})
		case "/api/daemon/ws":
			conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
			if err != nil {
				return
			}
			defer conn.Close()
			select {
			case wsConnected <- struct{}{}:
			default:
			}
			doneWrite := make(chan struct{})
			defer close(doneWrite)
			go func() {
				for {
					select {
					case <-doneWrite:
						return
					case msg := <-wsOutgoing:
						_ = conn.WriteJSON(msg)
					}
				}
			}()
			for {
				var msg protocol.Envelope
				if conn.ReadJSON(&msg) != nil {
					return
				}
				socketUp.Store(true)
				if msg.Type == protocol.TypeHeartbeat {
					wsOutgoing <- frame(protocol.TypeHeartbeatAck, "", protocol.HeartbeatAckPayload{Online: true})
				}
			}
		case "/api/daemon/runs/claim":
			if !socketUp.Load() || !claimed.CompareAndSwap(false, true) {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			respond(t, w, protocol.RunExecutionBundle{
				Run:      protocol.RunDescriptor{ID: runID, AgentID: agentID, WorkspaceID: workspaceID, IssueID: issueID},
				RunToken: tok,
				Issue:    protocol.IssueSnapshot{ID: issueID, Identifier: "WARM-7", Title: "Profile eviction", StatusKey: "in_progress", Priority: "high"},
			})
		case runRoute(runID, "start"):
			in := readRequest[protocol.StartRunRequest](t, r)
			respond(t, w, protocol.StartRunResponse{RunID: runID, Status: "running", Steerable: in.Steerable})
		case runRoute(runID, "heartbeat"):
			respond(t, w, protocol.RunHeartbeatResponse{RunID: runID, Status: "running", LeaseUntil: time.Now().Add(runLease)})
		case runRoute(runID, "events"):
			in := readRequest[protocol.EventsBatchRequest](t, r)
			respond(t, w, protocol.EventsBatchResponse{AckedSeq: in.Events[len(in.Events)-1].Seq})
		case runRoute(runID, "usage"), runRoute(runID, "session"):
			w.WriteHeader(http.StatusNoContent)
		case runRoute(runID, "finish"):
			in := readRequest[protocol.FinishRunRequest](t, r)
			respond(t, w, protocol.FinishRunResponse{RunID: runID, Status: in.Outcome, KeepSession: true})
			finished <- in
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	enableProfiles := true
	cfg := Config{
		APIURL:                server.URL,
		PAT:                   testPAT,
		WorkspaceID:           workspaceID.String(),
		DataDir:               t.TempDir(),
		BrowseRoot:            t.TempDir(),
		MachineName:           "warm-profile-test",
		MaxConcurrency:        1,
		SkillScanDirs:         []string{},
		LocalUserConfigDir:    t.TempDir(),
		CLIs:                  []string{"prof_corp_claude"},
		EnableRuntimeProfiles: &enableProfiles,
		PollInterval:          40 * time.Millisecond,
		WSHeartbeatInterval:   80 * time.Millisecond,
		RunHeartbeatInterval:  40 * time.Millisecond,
	}

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- Run(ctx, cfg) }()
	defer func() {
		cancel()
		<-done
	}()

	receive(t, wsConnected)
	fin := receive(t, finished)
	if fin.Outcome != "completed" || fin.SessionID != "prof-warm-sess" {
		t.Fatalf("fin = %+v", fin)
	}

	pidsRaw, err := os.ReadFile(filepath.Join(recordDir, "pids.txt"))
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(pidsRaw)))
	if err != nil || pid <= 0 {
		t.Fatalf("invalid pid %q: %v", string(pidsRaw), err)
	}
	if syscall.Kill(pid, 0) != nil {
		t.Fatalf("expected parked profile warm PID %d alive before eviction", pid)
	}

	// Evict the parked custom runtime profile session via CloseSession.
	wsOutgoing <- frame(protocol.TypeCloseSession, "", "prof-warm-sess")

	// A loaded CI runner can take seconds to reap the evicted process.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if syscall.Kill(pid, 0) == syscall.ESRCH {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("custom runtime profile warm PID %d was never evicted by TypeCloseSession", pid)
}

func TestDaemonRunnerReusesWarmPiProcessAcrossTurnsAndClosesOnShutdown(t *testing.T) {
	t.Parallel()
	recordDir := t.TempDir()
	script := `
if [ "${1-}" = --version ]; then printf '1.6.1\n'; exit; fi
session_dir=""
no_session=""
prev=""
for arg in "$@"; do
  if [ "$arg" = "--no-session" ]; then no_session=1; fi
  if [ "$prev" = "--session-dir" ]; then session_dir="$arg"; prev=""; continue; fi
  prev="$arg"
done
field() { printf '%s' "$1" | sed -n 's/.*"'"$2"'":"\([^"]*\)".*/\1/p'; }
if [ -n "$no_session" ]; then
  while IFS= read -r line; do
    [ -n "$line" ] || continue
    cmd_id=$(field "$line" id)
    cmd_type=$(field "$line" type)
    case "$cmd_type" in
      get_state) printf '{"id":"%s","type":"response","command":"get_state","success":true,"data":{}}\n' "$cmd_id" ;;
      get_available_models) printf '{"id":"%s","type":"response","command":"get_available_models","success":true,"data":{"models":[]}}\n' "$cmd_id" ;;
    esac
  done
  exit 0
fi
printf '%s\n' "$$" >> "` + recordDir + `/pids.txt"
cwd=$(pwd -P)
if [ -n "$session_dir" ]; then
  printf '{"type":"session","id":"daemon-pi-warm-sess","cwd":"%s"}\n' "$cwd" > "$session_dir/2026-12-08_daemon-pi-warm-sess.jsonl"
fi
read_env_var() { sed -n 's/^'"$1"'=//p' "$BATON_RUN_ENV_FILE" | tail -n 1; }
turn=0
while IFS= read -r line; do
  [ -n "$line" ] || continue
  cmd_id=$(field "$line" id)
  cmd_type=$(field "$line" type)
  case "$cmd_type" in
    get_state)
      printf '{"id":"%s","type":"response","command":"get_state","success":true,"data":{"sessionId":"daemon-pi-warm-sess"}}\n' "$cmd_id"
      ;;
    prompt)
      turn=$((turn + 1))
      tok=$(read_env_var BATON_RUN_TOKEN)
      printf '%s\n' "$tok" >> "` + recordDir + `/tokens.txt"
      printf '{"id":"%s","type":"response","command":"prompt","success":true,"data":{"disposition":"started"}}\n' "$cmd_id"
      printf '{"type":"agent_start"}\n'
      printf '{"type":"message_end","message":{"role":"assistant","provider":"test","model":"test","stopReason":"stop","content":[{"type":"text","text":"pi-turn-%d pid-%s"}],"usage":{"input":5,"output":3,"totalTokens":8}}}\n' "$turn" "$$"
      printf '{"type":"agent_end","willRetry":false}\n'
      printf '{"type":"agent_settled","aborted":false}\n'
      ;;
  esac
done
`

	runtimeID := uuid.New()
	workspaceID := uuid.New()
	agentID := uuid.New()
	issueID := uuid.New()
	run1ID := uuid.New()
	run2ID := uuid.New()
	tok1 := "bat_run_pi11111111111111111111111111111111111111"
	tok2 := "bat_run_pi22222222222222222222222222222222222222"

	var claims atomic.Int32
	var socketUp atomic.Bool
	finished := make(chan protocol.FinishRunRequest, 2)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/daemon/register":
			respond(t, w, protocol.RegisterResponse{
				Runtimes: []protocol.RegisteredRuntime{{ID: runtimeID, CLIKind: agent.KindPi, Generation: 1}},
			})
		case "/api/daemon/ws":
			conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
			if err != nil {
				return
			}
			defer conn.Close()
			for {
				var msg protocol.Envelope
				if conn.ReadJSON(&msg) != nil {
					return
				}
				socketUp.Store(true)
				if msg.Type == protocol.TypeHeartbeat {
					_ = conn.WriteJSON(frame(protocol.TypeHeartbeatAck, "", protocol.HeartbeatAckPayload{Online: true}))
				}
			}
		case "/api/daemon/runs/claim":
			if !socketUp.Load() {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			switch claims.Add(1) {
			case 1:
				respond(t, w, protocol.RunExecutionBundle{
					Run:      protocol.RunDescriptor{ID: run1ID, AgentID: agentID, WorkspaceID: workspaceID, IssueID: issueID, RunMode: "rpc"},
					RunToken: tok1,
					Issue:    protocol.IssueSnapshot{ID: issueID, Identifier: "PI-WARM-1", Title: "Turn 1", StatusKey: "in_progress", Priority: "high"},
				})
			case 2:
				respond(t, w, protocol.RunExecutionBundle{
					Run:      protocol.RunDescriptor{ID: run2ID, AgentID: agentID, WorkspaceID: workspaceID, IssueID: issueID, SessionID: "daemon-pi-warm-sess", RunMode: "rpc"},
					RunToken: tok2,
					Issue:    protocol.IssueSnapshot{ID: issueID, Identifier: "PI-WARM-1", Title: "Turn 2", StatusKey: "in_progress", Priority: "high"},
				})
			default:
				w.WriteHeader(http.StatusNoContent)
			}
		case runRoute(run1ID, "start"), runRoute(run2ID, "start"):
			in := readRequest[protocol.StartRunRequest](t, r)
			runID := run1ID
			if strings.Contains(r.URL.Path, run2ID.String()) {
				runID = run2ID
			}
			respond(t, w, protocol.StartRunResponse{RunID: runID, Status: "running", Steerable: in.Steerable})
		case runRoute(run1ID, "heartbeat"), runRoute(run2ID, "heartbeat"):
			runID := run1ID
			if strings.Contains(r.URL.Path, run2ID.String()) {
				runID = run2ID
			}
			respond(t, w, protocol.RunHeartbeatResponse{RunID: runID, Status: "running", LeaseUntil: time.Now().Add(runLease)})
		case runRoute(run1ID, "events"), runRoute(run2ID, "events"):
			in := readRequest[protocol.EventsBatchRequest](t, r)
			respond(t, w, protocol.EventsBatchResponse{AckedSeq: in.Events[len(in.Events)-1].Seq})
		case runRoute(run1ID, "usage"), runRoute(run2ID, "usage"), runRoute(run1ID, "session"), runRoute(run2ID, "session"):
			w.WriteHeader(http.StatusNoContent)
		case runRoute(run1ID, "finish"), runRoute(run2ID, "finish"):
			in := readRequest[protocol.FinishRunRequest](t, r)
			respond(t, w, protocol.FinishRunResponse{Status: in.Outcome, KeepSession: true})
			finished <- in
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	dataDir, err := canonicalPath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg := Config{
		APIURL:               server.URL,
		PAT:                  testPAT,
		WorkspaceID:          workspaceID.String(),
		DataDir:              dataDir,
		BrowseRoot:           t.TempDir(),
		MachineName:          "warm-pi-daemon-test",
		MaxConcurrency:       1,
		SkillScanDirs:        []string{},
		LocalUserConfigDir:   t.TempDir(),
		CLIs:                 []string{agent.KindPi},
		Binaries:             map[string]string{agent.KindPi: fakeCLI(t, agent.KindPi, script)},
		PollInterval:         40 * time.Millisecond,
		WSHeartbeatInterval:  80 * time.Millisecond,
		RunHeartbeatInterval: 40 * time.Millisecond,
	}

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- Run(ctx, cfg) }()

	fin1 := receive(t, finished)
	fin2 := receive(t, finished)
	if fin1.Outcome != "completed" || fin1.SessionID != "daemon-pi-warm-sess" {
		t.Fatalf("fin1 = %+v", fin1)
	}
	if fin2.Outcome != "completed" || fin2.SessionID != "daemon-pi-warm-sess" {
		t.Fatalf("fin2 = %+v", fin2)
	}

	pidsRaw, err := os.ReadFile(filepath.Join(recordDir, "pids.txt"))
	if err != nil {
		t.Fatal(err)
	}
	pids := strings.Split(strings.TrimSpace(string(pidsRaw)), "\n")
	if len(pids) != 1 {
		t.Fatalf("expected daemon warm pool to spawn 1 Pi OS PID across 2 runs, got %v", pids)
	}
	pid, err := strconv.Atoi(pids[0])
	if err != nil || pid <= 0 {
		t.Fatalf("invalid pid %q: %v", pids[0], err)
	}
	if want := "pi-turn-1 pid-" + pids[0]; fin1.FinalText != want {
		t.Fatalf("fin1.FinalText = %q, want %q", fin1.FinalText, want)
	}
	if want := "pi-turn-2 pid-" + pids[0]; fin2.FinalText != want {
		t.Fatalf("fin2.FinalText = %q, want %q", fin2.FinalText, want)
	}

	tokensRaw, err := os.ReadFile(filepath.Join(recordDir, "tokens.txt"))
	if err != nil {
		t.Fatal(err)
	}
	tokens := strings.Split(strings.TrimSpace(string(tokensRaw)), "\n")
	if len(tokens) != 2 || tokens[0] != tok1 || tokens[1] != tok2 {
		t.Fatalf("tokens across warm Pi daemon runs = %v, want [%s, %s]", tokens, tok1, tok2)
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("daemon Run returned error: %v", err)
	}
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if syscall.Kill(pid, 0) == syscall.ESRCH {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("parked warm Pi PID %d survived daemon shutdown", pid)
}
