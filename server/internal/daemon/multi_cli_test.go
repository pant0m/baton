//go:build unix

package daemon

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"baton/server/pkg/agent"
	"baton/server/pkg/agent/claude"
	"baton/server/pkg/agent/codex"
	"baton/server/pkg/agent/pi"
	"baton/server/pkg/protocol"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
)

func fakeCLI(t *testing.T, name, script string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\nset -eu\n"+script), 0700); err != nil {
		t.Fatal(err)
	}
	return path
}

const multiPiScript = `
case "$1" in
auth) echo '{"status":"ready","provider":"p","authType":"api_key"}'; exit 0 ;;
esac
case " $* " in
*" --print "*)
  /bin/cat > prompt.txt
  printf '%s\n' "$@" > args.txt
  printf '%s\n' '{"type":"session","id":"pi-sess"}'
  printf '%s\n' '{"type":"message_end","message":{"role":"assistant","provider":"p","model":"m","stopReason":"stop","content":[{"type":"text","text":"pi done"}],"usage":{"input":1,"output":1,"totalTokens":2}}}' '{"type":"agent_settled"}'
  ;;
*)
  /bin/cat >/dev/null
  echo '{"id":"1","type":"response","command":"get_available_models","success":true,"data":{"models":[{"provider":"p","id":"m"}]}}'
  ;;
esac
`

const multiClaudeScript = `
if [ "${1-}" = --version ]; then printf '2.1.332 (Claude Code)\n'; exit; fi
if [ "${1-} ${2-}" = "auth status" ]; then printf '%s\n' '{"loggedIn":true,"authMethod":"claude.ai","email":"someone@example.com"}'; exit; fi
/bin/cat > prompt.txt
printf '%s\n' "$@" > args.txt
test "$BATON_RUN_TOKEN" = "` + testRunToken + `"
printf '%s\n' '{"type":"system","subtype":"init","session_id":"claude-sess","model":"claude-sonnet-4-6"}'
printf '%s\n' '{"type":"assistant","message":{"content":[{"type":"text","text":"claude ` + testRunToken + `"}]}}'
printf '%s\n' '{"type":"result","subtype":"success","is_error":false,"result":"claude done","session_id":"claude-sess","total_cost_usd":0.1,"usage":{"input_tokens":3,"output_tokens":4}}'
`

const multiCodexScript = `
if [ "${1-}" = --version ]; then printf 'codex-cli 0.171.0\n'; exit; fi
if [ "${1-} ${2-}" = "login status" ]; then printf 'Logged in using ChatGPT\n' >&2; exit; fi
if [ "${1-} ${2-}" = "debug models" ]; then exec /bin/cat ../../pkg/agent/codex/testdata/models.json; fi
/bin/cat > prompt.txt
printf '%s\n' "$@" > args.txt
printf '%s\n' '{"type":"thread.started","thread_id":"codex-thread"}'
printf '%s\n' '{"type":"item.completed","item":{"id":"m","type":"agent_message","text":"codex done"}}'
printf '%s\n' '{"type":"turn.completed","usage":{"input_tokens":5,"cached_input_tokens":1,"output_tokens":2}}'
`

const multiGrokScript = `
case "$1" in
--version) echo 'grok 1.0.92'; exit ;;
models) printf '%s\n' 'You are logged in with grok.com.' 'Available models:' '  - grok-4.7'; exit ;;
esac
test "$BATON_RUN_TOKEN" = "` + testRunToken + `"
test -x "$BATON_CLI"
printf '%s\n' "$@" > args.txt
while [ "$1" != --prompt-file ]; do shift; done
/bin/cat "$2" > prompt.txt
printf '%s\n' '{"type":"text","data":"grok done"}'
printf '%s\n' '{"type":"end","sessionId":"grok-sess","usage":{"input_tokens":5,"output_tokens":2}}'
`

