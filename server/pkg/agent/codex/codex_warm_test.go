//go:build unix

package codex

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"baton/server/pkg/agent"
	"baton/server/pkg/agent/internal/cliproc"
	"baton/server/pkg/agent/warmpool"
	"baton/server/pkg/protocol"
)

func writeMockAppServer(t *testing.T, body string) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "codex")
	script := "#!/usr/bin/env python3\nimport json, os, stat, sys, time\n" + body + "\n"
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return bin
}

func TestCodexWarmSessionPoolReuseEnvRotationAndUsageDelta(t *testing.T) {
	t.Parallel()
	stateDir := t.TempDir()
	bin := writeMockAppServer(t, `
state_dir = `+strconv.Quote(stateDir)+`

if sys.argv[1:] == ["--version"]:
    print("codex-cli 0.180.0")
    sys.exit(0)
if sys.argv[1:] == ["app-server", "--help"]:
    print("Usage: codex app-server --listen stdio://")
    sys.exit(0)
if len(sys.argv) < 2 or sys.argv[1] != "app-server":
    sys.stderr.write("unexpected argv: " + repr(sys.argv) + "\n")
    sys.exit(2)

def send(obj):
    sys.stdout.write(json.dumps(obj) + "\n")
    sys.stdout.flush()

def read_env_file(path):
    out = {}
    st = os.stat(path)
    out["_mode"] = oct(stat.S_IMODE(st.st_mode))
    with open(path, "r", encoding="utf-8") as f:
        for line in f:
            line = line.strip()
            if "=" in line:
                k, v = line.split("=", 1)
                out[k] = v
    return out

init_count = 0
turn_num = 0
thread_id = "thread-warm-1"

for raw in sys.stdin:
    raw = raw.strip()
    if not raw:
        continue
    msg = json.loads(raw)
    m = msg.get("method", "")
    rid = msg.get("id")
    if m == "initialize":
        init_count += 1
        with open(os.path.join(state_dir, "init_count.txt"), "w") as f:
            f.write(str(init_count))
        send({"jsonrpc": "2.0", "id": rid, "result": {"serverInfo": {"name": "codex"}}})
    elif m == "initialized":
        continue
    elif m == "thread/start":
        send({"jsonrpc": "2.0", "id": rid, "result": {"thread": {"id": thread_id}}})
    elif m == "thread/resume":
        thread_id = msg["params"]["threadId"]
        send({"jsonrpc": "2.0", "id": rid, "result": {"thread": {"id": thread_id}}})
    elif m == "turn/start":
        turn_num += 1
        tid = f"turn-{turn_num}"
        env_path = os.environ.get("BATON_RUN_ENV_FILE", "")
        with open(os.path.join(state_dir, "env_file_path.txt"), "w") as f:
            f.write(env_path)
        env_snap = read_env_file(env_path)
        with open(os.path.join(state_dir, f"turn_{turn_num}_env.json"), "w") as f:
            json.dump({"pid": os.getpid(), "env": env_snap}, f)

        send({"jsonrpc": "2.0", "id": rid, "result": {"turn": {"id": tid}}})
        send({"jsonrpc": "2.0", "method": "turn/started", "params": {"threadId": thread_id, "turn": {"id": tid}}})

        # Request command approval to verify auto-approval never blocks.
        send({"jsonrpc": "2.0", "id": 7000 + turn_num, "method": "item/commandExecution/requestApproval", "params": {"threadId": thread_id, "turnId": tid, "itemId": f"cmd-{turn_num}"}})
        approval = json.loads(sys.stdin.readline())
        assert approval.get("result", {}).get("decision") == "accept"

        send({"jsonrpc": "2.0", "method": "item/reasoning/summaryTextDelta", "params": {"threadId": thread_id, "turnId": tid, "delta": f"plan-{turn_num}"}})
        send({"jsonrpc": "2.0", "method": "item/agentMessage/delta", "params": {"threadId": thread_id, "turnId": tid, "itemId": f"msg-{turn_num}", "delta": f"reply-{turn_num}"}})
        send({"jsonrpc": "2.0", "method": "item/completed", "params": {"threadId": thread_id, "turnId": tid, "item": {"id": f"msg-{turn_num}", "type": "agentMessage", "text": f"reply-{turn_num}"}}})

        if turn_num == 1:
            total = {"inputTokens": 100, "cachedInputTokens": 20, "outputTokens": 10}
        else:
            total = {"inputTokens": 160, "cachedInputTokens": 50, "outputTokens": 25}
        send({"jsonrpc": "2.0", "method": "thread/tokenUsage/updated", "params": {"threadId": thread_id, "turnId": tid, "tokenUsage": {"total": total, "last": total}}})
        send({"jsonrpc": "2.0", "method": "turn/completed", "params": {"threadId": thread_id, "turn": {"id": tid, "status": "completed"}}})
`)

	pool := warmpool.New(warmpool.Config{MaxIdle: 4, IdleTTL: time.Minute})
	defer pool.Close()

	a := Adapter{BinaryPath: bin}
	probeInfo, err := a.Probe(t.Context())
	if err != nil || !probeInfo.Available {
		t.Fatalf("Probe = %+v, %v", probeInfo, err)
	}

	workDir := t.TempDir()

	// Turn 1: cold start
	s1, err := a.Start(t.Context(), agent.RunOptions{
		WorkDir:  workDir,
		Prompt:   "first prompt",
		Model:    "gpt-5.4",
		WarmPool: pool,
		BatonEnv: agent.BatonRunEnv{RunToken: "bat_run_turn1_secret_token", RunID: "r1", APIURL: "http://127.0.0.1:9999"},
		Timeout:  10 * time.Second,
	})
	if err != nil {
		t.Fatalf("Start turn 1: %v", err)
	}
	_, u1, ids1, r1 := collect(s1)
	if r1.Outcome != "completed" || r1.SessionID != "thread-warm-1" || r1.FinalText != "reply-1" {
		t.Fatalf("turn 1 result = %+v", r1)
	}
	if len(ids1) != 1 || ids1[0] != "thread-warm-1" {
		t.Fatalf("turn 1 session IDs = %v", ids1)
	}
	if len(u1) == 0 || u1[len(u1)-1].InputTokens != 80 || u1[len(u1)-1].CacheReadTokens != 20 || u1[len(u1)-1].OutputTokens != 10 {
		t.Fatalf("turn 1 usage = %+v", u1)
	}

	// Verify idle park scrubbed BATON_RUN_TOKEN in BATON_RUN_ENV_FILE!
	envPathBytes, err := os.ReadFile(filepath.Join(stateDir, "env_file_path.txt"))
	if err != nil {
		t.Fatal(err)
	}
	idleEnvContent, err := os.ReadFile(strings.TrimSpace(string(envPathBytes)))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(idleEnvContent), "bat_run_turn1_secret_token") {
		t.Fatalf("expected idle BATON_RUN_ENV_FILE to scrub token, got:\n%s", string(idleEnvContent))
	}

	var t1Meta struct {
		PID int               `json:"pid"`
		Env map[string]string `json:"env"`
	}
	rawT1, _ := os.ReadFile(filepath.Join(stateDir, "turn_1_env.json"))
	_ = json.Unmarshal(rawT1, &t1Meta)
	if t1Meta.Env["_mode"] != "0o600" || t1Meta.Env["BATON_RUN_TOKEN"] != "bat_run_turn1_secret_token" {
		t.Fatalf("turn 1 env snapshot = %+v", t1Meta)
	}
	if !cliproc.ProcessAlive(t1Meta.PID) {
		t.Fatalf("expected warm process %d to stay alive while parked", t1Meta.PID)
	}

	// Turn 2: warm hit on thread-warm-1!
	s2, err := a.Start(t.Context(), agent.RunOptions{
		WorkDir:   workDir,
		SessionID: "thread-warm-1",
		Prompt:    "second prompt",
		Model:     "gpt-5.4",
		WarmPool:  pool,
		BatonEnv:  agent.BatonRunEnv{RunToken: "bat_run_turn2_rotated_token", RunID: "r2", APIURL: "http://127.0.0.1:9999"},
		Timeout:   10 * time.Second,
	})
	if err != nil {
		t.Fatalf("Start turn 2: %v", err)
	}
	_, u2, _, r2 := collect(s2)
	if r2.Outcome != "completed" || r2.SessionID != "thread-warm-1" || r2.FinalText != "reply-2" {
		t.Fatalf("turn 2 result = %+v", r2)
	}
	if len(u2) == 0 || u2[len(u2)-1].InputTokens != 30 || u2[len(u2)-1].CacheReadTokens != 30 || u2[len(u2)-1].OutputTokens != 15 {
		t.Fatalf("turn 2 delta usage = %+v (want uncached=30, cached=30, output=15)", u2)
	}

	var t2Meta struct {
		PID int               `json:"pid"`
		Env map[string]string `json:"env"`
	}
	rawT2, _ := os.ReadFile(filepath.Join(stateDir, "turn_2_env.json"))
	_ = json.Unmarshal(rawT2, &t2Meta)
	if t2Meta.PID != t1Meta.PID {
		t.Fatalf("expected warm PID reuse (%d), got new PID %d", t1Meta.PID, t2Meta.PID)
	}
	if t2Meta.Env["BATON_RUN_TOKEN"] != "bat_run_turn2_rotated_token" {
		t.Fatalf("expected rotated BATON_RUN_TOKEN on turn 2, got %+v", t2Meta.Env)
	}
	initCountBytes, _ := os.ReadFile(filepath.Join(stateDir, "init_count.txt"))
	if strings.TrimSpace(string(initCountBytes)) != "1" {
		t.Fatalf("expected initialize to run only once across warm turns, got %q", string(initCountBytes))
	}

	// Turn 3: fingerprint mismatch (model changed) evicts & kills old PID!
	s3, err := a.Start(t.Context(), agent.RunOptions{
		WorkDir:   workDir,
		SessionID: "thread-warm-1",
		Prompt:    "third prompt with new model",
		Model:     "o3",
		WarmPool:  pool,
		BatonEnv:  agent.BatonRunEnv{RunToken: "bat_run_turn3_token", RunID: "r3"},
		Timeout:   10 * time.Second,
	})
	if err != nil {
		t.Fatalf("Start turn 3: %v", err)
	}
	_, _, _, r3 := collect(s3)
	if r3.Outcome != "completed" {
		t.Fatalf("turn 3 result = %+v", r3)
	}
	deadline := time.Now().Add(2 * time.Second)
	for cliproc.ProcessAlive(t1Meta.PID) && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if cliproc.ProcessAlive(t1Meta.PID) {
		t.Fatalf("expected evicted warm PID %d to be terminated", t1Meta.PID)
	}
}

func TestCodexWarmSteerAndCancelInterrupt(t *testing.T) {
	t.Parallel()
	interruptFile := filepath.Join(t.TempDir(), "interrupted.txt")
	bin := writeMockAppServer(t, `
if sys.argv[1:] == ["app-server", "--help"]:
    sys.exit(0)

def send(obj):
    sys.stdout.write(json.dumps(obj) + "\n")
    sys.stdout.flush()

mode = os.environ.get("CODEX_TEST_MODE", "steer")
for raw in sys.stdin:
    msg = json.loads(raw)
    m = msg.get("method", "")
    rid = msg.get("id")
    if m == "initialize":
        send({"jsonrpc": "2.0", "id": rid, "result": {}})
    elif m == "thread/start":
        send({"jsonrpc": "2.0", "id": rid, "result": {"thread": {"id": "th-steer"}}})
    elif m == "turn/start":
        send({"jsonrpc": "2.0", "id": rid, "result": {"turn": {"id": "tu-1"}}})
        send({"jsonrpc": "2.0", "method": "turn/started", "params": {"threadId": "th-steer", "turn": {"id": "tu-1"}}})
    elif m == "turn/steer":
        steered_text = msg["params"]["input"][0]["text"]
        assert msg["params"]["expectedTurnId"] == "tu-1"
        send({"jsonrpc": "2.0", "id": rid, "result": {"turnId": "tu-1"}})
        send({"jsonrpc": "2.0", "method": "item/completed", "params": {"threadId": "th-steer", "turnId": "tu-1", "item": {"id": "m1", "type": "agentMessage", "text": "ack:" + steered_text}}})
        send({"jsonrpc": "2.0", "method": "turn/completed", "params": {"threadId": "th-steer", "turn": {"id": "tu-1", "status": "completed"}}})
    elif m == "turn/interrupt":
        with open(`+strconv.Quote(interruptFile)+`, "w") as f:
            f.write(msg["params"]["threadId"] + ":" + msg["params"]["turnId"])
        send({"jsonrpc": "2.0", "id": rid, "result": {}})
        send({"jsonrpc": "2.0", "method": "turn/completed", "params": {"threadId": "th-steer", "turn": {"id": "tu-1", "status": "interrupted"}}})
`)

	pool := warmpool.New(warmpool.Config{MaxIdle: 2, IdleTTL: time.Minute})
	defer pool.Close()
	a := Adapter{BinaryPath: bin}

	// 1. Mid-turn Steer
	s1, err := a.Start(t.Context(), agent.RunOptions{
		WorkDir:  t.TempDir(),
		Prompt:   "work",
		WarmPool: pool,
		EnvVars:  map[string]string{"CODEX_TEST_MODE": "steer"},
		Timeout:  10 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	steerable := s1.(agent.SteerableSession)
	<-steerable.Ready()
	out, err := steerable.Steer(context.Background(), "steer-id-1", "check edge case")
	if err != nil || out != agent.SteerDelivered {
		t.Fatalf("Steer = %v, %v", out, err)
	}
	_, _, _, r1 := collect(s1)
	if r1.Outcome != "completed" || r1.FinalText != "ack:check edge case" {
		t.Fatalf("steered result = %+v", r1)
	}

	// 2. Mid-turn Cancel sends turn/interrupt
	s2, err := a.Start(t.Context(), agent.RunOptions{
		WorkDir:  t.TempDir(),
		Prompt:   "long task",
		WarmPool: pool,
		EnvVars:  map[string]string{"CODEX_TEST_MODE": "cancel"},
		Timeout:  10 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	<-s2.(agent.SteerableSession).Ready()
	s2.Cancel()
	_, _, _, r2 := collect(s2)
	if r2.Outcome != "cancelled" {
		t.Fatalf("cancel result = %+v", r2)
	}
	interrupted, _ := os.ReadFile(interruptFile)
	if string(interrupted) != "th-steer:tu-1" {
		t.Fatalf("expected turn/interrupt for th-steer:tu-1, got %q", string(interrupted))
	}
}

func TestCodexWarmFallsBackToExecWhenAppServerUnsupported(t *testing.T) {
	t.Parallel()
	execCountFile := filepath.Join(t.TempDir(), "exec_count.txt")
	a := fakeCodex(t, `
if [ "${1-}" = "app-server" ]; then
  echo "error: unrecognized subcommand 'app-server'" >&2
  exit 2
fi
printf 'x' >> `+strconv.Quote(execCountFile)+`
/bin/cat >/dev/null
printf '%s\n' '{"type":"thread.started","thread_id":"t-exec-fallback"}'
printf '%s\n' '{"type":"item.completed","item":{"id":"m1","type":"agent_message","text":"exec fallback ok"}}'
printf '%s\n' '{"type":"turn.completed","usage":{"input_tokens":5,"cached_input_tokens":0,"output_tokens":3}}'
`)

	pool := warmpool.New(warmpool.Config{MaxIdle: 2, IdleTTL: time.Minute})
	defer pool.Close()

	s, err := a.Start(t.Context(), agent.RunOptions{
		WorkDir:  t.TempDir(),
		Prompt:   "run via exec",
		WarmPool: pool,
		Timeout:  10 * time.Second,
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	_, _, _, res := collect(s)
	if res.Outcome != "completed" || res.SessionID != "t-exec-fallback" || res.FinalText != "exec fallback ok" {
		t.Fatalf("fallback result = %+v", res)
	}
	countBytes, err := os.ReadFile(execCountFile)
	if err != nil || string(countBytes) != "x" {
		t.Fatalf("expected exactly 1 exec invocation (zero double-execution), got %q (err=%v)", string(countBytes), err)
	}
}

func TestCodexWarmFingerprintCoversSkillsMCPPluginsAndEnvKeys(t *testing.T) {
	t.Parallel()
	pidsFile := filepath.Join(t.TempDir(), "pids.txt")
	bin := writeMockAppServer(t, `
if sys.argv[1:] == ["--version"]:
    print("codex-cli 0.180.0")
    sys.exit(0)
if sys.argv[1:] == ["app-server", "--help"]:
    print("Usage: codex app-server --listen stdio://")
    sys.exit(0)
with open(`+strconv.Quote(pidsFile)+`, "a") as f:
    f.write(f"{os.getpid()}\n")
def send(obj):
    sys.stdout.write(json.dumps(obj) + "\n")
    sys.stdout.flush()
thread_id = "th-fp"
for raw in sys.stdin:
    raw = raw.strip()
    if not raw:
        continue
    msg = json.loads(raw)
    m = msg.get("method", "")
    rid = msg.get("id")
    if m == "initialize":
        send({"jsonrpc": "2.0", "id": rid, "result": {"serverInfo": {"name": "codex"}}})
    elif m == "thread/start":
        send({"jsonrpc": "2.0", "id": rid, "result": {"thread": {"id": thread_id}}})
    elif m == "thread/resume":
        thread_id = msg["params"]["threadId"]
        send({"jsonrpc": "2.0", "id": rid, "result": {"thread": {"id": thread_id}}})
    elif m == "turn/start":
        send({"jsonrpc": "2.0", "id": rid, "result": {"turn": {"id": "tu-1"}}})
        send({"jsonrpc": "2.0", "method": "turn/started", "params": {"threadId": thread_id, "turn": {"id": "tu-1"}}})
        send({"jsonrpc": "2.0", "method": "item/completed", "params": {"threadId": thread_id, "turnId": "tu-1", "item": {"id": "m1", "type": "agentMessage", "text": f"pid:{os.getpid()}"}}})
        send({"jsonrpc": "2.0", "method": "turn/completed", "params": {"threadId": thread_id, "turn": {"id": "tu-1", "status": "completed"}}})
`)

	skillDir1 := t.TempDir()
	_ = os.WriteFile(filepath.Join(skillDir1, "SKILL.md"), []byte("# Skill v1"), 0o600)
	skillDir2 := t.TempDir()
	_ = os.WriteFile(filepath.Join(skillDir2, "SKILL.md"), []byte("# Skill v2"), 0o600)

	pluginDir1 := t.TempDir()
	pluginDir2 := t.TempDir()

	a := Adapter{BinaryPath: bin}

	cases := []struct {
		name      string
		expectOld bool
		mutate    func(*agent.RunOptions)
	}{
		{
			name: "skills",
			mutate: func(o *agent.RunOptions) {
				o.Skills = []agent.StagedSkill{{Name: "deploy", Description: "v2", DirPath: skillDir2}}
			},
		},
		{
			name: "mcp_servers",
			mutate: func(o *agent.RunOptions) {
				o.WorkspaceMCP = []protocol.MCPServerConfig{{Name: "docs", Transport: "http", URL: "https://mcp-v2.example.com"}}
			},
		},
		{
			name: "plugins",
			mutate: func(o *agent.RunOptions) {
				o.Plugins = []agent.StagedPlugin{{ID: "pl-2", Name: "audit", Version: "2.0.0", DirPath: pluginDir2}}
			},
		},
		{
			name:      "runtime_profile",
			expectOld: true, // different RuntimeKind uses a distinct session key; old idle entry stays isolated until TTL
			mutate: func(o *agent.RunOptions) {
				o.RuntimeKind = "prof_corp_b"
			},
		},
		{
			name: "runtime_profile_args",
			mutate: func(o *agent.RunOptions) {
				o.CustomArgs = []string{"--profile-v2"}
			},
		},
		{
			name: "env_var_keys",
			mutate: func(o *agent.RunOptions) {
				o.EnvVars = map[string]string{"KEY_B": "1"}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pool := warmpool.New(warmpool.Config{MaxIdle: 4, IdleTTL: time.Minute})
			defer pool.Close()
			workDir := t.TempDir()
			base := agent.RunOptions{
				RuntimeKind:  "prof_corp_a",
				WorkDir:      workDir,
				Prompt:       "turn 1",
				WarmPool:     pool,
				Skills:       []agent.StagedSkill{{Name: "deploy", Description: "v1", DirPath: skillDir1}},
				WorkspaceMCP: []protocol.MCPServerConfig{{Name: "docs", Transport: "http", URL: "https://mcp-v1.example.com"}},
				Plugins:      []agent.StagedPlugin{{ID: "pl-1", Name: "audit", Version: "1.0.0", DirPath: pluginDir1}},
				EnvVars:      map[string]string{"KEY_A": "1"},
				CustomArgs:   []string{"--profile-v1"},
				Timeout:      10 * time.Second,
			}
			s1, err := a.Start(t.Context(), base)
			if err != nil {
				t.Fatal(err)
			}
			_, _, _, r1 := collect(s1)
			if r1.Outcome != "completed" {
				t.Fatalf("turn 1 = %+v", r1)
			}
			oldPID, err := strconv.Atoi(strings.TrimPrefix(r1.FinalText, "pid:"))
			if err != nil || oldPID <= 0 {
				t.Fatalf("parse old pid from %q: %v", r1.FinalText, err)
			}

			// Sanity: identical config reuses the same process!
			same := base
			same.SessionID = r1.SessionID
			same.Prompt = "turn 1b"
			sSame, err := a.Start(t.Context(), same)
			if err != nil {
				t.Fatal(err)
			}
			_, _, _, rSame := collect(sSame)
			if rSame.Outcome != "completed" || rSame.FinalText != r1.FinalText {
				t.Fatalf("identical config did not reuse warm process: r1=%q rSame=%q", r1.FinalText, rSame.FinalText)
			}

			changed := base
			changed.SessionID = r1.SessionID
			changed.Prompt = "turn 2"
			tc.mutate(&changed)
			s2, err := a.Start(t.Context(), changed)
			if err != nil {
				t.Fatal(err)
			}
			_, _, _, r2 := collect(s2)
			if r2.Outcome != "completed" {
				t.Fatalf("turn 2 = %+v", r2)
			}
			if r1.FinalText == r2.FinalText {
				t.Fatalf("config change in %s reused old warm process (%s) instead of starting a new one", tc.name, r1.FinalText)
			}
			if !tc.expectOld {
				deadline := time.Now().Add(800 * time.Millisecond)
				for time.Now().Before(deadline) && syscall.Kill(oldPID, 0) == nil {
					time.Sleep(15 * time.Millisecond)
				}
				if syscall.Kill(oldPID, 0) == nil {
					t.Fatalf("fingerprint mismatch in %s did not close old warm process PID %d", tc.name, oldPID)
				}
			}
		})
	}
}

func TestCodexWarmUsageLimitExceededClassifiesAsPermanentQuotaFailure(t *testing.T) {
	t.Parallel()
	bin := writeMockAppServer(t, `
import signal

if sys.argv[1:] == ["--version"]:
    print("codex-cli 0.180.0")
    sys.exit(0)
if sys.argv[1:] == ["app-server", "--help"]:
    print("Usage: codex app-server --listen stdio://")
    sys.exit(0)

# Let stdin EOF deliver the shutdown diagnostic even if SIGTERM arrives first.
signal.signal(signal.SIGTERM, signal.SIG_IGN)

def send(obj):
    sys.stdout.write(json.dumps(obj) + "\n")
    sys.stdout.flush()

for raw in sys.stdin:
    raw = raw.strip()
    if not raw:
        continue
    msg = json.loads(raw)
    m = msg.get("method", "")
    rid = msg.get("id")
    if m == "initialize":
        send({"jsonrpc": "2.0", "id": rid, "result": {"serverInfo": {"name": "codex"}}})
    elif m == "thread/start":
        send({"jsonrpc": "2.0", "id": rid, "result": {"thread": {"id": "thread-quota-1"}}})
    elif m == "turn/start":
        send({"jsonrpc": "2.0", "id": rid, "result": {"turn": {"id": "turn-quota-1"}}})
        send({
            "jsonrpc": "2.0",
            "method": "error",
            "params": {
                "threadId": "thread-quota-1",
                "willRetry": False,
                "error": {
                    "codexErrorInfo": "usageLimitExceeded",
                    "message": "You\u2019ve hit your usage limit. Visit https://chatgpt.com/settings/usage to purchase more credits or try again at Dec 9th, 2026 1:41 PM."
                }
            }
        })
        send({
            "jsonrpc": "2.0",
            "method": "turn/completed",
            "params": {
                "threadId": "thread-quota-1",
                "turn": {
                    "id": "turn-quota-1",
                    "status": "failed",
                    "error": {
                        "message": "worker quit with fatal: Transport channel closed"
                    }
                }
            }
        })

print("Transport channel closed during shutdown", file=sys.stderr, flush=True)
`)

	pool := warmpool.New(warmpool.Config{MaxIdle: 4, IdleTTL: time.Minute})
	defer pool.Close()

	a := Adapter{BinaryPath: bin}
	s, err := a.Start(t.Context(), agent.RunOptions{
		WorkDir:  t.TempDir(),
		Prompt:   "check quota",
		WarmPool: pool,
		Timeout:  10 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, _, _, res := collect(s)
	if res.Outcome != "failed" {
		t.Fatalf("outcome = %q, want failed", res.Outcome)
	}
	if res.FailureKind != agent.FailurePermanent {
		t.Fatalf("FailureKind = %q, want %q (message=%q)", res.FailureKind, agent.FailurePermanent, res.FailureMessage)
	}
	if code := agent.ClassifyFailureCode(res.FailureMessage); code != agent.FailureCodeQuotaExceeded {
		t.Fatalf("ClassifyFailureCode = %q, want %q (message=%q)", code, agent.FailureCodeQuotaExceeded, res.FailureMessage)
	}
	if !strings.Contains(res.FailureMessage, "You’ve hit your usage limit.") {
		t.Fatalf("expected provider quota message in FailureMessage, got %q", res.FailureMessage)
	}
	if !strings.Contains(res.FailureMessage, "Transport channel closed during shutdown") {
		t.Fatalf("expected trailing transport stderr in FailureMessage, got %q", res.FailureMessage)
	}
}