func TestDaemonRunsMultipleCLIRuntimes(t *testing.T) {
	baton := fakeCLI(t, "baton", "exit 0")
	t.Setenv("PATH", filepath.Dir(baton)+string(os.PathListSeparator)+os.Getenv("PATH"))
	root, err := canonicalPath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	workspaceID, agentID := uuid.New(), uuid.New()
	kinds := []string{"pi", "claude", "codex", "grok"}
	runtimeIDs := map[string]uuid.UUID{}
	runIDs := map[string]uuid.UUID{}
	works := map[string]string{}
	sessions := map[string]string{"pi": "", "claude": "claude-prev", "codex": "codex-prev", "grok": "grok-prev"}
	kindByRuntime := map[uuid.UUID]string{}
	kindByRun := map[uuid.UUID]string{}
	for _, kind := range kinds {
		runtimeIDs[kind], runIDs[kind] = uuid.New(), uuid.New()
		kindByRuntime[runtimeIDs[kind]], kindByRun[runIDs[kind]] = kind, kind
		works[kind] = filepath.Join(root, kind)
		if err := os.Mkdir(works[kind], 0700); err != nil {
			t.Fatal(err)
		}
	}

	var mu sync.Mutex
	var machineID string
	claimed := map[string]bool{}
	type finishedRun struct {
		kind string
		req  protocol.FinishRunRequest
	}
	rpcReplies := make(chan [2]string, 8) // runtime kind, provider list
	finished := make(chan finishedRun, 8)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/daemon/register":
			in := readRequest[protocol.RegisterRequest](t, r)
			var got []string
			for _, spec := range in.Runtimes {
				got = append(got, spec.CLIKind+"@"+spec.CLIVersion)
			}
			if !slices.Equal(got, []string{"pi@1.6.1", "claude@2.1.332", "codex@0.171.0", "grok@1.0.92"}) {
				t.Errorf("registration runtimes = %v", got)
			}
			mu.Lock()
			machineID = in.MachineID
			mu.Unlock()
			// Answer out of order so the daemon must match by CLI kind.
			respond(t, w, protocol.RegisterResponse{Runtimes: []protocol.RegisteredRuntime{
				{ID: runtimeIDs["codex"], CLIKind: "codex", Generation: 2},
				{ID: runtimeIDs["grok"], CLIKind: "grok", Generation: 2},
				{ID: runtimeIDs["pi"], CLIKind: "pi", Generation: 2},
				{ID: runtimeIDs["claude"], CLIKind: "claude", Generation: 2},
			}})
		case "/api/daemon/ws":
			runtimeID, _ := uuid.Parse(r.URL.Query().Get("runtime_id"))
			kind := kindByRuntime[runtimeID]
			if kind == "" || r.URL.Query().Get("generation") != "2" {
				t.Errorf("unexpected socket %s", r.URL.RawQuery)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			socket, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
			if err != nil {
				t.Error(err)
				return
			}
			defer socket.Close()
			req := frame(protocol.TypeRPCRequest, "status-"+kind, protocol.RPCRequestPayload{Method: protocol.RPCProviderStatus})
			if err := socket.WriteJSON(req); err != nil {
				t.Error(err)
				return
			}
			for {
				var reply protocol.Envelope
				if err := socket.ReadJSON(&reply); err != nil {
					return
				}
				if reply.RequestID != req.RequestID {
					continue
				}
				var out protocol.RPCResponsePayload
				var status protocol.ProviderStatusResponse
				if json.Unmarshal(reply.Payload, &out) != nil || !out.OK || json.Unmarshal(out.Result, &status) != nil {
					t.Errorf("%s providers.status reply = %s", kind, reply.Payload)
				}
				var providers []string
				for _, p := range status.Providers {
					providers = append(providers, p.Provider+":"+p.Status)
				}
				if strings.Contains(string(reply.Payload), "example.com") {
					t.Errorf("%s providers.status leaked an account email", kind)
				}
				rpcReplies <- [2]string{kind, strings.Join(providers, ",")}
			}
		case "/api/daemon/runs/claim":
			in := readRequest[protocol.ClaimRequest](t, r)
			kind := kindByRuntime[in.RuntimeID]
			mu.Lock()
			already := claimed[kind]
			claimed[kind] = true
			machine := machineID
			mu.Unlock()
			if kind == "" || in.Generation != 2 {
				t.Errorf("unexpected claim %+v", in)
			}
			if already || kind == "" {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			respond(t, w, protocol.RunExecutionBundle{
				Run: protocol.RunDescriptor{ID: runIDs[kind], AgentID: agentID, WorkspaceID: workspaceID, RuntimeID: in.RuntimeID,
					SessionID: sessions[kind], RunMode: "json"},
				RunToken: testRunToken,
				Agent:    protocol.AgentExecutionConfig{Instructions: "Be brief"},
				Issue:    protocol.IssueSnapshot{Identifier: "TEST-1", Title: "Task for " + kind, StatusKey: "in_progress", Priority: "high"},
				Project: &protocol.ProjectSnapshot{Name: "P", Resources: []protocol.ProjectResourceSnapshot{
					{Kind: "local_directory", Path: works[kind], MachineID: machine},
				}},
			})
		default:
			parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
			if len(parts) != 5 || parts[0] != "api" || parts[2] != "runs" {
				t.Errorf("unexpected route %s", r.URL.Path)
				w.WriteHeader(http.StatusNotFound)
				return
			}
			runID, _ := uuid.Parse(parts[3])
			kind := kindByRun[runID]
			switch parts[4] {
			case "start":
				in := readRequest[protocol.StartRunRequest](t, r)
				if in.RuntimeID != runtimeIDs[kind] {
					t.Errorf("%s run started on runtime %s", kind, in.RuntimeID)
				}
				if want := kind != "pi"; in.ContextAck == nil || in.ContextAck.SessionResumed != want {
					t.Errorf("%s context ack = %+v", kind, in.ContextAck)
				}
				respond(t, w, protocol.StartRunResponse{RunID: runID, Status: "running"})
			case "heartbeat":
				respond(t, w, protocol.RunHeartbeatResponse{RunID: runID, Status: "running", LeaseUntil: time.Now().Add(runLease)})
			case "events":
				var in protocol.EventsBatchRequest
				if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
					t.Error(err)
				}
				raw, _ := json.Marshal(in)
				if strings.Contains(string(raw), testRunToken) {
					t.Errorf("%s events leaked the run token", kind)
				}
				respond(t, w, protocol.EventsBatchResponse{Inserted: len(in.Events), AckedSeq: in.Events[len(in.Events)-1].Seq})
			case "usage":
				in := readRequest[protocol.UsageReportRequest](t, r)
				if in.RuntimeID != runtimeIDs[kind] || len(in.Usage) != 1 {
					t.Errorf("%s usage = %+v", kind, in)
				} else if kind == "grok" && (in.Usage[0].Provider != "xai" || in.Usage[0].TotalTokens != 7 || in.Usage[0].CostUSD != nil) {
					t.Errorf("unexpected Grok usage: %+v", in.Usage[0])
				}
				w.WriteHeader(http.StatusNoContent)
			case "session":
				_ = readRequest[protocol.SessionUpdateRequest](t, r)
				w.WriteHeader(http.StatusNoContent)
			case "finish":
				in := readRequest[protocol.FinishRunRequest](t, r)
				if in.RuntimeID != runtimeIDs[kind] {
					t.Errorf("%s finished on runtime %s", kind, in.RuntimeID)
				}
				finished <- finishedRun{kind: kind, req: in}
				respond(t, w, protocol.FinishRunResponse{})
			default:
				t.Errorf("unexpected run action %s", parts[4])
			}
		}
	}))
	defer server.Close()

	cfg := Config{APIURL: server.URL, PAT: testPAT, WorkspaceID: workspaceID.String(), DataDir: t.TempDir(), BrowseRoot: root,
		MachineName: "multi", MaxConcurrency: 1, SkillScanDirs: []string{}, LocalUserConfigDir: t.TempDir(),
		Binaries: map[string]string{
			"pi": fakePi(t, multiPiScript), "claude": fakeCLI(t, "claude", multiClaudeScript), "codex": fakeCLI(t, "codex", multiCodexScript),
			"grok": fakeCLI(t, "grok", multiGrokScript),
		},
		PollInterval: time.Hour, WSHeartbeatInterval: time.Hour, RunHeartbeatInterval: 50 * time.Millisecond}
	done := make(chan error, 1)
	go func() { done <- Run(ctx, cfg) }()

	results := map[string]protocol.FinishRunRequest{}
	statuses := map[string]string{}
	for len(results) < len(kinds) || len(statuses) < len(kinds) {
		select {
		case f := <-finished:
			results[f.kind] = f.req
		case reply := <-rpcReplies:
			statuses[reply[0]] = reply[1]
		case err := <-done:
			t.Fatalf("daemon exited early: %v", err)
		case <-time.After(15 * time.Second):
			t.Fatalf("timed out: finished=%v statuses=%v", results, statuses)
		}
	}
	cancel()
	if err := receive(t, done); err != nil {
		t.Fatalf("daemon shutdown: %v", err)
	}

	for kind, want := range map[string][2]string{
		"pi": {"pi done", "pi-sess"}, "claude": {"claude done", "claude-sess"}, "codex": {"codex done", "codex-thread"},
		"grok": {"grok done", "grok-sess"},
	} {
		got := results[kind]
		if got.Outcome != "completed" || got.FinalText != want[0] || got.SessionID != want[1] {
			t.Errorf("%s finish = %+v", kind, got)
		}
	}
	if want := map[string]string{"pi": "p:ready", "claude": "anthropic:ready", "codex": "openai:ready", "grok": "xai:ready"}; !mapsEqual(statuses, want) {
		t.Errorf("provider statuses = %v", statuses)
	}
	claudeArgs := readMultiFile(t, works["claude"], "args.txt")
	if !strings.Contains(claudeArgs, "--resume\nclaude-prev\n") || !strings.Contains(claudeArgs, "--append-system-prompt\nBe brief\n") {
		t.Errorf("claude args = %q", claudeArgs)
	}
	if codexArgs := readMultiFile(t, works["codex"], "args.txt"); !strings.HasPrefix(codexArgs, "exec\nresume\ncodex-prev\n--json\n") {
		t.Errorf("codex args = %q", codexArgs)
	}
	if prompt := readMultiFile(t, works["codex"], "prompt.txt"); !strings.Contains(prompt, "Be brief") || !strings.Contains(prompt, "Task for codex") {
		t.Errorf("codex prompt = %q", prompt)
	}
	if args := readMultiFile(t, works["grok"], "args.txt"); !strings.Contains(args, "--resume\ngrok-prev\n") ||
		!strings.Contains(args, "--rules\nBe brief\n") || strings.Contains(args, testRunToken) {
		t.Error("Grok args did not carry rule and resume flags safely")
	}
	if prompt := readMultiFile(t, works["grok"], "prompt.txt"); !strings.Contains(prompt, "Task for grok") ||
		!strings.Contains(prompt, `"$BATON_CLI" issue comment add`) || strings.Contains(prompt, testRunToken) {
		t.Error("Grok prompt did not carry the task and write-back instructions safely")
	}
	if piArgs := readMultiFile(t, works["pi"], "args.txt"); strings.Contains(piArgs, "--session-id") {
		t.Errorf("pi resumed without a local session: %q", piArgs)
	}
	id, err := loadIdentity(cfg.DataDir)
	if err != nil || id.LastGeneration == nil || *id.LastGeneration != 2 {
		t.Fatalf("saved generation = %+v, %v", id.LastGeneration, err)
	}
}

func mapsEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

func readMultiFile(t *testing.T, dir, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestDaemonSkipsUnavailableCLIs(t *testing.T) {
	registered := make(chan []protocol.RegisterRuntimeSpec, 1)
	runtimeID := uuid.New()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/daemon/register":
			in := readRequest[protocol.RegisterRequest](t, r)
			registered <- in.Runtimes
			respond(t, w, protocol.RegisterResponse{Runtimes: []protocol.RegisteredRuntime{{ID: runtimeID, CLIKind: "codex", Generation: 1}}})
		case "/api/daemon/runs/claim":
			w.WriteHeader(http.StatusNoContent)
		case "/api/daemon/ws":
			socket, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
			if err != nil {
				return
			}
			defer socket.Close()
			for {
				if _, _, err := socket.ReadMessage(); err != nil {
					return
				}
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	var log strings.Builder
	var logMu sync.Mutex
	cfg := Config{APIURL: server.URL, PAT: testPAT, WorkspaceID: uuid.NewString(), MaxConcurrency: 1, BrowseRoot: t.TempDir(),
		DataDir: t.TempDir(), SkillScanDirs: []string{}, PollInterval: time.Hour, WSHeartbeatInterval: time.Hour,
		CLIs:     []string{"claude", "codex"},
		Binaries: map[string]string{"claude": filepath.Join(t.TempDir(), "missing-claude"), "codex": fakeCLI(t, "codex", multiCodexScript)},
		Log:      writerFunc(func(p []byte) (int, error) { logMu.Lock(); defer logMu.Unlock(); return log.Write(p) })}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- Run(ctx, cfg) }()
	specs := receive(t, registered)
	if len(specs) != 1 || specs[0].CLIKind != "codex" {
		t.Fatalf("registered %+v", specs)
	}
	cancel()
	if err := receive(t, done); err != nil {
		t.Fatal(err)
	}
	logMu.Lock()
	defer logMu.Unlock()
	if !strings.Contains(log.String(), "skipping claude runtime") {
		t.Fatalf("log = %q", log.String())
	}

	cfg.CLIs = []string{"claude"}
	if err := Run(t.Context(), cfg); err == nil || !strings.Contains(err.Error(), "probe Claude") {
		t.Fatalf("no available CLI err = %v", err)
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

func TestResolveAdapters(t *testing.T) {
	t.Parallel()
	kindsOf := func(cfg Config) []string {
		t.Helper()
		adapters, err := resolveAdapters(cfg)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, a := range adapters {
			out = append(out, a.Kind())
		}
		return out
	}
	if got := kindsOf(Config{}); !slices.Equal(got, agent.EngineKinds()) {
		t.Errorf("default = %v", got)
	}
	if got := kindsOf(Config{Binaries: map[string]string{"pi": "/x/pi"}}); !slices.Equal(got, []string{"pi"}) {
		t.Errorf("pi override = %v", got)
	}
	if got := kindsOf(Config{Binaries: map[string]string{"codex": "codex-dev", "claude": "c"}}); !slices.Equal(got, []string{"claude", "codex"}) {
		t.Errorf("claude+codex overrides = %v", got)
	}
	if got := kindsOf(Config{Binaries: map[string]string{"pi": "/x/pi"}, CLIs: []string{" Codex", "claude", "codex"}}); !slices.Equal(got, []string{"codex", "claude"}) {
		t.Errorf("explicit CLIs = %v", got)
	}
	if _, err := resolveAdapters(Config{CLIs: []string{"pi", "other"}}); err == nil || !strings.Contains(err.Error(), `"other"`) {
		t.Errorf("unknown CLI err = %v", err)
	}
	// An unknown kind never falls back to another engine.
	if adapters, err := resolveAdapters(Config{Binaries: map[string]string{"unknown-cli": "/x/unknown-cli"}}); err == nil || adapters != nil ||
		!strings.Contains(err.Error(), `"unknown-cli"`) {
		t.Errorf("unknown binary override = %v, %v", adapters, err)
	}
	adapters, err := resolveAdapters(Config{Binaries: map[string]string{"claude": filepath.Join(".", "bin", "claude"), "codex": "codex"}})
	if err != nil {
		t.Fatal(err)
	}
	if path := adapters[0].(claude.Adapter).BinaryPath; !filepath.IsAbs(path) {
		t.Errorf("relative claude path not normalized: %q", path)
	}
	if path := adapters[1].(codex.Adapter).BinaryPath; path != "codex" {
		t.Errorf("bare codex name changed: %q", path)
	}
	adapters, _ = resolveAdapters(Config{Binaries: map[string]string{"pi": "pi"}, LocalUserConfigDir: "/cfg"})
	if a := adapters[0].(pi.Adapter); a.LocalUserConfigDir != "/cfg" {
		t.Errorf("pi adapter = %+v", a)
	}
}

func TestProbeProviderReadiness(t *testing.T) {
	t.Parallel()
	kinds := []string{agent.KindClaude, agent.KindCodex}
	cfg := Config{
		CLIs: kinds,
		Binaries: map[string]string{
			kinds[0]: fakeCLI(t, kinds[0], strings.Replace(multiClaudeScript, `"loggedIn":true`, `"loggedIn":false`, 1)),
			kinds[1]: fakeCLI(t, kinds[1], multiCodexScript),
		},
	}
	_, probes, err := probeAvailableAdapters(t.Context(), cfg, nil)
	if err != nil || len(probes) != 2 || probes[0].ProviderStatus != "not_ready" || probes[1].ProviderStatus != "ready" {
		t.Fatalf("probes = %+v, error = %v", probes, err)
	}
}
