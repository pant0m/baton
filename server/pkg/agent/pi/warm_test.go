//go:build unix

package pi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"baton/server/pkg/agent"
	"baton/server/pkg/agent/runenv"
	"baton/server/pkg/agent/warmpool"
	"baton/server/pkg/protocol"
)

const (
	piWarmTok1 = "bat_run_pi1111111111111111111111111111111111111111"
	piWarmTok2 = "bat_run_pi2222222222222222222222222222222222222222"
	piWarmTok3 = "bat_run_pi3333333333333333333333333333333333333333"
)

func writeFakeWarmPi(t *testing.T, body string) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "pi")
	script := "#!/usr/bin/env python3\nimport json, os, sys, time\n" + body + "\n"
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return bin
}

const multiTurnPiRPCScript = `
record_dir = os.environ["RECORD_DIR"]
env_file = os.environ.get("BATON_RUN_ENV_FILE", "")
static_token = os.environ.get("BATON_RUN_TOKEN", "")
session_id = os.environ.get("FAKE_PI_SESSION_ID", "pi-warm-sess-1")

with open(os.path.join(record_dir, "pids.txt"), "a", encoding="utf-8") as f:
    f.write(f"{os.getpid()}\n")
with open(os.path.join(record_dir, "env_meta.jsonl"), "a", encoding="utf-8") as f:
    f.write(json.dumps({
        "pid": os.getpid(),
        "env_file": env_file,
        "static_token": static_token,
        "agent_dir": os.environ.get("PI_CODING_AGENT_DIR", ""),
        "omp_dir": os.environ.get("OMP_CODING_AGENT_DIR", ""),
    }) + "\n")

def read_env_file():
    out = {}
    if not env_file:
        return out
    with open(env_file, "r", encoding="utf-8") as f:
        for line in f:
            line = line.rstrip("\r\n")
            if not line or "=" not in line:
                continue
            k, v = line.split("=", 1)
            out[k] = v
    return out

def send(obj):
    sys.stdout.write(json.dumps(obj) + "\n")
    sys.stdout.flush()

turn = 0
seen_tokens = []
for raw in sys.stdin:
    raw = raw.strip()
    if not raw:
        continue
    cmd = json.loads(raw)
    ctype = cmd.get("type")
    cid = cmd.get("id", "")
    if ctype == "get_state":
        send({"type": "response", "id": cid, "command": "get_state", "success": True, "data": {"sessionId": session_id}})
    elif ctype == "prompt":
        turn += 1
        vals = read_env_file()
        tok = vals.get("BATON_RUN_TOKEN", "")
        run_id = vals.get("BATON_RUN_ID", "")
        seen_tokens.append(tok)
        with open(os.path.join(record_dir, "turns.jsonl"), "a", encoding="utf-8") as f:
            f.write(json.dumps({
                "turn": turn,
                "pid": os.getpid(),
                "run_id": run_id,
                "token": tok,
                "prompt": cmd.get("message", ""),
            }) + "\n")
        send({"type": "response", "id": cid, "command": "prompt", "success": True, "data": {"disposition": "started"}})

        hold_steer = os.path.join(record_dir, "hold-steer")
        hold_cancel = os.path.join(record_dir, "hold-cancel")
        if os.path.exists(hold_steer):
            for sraw in sys.stdin:
                scmd = json.loads(sraw)
                if scmd.get("type") == "steer":
                    with open(os.path.join(record_dir, "steers.txt"), "a", encoding="utf-8") as f:
                        f.write(scmd.get("message", "") + "\n")
                    send({"type": "response", "id": scmd.get("id", ""), "command": "steer", "success": True, "data": {"disposition": "handled"}})
                    try:
                        os.remove(hold_steer)
                    except OSError:
                        pass
                    break
        elif os.path.exists(hold_cancel):
            got_clear = False
            for craw in sys.stdin:
                ccmd = json.loads(craw)
                if ccmd.get("type") == "clear_queue":
                    got_clear = True
                elif ccmd.get("type") == "abort":
                    with open(os.path.join(record_dir, "cancels.txt"), "a", encoding="utf-8") as f:
                        f.write(f"clear={got_clear} abort=True\n")
                    send({"type": "agent_settled", "aborted": True})
                    break
            continue

        echo = f"pid={os.getpid()} turn={turn} run={run_id} leak={'|'.join(seen_tokens)}"
        usage = {"input": turn * 10, "output": turn * 5, "cacheRead": 0, "cacheWrite": 0, "totalTokens": turn * 15, "cost": {"total": round(turn * 0.1, 2)}}
        send({"type": "agent_start"})
        send({"type": "turn_start"})
        send({"type": "message_start", "message": {"role": "assistant", "provider": "anthropic", "model": "claude-sonnet-4-6"}})
        send({"type": "message_update", "assistantMessageEvent": {"type": "text_delta", "delta": echo}, "usage": usage})
        send({"type": "message_end", "message": {
            "role": "assistant", "provider": "anthropic", "model": "claude-sonnet-4-6",
            "stopReason": "stop", "content": [{"type": "text", "text": echo}], "usage": usage,
        }})
        send({"type": "agent_end", "willRetry": False})
        send({"type": "agent_settled", "aborted": False})
`

func collectWarmSession(t *testing.T, s agent.Session) (agent.Result, string, []protocol.UsageSnapshot) {
	t.Helper()
	var sessionID string
	var usages []protocol.UsageSnapshot
	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		for range s.Events() {
		}
	}()
	go func() {
		defer wg.Done()
		for u := range s.Usage() {
			usages = append(usages, u)
		}
	}()
	go func() {
		defer wg.Done()
		for id := range s.SessionID() {
			if id != "" {
				sessionID = id
			}
		}
	}()
	res, err := s.Wait()
	if err != nil {
		t.Fatalf("Wait() error: %v", err)
	}
	wg.Wait()
	return res, sessionID, usages
}

func waitPiPIDDead(t *testing.T, pid int) {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if syscall.Kill(pid, 0) == syscall.ESRCH {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("PID %d is still alive after timeout", pid)
}

func readLines(t *testing.T, path string) []string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var out []string
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if line != "" {
			out = append(out, line)
		}
	}
	return out
}

func TestPiWarmPoolReusesExactPIDRotatesEnvScrubsIdleAndTracksPerTurnUsage(t *testing.T) {
	t.Parallel()
	recordDir := t.TempDir()
	workDir := t.TempDir()
	sessionDir := t.TempDir()
	localCfg := t.TempDir()
	adapter := Adapter{BinaryPath: writeFakeWarmPi(t, multiTurnPiRPCScript), LocalUserConfigDir: localCfg}

	pool := warmpool.New(warmpool.Config{MaxIdle: 4, IdleTTL: 5 * time.Minute})
	defer pool.Close()

	// Turn 1: cold spawn -> parks into WarmPool.
	s1, err := adapter.Start(t.Context(), agent.RunOptions{
		WorkDir:      workDir,
		SessionDir:   sessionDir,
		Prompt:       "first prompt",
		SystemPrompt: "Follow repo rules",
		Model:        "anthropic/claude-sonnet-4-6",
		Mode:         "rpc",
		WarmPool:     pool,
		EnvVars:      map[string]string{"RECORD_DIR": recordDir},
		BatonEnv: agent.BatonRunEnv{
			APIURL:      "http://127.0.0.1:8080",
			RunToken:    piWarmTok1,
			RunID:       "run-1",
			WorkspaceID: "ws-1",
			Scope:       "issue",
		},
		Timeout: 10 * time.Second,
	})
	if err != nil {
		t.Fatalf("Turn 1 Start: %v", err)
	}
	res1, sid1, usages1 := collectWarmSession(t, s1)
	if res1.Outcome != "completed" {
		t.Fatalf("Turn 1 outcome = %+v, want completed", res1)
	}
	if sid1 != "pi-warm-sess-1" {
		t.Fatalf("Turn 1 sessionID = %q, want pi-warm-sess-1", sid1)
	}
	if pool.Len() != 1 {
		t.Fatalf("pool.Len() = %d after Turn 1, want 1", pool.Len())
	}
	if strings.Contains(res1.FinalText, piWarmTok1) {
		t.Fatalf("Turn 1 FinalText leaked token 1: %q", res1.FinalText)
	}
	if len(usages1) == 0 || usages1[len(usages1)-1].InputTokens != 10 || usages1[len(usages1)-1].OutputTokens != 5 {
		t.Fatalf("Turn 1 usage = %+v, want input=10 output=5", usages1)
	}

	// Verify static child env has no BATON_RUN_TOKEN and idle run.env has BATON_RUN_TOKEN scrubbed.
	metaLines := readLines(t, filepath.Join(recordDir, "env_meta.jsonl"))
	if len(metaLines) != 1 {
		t.Fatalf("expected 1 spawned process, got %d", len(metaLines))
	}
	var meta struct {
		PID         int    `json:"pid"`
		EnvFile     string `json:"env_file"`
		StaticToken string `json:"static_token"`
		AgentDir    string `json:"agent_dir"`
	}
	if err := json.Unmarshal([]byte(metaLines[0]), &meta); err != nil {
		t.Fatal(err)
	}
	if meta.StaticToken != "" {
		t.Fatalf("warm child inherited static BATON_RUN_TOKEN=%q; must use BATON_RUN_ENV_FILE only", meta.StaticToken)
	}
	idleVars, err := runenv.ReadFile(meta.EnvFile)
	if err != nil {
		t.Fatalf("read idle run.env: %v", err)
	}
	if idleVars["BATON_RUN_TOKEN"] != "" {
		t.Fatalf("idle run.env did not scrub BATON_RUN_TOKEN: %+v", idleVars)
	}

	// Turn 2: pool hit -> reuses exact PID, rotates token, redacts BOTH tok1 and tok2, reports Turn 2 usage only.
	s2, err := adapter.Start(t.Context(), agent.RunOptions{
		WorkDir:      workDir,
		SessionDir:   sessionDir,
		SessionID:    sid1,
		Prompt:       "second prompt",
		SystemPrompt: "Follow repo rules",
		Model:        "anthropic/claude-sonnet-4-6",
		Mode:         "rpc",
		WarmPool:     pool,
		EnvVars:      map[string]string{"RECORD_DIR": recordDir},
		BatonEnv: agent.BatonRunEnv{
			APIURL:      "http://127.0.0.1:8080",
			RunToken:    piWarmTok2,
			RunID:       "run-2",
			WorkspaceID: "ws-1",
			Scope:       "issue",
		},
		Timeout: 10 * time.Second,
	})
	if err != nil {
		t.Fatalf("Turn 2 Start: %v", err)
	}
	res2, sid2, usages2 := collectWarmSession(t, s2)
	if res2.Outcome != "completed" {
		t.Fatalf("Turn 2 outcome = %+v, want completed", res2)
	}
	if sid2 != sid1 {
		t.Fatalf("Turn 2 sessionID = %q, want %q", sid2, sid1)
	}
	if strings.Contains(res2.FinalText, piWarmTok1) || strings.Contains(res2.FinalText, piWarmTok2) {
		t.Fatalf("Turn 2 FinalText leaked a run token: %q", res2.FinalText)
	}
	if len(usages2) == 0 || usages2[len(usages2)-1].InputTokens != 20 || usages2[len(usages2)-1].OutputTokens != 10 {
		t.Fatalf("Turn 2 usage = %+v, want turn-local input=20 output=10", usages2)
	}

	pids := readLines(t, filepath.Join(recordDir, "pids.txt"))
	if len(pids) != 1 {
		t.Fatalf("expected 1 spawned process across 2 warm turns, got PIDs %v", pids)
	}
	turns := readLines(t, filepath.Join(recordDir, "turns.jsonl"))
	if len(turns) != 2 {
		t.Fatalf("expected 2 turn records, got %d", len(turns))
	}
	var turn2 struct {
		Turn  int    `json:"turn"`
		PID   int    `json:"pid"`
		RunID string `json:"run_id"`
		Token string `json:"token"`
	}
	if err := json.Unmarshal([]byte(turns[1]), &turn2); err != nil {
		t.Fatal(err)
	}
	if turn2.PID != meta.PID || turn2.Turn != 2 || turn2.RunID != "run-2" || turn2.Token != piWarmTok2 {
		t.Fatalf("unexpected Turn 2 record: %+v (want pid=%d turn=2 run=run-2 token=tok2)", turn2, meta.PID)
	}

	// Closing pool must terminate the warm process and delete its temp agent directory.
	if err := pool.Close(); err != nil {
		t.Fatalf("pool.Close(): %v", err)
	}
	waitPiPIDDead(t, meta.PID)
	if _, err := os.Stat(meta.AgentDir); !os.IsNotExist(err) {
		t.Fatalf("expected warm agent dir %q to be removed on Close, stat err=%v", meta.AgentDir, err)
	}
}

func TestPiWarmPoolEvictsOnFingerprintChange(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		mutate func(t *testing.T, opts *agent.RunOptions, localCfg, skillDir string)
	}{
		{
			name: "model",
			mutate: func(_ *testing.T, opts *agent.RunOptions, _, _ string) {
				opts.Model = "openai/gpt-5.4"
			},
		},
		{
			name: "thinking_level",
			mutate: func(_ *testing.T, opts *agent.RunOptions, _, _ string) {
				opts.ThinkingLevel = "high"
			},
		},
		{
			name: "system_prompt",
			mutate: func(_ *testing.T, opts *agent.RunOptions, _, _ string) {
				opts.SystemPrompt = "Different instructions"
			},
		},
		{
			name: "scope",
			mutate: func(_ *testing.T, opts *agent.RunOptions, _, _ string) {
				opts.BatonEnv.Scope = "chat"
			},
		},
		{
			name: "workspace_mcp",
			mutate: func(_ *testing.T, opts *agent.RunOptions, _, _ string) {
				opts.WorkspaceMCP = []protocol.MCPServerConfig{{Name: "docs", Transport: "http", URL: "https://example.test/mcp"}}
			},
		},
		{
			name: "local_mcp_file",
			mutate: func(t *testing.T, _ *agent.RunOptions, localCfg, _ string) {
				writeTestFile(t, localCfg, "mcp.json", `{"mcpServers":{"local":{"type":"http","url":"https://example.test/local"}}}`, 0o600)
			},
		},
		{
			name: "skill_content",
			mutate: func(t *testing.T, _ *agent.RunOptions, _, skillDir string) {
				writeTestFile(t, skillDir, "SKILL.md", "# Updated skill\n", 0o600)
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			recordDir := t.TempDir()
			workDir := t.TempDir()
			sessionDir := t.TempDir()
			localCfg := t.TempDir()
			skillDir := t.TempDir()
			writeTestFile(t, skillDir, "SKILL.md", "# Original skill\n", 0o600)

			adapter := Adapter{BinaryPath: writeFakeWarmPi(t, multiTurnPiRPCScript), LocalUserConfigDir: localCfg}
			pool := warmpool.New(warmpool.Config{MaxIdle: 4, IdleTTL: time.Minute})
			defer pool.Close()

			baseOpts := agent.RunOptions{
				WorkDir:       workDir,
				SessionDir:    sessionDir,
				Prompt:        "turn 1",
				SystemPrompt:  "Original",
				Model:         "anthropic/claude-sonnet-4-6",
				ThinkingLevel: "medium",
				SkillPaths:    []string{skillDir},
				Mode:          "rpc",
				WarmPool:      pool,
				EnvVars:       map[string]string{"RECORD_DIR": recordDir},
				BatonEnv:      agent.BatonRunEnv{APIURL: "http://127.0.0.1:8080", RunToken: piWarmTok1, RunID: "r1", WorkspaceID: "ws-1", Scope: "issue"},
				Timeout:       10 * time.Second,
			}
			s1, err := adapter.Start(t.Context(), baseOpts)
			if err != nil {
				t.Fatalf("Turn 1 Start: %v", err)
			}
			res1, sid1, _ := collectWarmSession(t, s1)
			if res1.Outcome != "completed" {
				t.Fatalf("Turn 1 = %+v", res1)
			}
			pids1 := readLines(t, filepath.Join(recordDir, "pids.txt"))
			oldPID, err := strconv.Atoi(pids1[0])
			if err != nil {
				t.Fatal(err)
			}

			nextOpts := baseOpts
			nextOpts.SessionID = sid1
			nextOpts.Prompt = "turn 2"
			nextOpts.BatonEnv.RunToken = piWarmTok2
			nextOpts.BatonEnv.RunID = "r2"
			tc.mutate(t, &nextOpts, localCfg, skillDir)

			s2, err := adapter.Start(t.Context(), nextOpts)
			if err != nil {
				t.Fatalf("Turn 2 Start: %v", err)
			}
			res2, _, _ := collectWarmSession(t, s2)
			if res2.Outcome != "completed" {
				t.Fatalf("Turn 2 = %+v", res2)
			}
			pids2 := readLines(t, filepath.Join(recordDir, "pids.txt"))
			if len(pids2) != 2 || pids2[0] == pids2[1] {
				t.Fatalf("fingerprint change %q reused old PID: %v", tc.name, pids2)
			}
			waitPiPIDDead(t, oldPID)
		})
	}
}

func TestPiWarmPoolSteerAndCancelGracefulShutdown(t *testing.T) {
	t.Parallel()
	recordDir := t.TempDir()
	workDir := t.TempDir()
	sessionDir := t.TempDir()
	adapter := Adapter{BinaryPath: writeFakeWarmPi(t, multiTurnPiRPCScript), LocalUserConfigDir: t.TempDir()}

	pool := warmpool.New(warmpool.Config{MaxIdle: 4, IdleTTL: time.Minute})
	defer pool.Close()

	// Turn 1: mid-turn steer succeeds and still parks cleanly.
	writeTestFile(t, recordDir, "hold-steer", "1", 0o600)
	s1, err := adapter.Start(t.Context(), agent.RunOptions{
		WorkDir:    workDir,
		SessionDir: sessionDir,
		Prompt:     "turn with steer",
		Mode:       "rpc",
		WarmPool:   pool,
		EnvVars:    map[string]string{"RECORD_DIR": recordDir},
		BatonEnv:   agent.BatonRunEnv{APIURL: "http://127.0.0.1:8080", RunToken: piWarmTok1, RunID: "r1", WorkspaceID: "ws-1"},
		Timeout:    10 * time.Second,
	})
	if err != nil {
		t.Fatalf("Turn 1 Start: %v", err)
	}
	steerable, ok := s1.(agent.SteerableSession)
	if !ok {
		t.Fatalf("expected warm Pi session to implement SteerableSession")
	}
	select {
	case <-steerable.Ready():
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for warm Pi session Ready()")
	}
	if !steerable.IsSteerable() {
		t.Fatal("expected warm Pi session to be steerable after Ready()")
	}
	outcome, steerErr := steerable.Steer(t.Context(), "steer-1", "focus on tests")
	if steerErr != nil || outcome != agent.SteerDelivered {
		t.Fatalf("Steer = (%v, %v), want (SteerDelivered, nil)", outcome, steerErr)
	}
	res1, sid1, _ := collectWarmSession(t, s1)
	if res1.Outcome != "completed" {
		t.Fatalf("Turn 1 = %+v, want completed", res1)
	}
	if pool.Len() != 1 {
		t.Fatalf("pool.Len() = %d after steered warm turn, want 1", pool.Len())
	}
	steers := readLines(t, filepath.Join(recordDir, "steers.txt"))
	if len(steers) != 1 || steers[0] != "focus on tests" {
		t.Fatalf("steers = %v, want [focus on tests]", steers)
	}

	// Turn 2: reuses same PID, gets cancelled gracefully via clear_queue + abort, is NOT re-parked, and exits.
	writeTestFile(t, recordDir, "hold-cancel", "1", 0o600)
	s2, err := adapter.Start(t.Context(), agent.RunOptions{
		WorkDir:    workDir,
		SessionDir: sessionDir,
		SessionID:  sid1,
		Prompt:     "turn to cancel",
		Mode:       "rpc",
		WarmPool:   pool,
		EnvVars:    map[string]string{"RECORD_DIR": recordDir},
		BatonEnv:   agent.BatonRunEnv{APIURL: "http://127.0.0.1:8080", RunToken: piWarmTok2, RunID: "r2", WorkspaceID: "ws-1"},
		Timeout:    10 * time.Second,
	})
	if err != nil {
		t.Fatalf("Turn 2 Start: %v", err)
	}
	steerable2 := s2.(agent.SteerableSession)
	select {
	case <-steerable2.Ready():
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for Turn 2 Ready()")
	}
	s2.Cancel()
	res2, _, _ := collectWarmSession(t, s2)
	if res2.Outcome != "cancelled" {
		t.Fatalf("Turn 2 outcome = %+v, want cancelled", res2)
	}
	if pool.Len() != 0 {
		t.Fatalf("pool.Len() = %d after cancelled turn, want 0", pool.Len())
	}
	pids := readLines(t, filepath.Join(recordDir, "pids.txt"))
	if len(pids) != 1 {
		t.Fatalf("expected Turn 2 to reuse Turn 1 PID before cancel, got %v", pids)
	}
	pid, _ := strconv.Atoi(pids[0])
	waitPiPIDDead(t, pid)
	cancels := readLines(t, filepath.Join(recordDir, "cancels.txt"))
	if len(cancels) != 1 || cancels[0] != "clear=True abort=True" {
		t.Fatalf("cancels = %v, want [clear=True abort=True]", cancels)
	}
}

func TestPiWarmPoolHoldStagingReleaseAndOMPKeyIsolation(t *testing.T) {
	t.Parallel()
	recordDir := t.TempDir()
	workDir := t.TempDir()
	sessionDir := t.TempDir()
	bin := writeFakeWarmPi(t, multiTurnPiRPCScript)
	piAdapter := Adapter{BinaryPath: bin, LocalUserConfigDir: t.TempDir()}
	ompAdapter := NewOMPBase(bin, t.TempDir())

	pool := warmpool.New(warmpool.Config{MaxIdle: 4, IdleTTL: time.Minute})
	defer pool.Close()

	// WarmHold stages the entry without exposing it to pool.Len() until Release(true).
	hold := pool.NewHold()
	s1, err := piAdapter.Start(t.Context(), agent.RunOptions{
		WorkDir:    workDir,
		SessionDir: sessionDir,
		Prompt:     "pi hold turn",
		Mode:       "rpc",
		WarmPool:   pool,
		WarmHold:   hold,
		EnvVars:    map[string]string{"RECORD_DIR": recordDir},
		BatonEnv:   agent.BatonRunEnv{APIURL: "http://127.0.0.1:8080", RunToken: piWarmTok1, RunID: "pi-1", WorkspaceID: "ws-1"},
		Timeout:    10 * time.Second,
	})
	if err != nil {
		t.Fatalf("pi Start: %v", err)
	}
	res1, sid, _ := collectWarmSession(t, s1)
	if res1.Outcome != "completed" {
		t.Fatalf("pi Turn 1 = %+v", res1)
	}
	if pool.Len() != 0 {
		t.Fatalf("pool.Len() = %d while staged in WarmHold, want 0", pool.Len())
	}
	if !hold.Release(true) {
		t.Fatal("hold.Release(true) = false, want true")
	}
	if pool.Len() != 1 {
		t.Fatalf("pool.Len() = %d after hold.Release(true), want 1", pool.Len())
	}

	// OMP using the same sessionID and WarmPool must NOT reuse Pi's entry.
	sOMP, err := ompAdapter.Start(t.Context(), agent.RunOptions{
		WorkDir:    workDir,
		SessionDir: sessionDir,
		SessionID:  sid,
		Prompt:     "omp turn",
		Mode:       "rpc",
		WarmPool:   pool,
		EnvVars:    map[string]string{"RECORD_DIR": recordDir},
		BatonEnv:   agent.BatonRunEnv{APIURL: "http://127.0.0.1:8080", RunToken: piWarmTok2, RunID: "omp-1", WorkspaceID: "ws-1"},
		Timeout:    10 * time.Second,
	})
	if err != nil {
		t.Fatalf("omp Start: %v", err)
	}
	resOMP, _, _ := collectWarmSession(t, sOMP)
	if resOMP.Outcome != "completed" {
		t.Fatalf("omp Turn 1 = %+v", resOMP)
	}
	if pool.Len() != 2 {
		t.Fatalf("pool.Len() = %d after separate pi and omp turns, want 2", pool.Len())
	}
	pids := readLines(t, filepath.Join(recordDir, "pids.txt"))
	if len(pids) != 2 || pids[0] == pids[1] {
		t.Fatalf("expected distinct PIDs for pi and omp, got %v", pids)
	}

	// WarmHold.Release(false) must discard and kill the process instead of parking it.
	discardHold := pool.NewHold()
	sDiscard, err := piAdapter.Start(t.Context(), agent.RunOptions{
		WorkDir:    workDir,
		SessionDir: sessionDir,
		SessionID:  sid,
		Prompt:     "pi discard turn",
		Mode:       "rpc",
		WarmPool:   pool,
		WarmHold:   discardHold,
		EnvVars:    map[string]string{"RECORD_DIR": recordDir},
		BatonEnv:   agent.BatonRunEnv{APIURL: "http://127.0.0.1:8080", RunToken: piWarmTok3, RunID: "pi-2", WorkspaceID: "ws-1"},
		Timeout:    10 * time.Second,
	})
	if err != nil {
		t.Fatalf("pi discard Start: %v", err)
	}
	resDiscard, _, _ := collectWarmSession(t, sDiscard)
	if resDiscard.Outcome != "completed" {
		t.Fatalf("pi discard turn = %+v", resDiscard)
	}
	discardHold.Release(false)
	if pool.Len() != 1 { // only OMP remains
		t.Fatalf("pool.Len() = %d after Release(false), want 1", pool.Len())
	}
	piPID, _ := strconv.Atoi(pids[0])
	waitPiPIDDead(t, piPID)
}

func TestPiWarmPoolBypassWhenEphemeralOrNoSessionDir(t *testing.T) {
	t.Parallel()
	recordDir := t.TempDir()
	adapter := Adapter{BinaryPath: writeFakeWarmPi(t, multiTurnPiRPCScript), LocalUserConfigDir: t.TempDir()}
	pool := warmpool.New(warmpool.Config{MaxIdle: 4, IdleTTL: time.Minute})
	defer pool.Close()

	// Ephemeral workdir must bypass WarmPool.
	s1, err := adapter.Start(t.Context(), agent.RunOptions{
		WorkDir:          t.TempDir(),
		SessionDir:       t.TempDir(),
		EphemeralWorkDir: true,
		Prompt:           "ephemeral turn",
		Mode:             "rpc",
		WarmPool:         pool,
		EnvVars:          map[string]string{"RECORD_DIR": recordDir},
		BatonEnv:         agent.BatonRunEnv{APIURL: "http://127.0.0.1:8080", RunToken: piWarmTok1, RunID: "eph-1", WorkspaceID: "ws-1"},
		Timeout:          10 * time.Second,
	})
	if err != nil {
		t.Fatalf("ephemeral Start: %v", err)
	}
	res1, _, _ := collectWarmSession(t, s1)
	if res1.Outcome != "completed" {
		t.Fatalf("ephemeral outcome = %+v", res1)
	}
	if pool.Len() != 0 {
		t.Fatalf("pool.Len() = %d after ephemeral run, want 0", pool.Len())
	}

	// Missing SessionDir (--no-session) must bypass WarmPool.
	s2, err := adapter.Start(t.Context(), agent.RunOptions{
		WorkDir:  t.TempDir(),
		Prompt:   "no-session turn",
		Mode:     "rpc",
		WarmPool: pool,
		EnvVars:  map[string]string{"RECORD_DIR": recordDir},
		BatonEnv: agent.BatonRunEnv{APIURL: "http://127.0.0.1:8080", RunToken: piWarmTok2, RunID: "nosess-1", WorkspaceID: "ws-1"},
		Timeout:  10 * time.Second,
	})
	if err != nil {
		t.Fatalf("no-session Start: %v", err)
	}
	res2, _, _ := collectWarmSession(t, s2)
	if res2.Outcome != "completed" {
		t.Fatalf("no-session outcome = %+v", res2)
	}
	if pool.Len() != 0 {
		t.Fatalf("pool.Len() = %d after no-session run, want 0", pool.Len())
	}
}

func TestBatonToolsExtensionReadsRotatedRunEnvFileAndFailsClosed(t *testing.T) {
	t.Parallel()
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}

	var mu sync.Mutex
	var gotAuths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gotAuths = append(gotAuths, r.Header.Get("Authorization")+"|"+r.Header.Get("X-Workspace-ID"))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"iss-1","identifier":"BAT-1"}`))
	}))
	defer srv.Close()

	dir := t.TempDir()
	if err := writeExtension(dir); err != nil {
		t.Fatal(err)
	}
	stubDir := filepath.Join(dir, "node_modules", "typebox")
	if err := os.MkdirAll(stubDir, 0o700); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, stubDir, "package.json", `{"name":"typebox","type":"module","main":"index.mjs"}`, 0o600)
	writeTestFile(t, stubDir, "index.mjs", `export const Type = {
  String: (o) => ({ type: "string", ...o }),
  Integer: (o) => ({ type: "integer", ...o }),
  Optional: (x) => ({ optional: true, ...x }),
  Object: (p) => ({ type: "object", properties: p }),
};
`, 0o600)

	envPath := filepath.Join(dir, "run.env")
	runner := writeTestFile(t, dir, "verify-env-file.mjs", `
import { writeFileSync, unlinkSync } from "node:fs";
import init from "./baton-tools.ts";

const tools = new Map();
init({ registerTool: (t) => tools.set(t.name, t) });
const getIssue = tools.get("baton_issue_get");

const envPath = process.env.BATON_RUN_ENV_FILE;
const apiUrl = process.env.TEST_API_URL;

writeFileSync(envPath, "BATON_API_URL=" + apiUrl + "\nBATON_RUN_TOKEN=tok-1\nBATON_WORKSPACE_ID=ws-1\n");
await getIssue.execute("1", { issue: "BAT-1" });

// Rotate token in the same process without restarting.
writeFileSync(envPath, "BATON_API_URL=" + apiUrl + "\nBATON_RUN_TOKEN=tok-2\nBATON_WORKSPACE_ID=ws-2\n");
await getIssue.execute("2", { issue: "BAT-1" });

// Scrubbed idle token must fail closed even though BATON_RUN_TOKEN is set in process.env.
writeFileSync(envPath, "BATON_RUN_TOKEN=\n");
let idleFailed = false;
try {
  await getIssue.execute("3", { issue: "BAT-1" });
} catch {
  idleFailed = true;
}

// Malformed run.env must fail closed.
writeFileSync(envPath, "MALFORMED_LINE_WITHOUT_EQUALS\n");
let malformedFailed = false;
try {
  await getIssue.execute("4", { issue: "BAT-1" });
} catch {
  malformedFailed = true;
}

// Missing run.env must fail closed.
unlinkSync(envPath);
let missingFailed = false;
try {
  await getIssue.execute("5", { issue: "BAT-1" });
} catch {
  missingFailed = true;
}

process.stdout.write(JSON.stringify({ idleFailed, malformedFailed, missingFailed }));
`, 0o600)

	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, nodeBin, "--experimental-strip-types", "--no-warnings", runner)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"BATON_RUN_ENV_FILE="+envPath,
		"BATON_API_URL="+srv.URL,
		"BATON_RUN_TOKEN=stale-static-env-token",
		"BATON_WORKSPACE_ID=ws-static",
		"TEST_API_URL="+srv.URL,
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("node runner failed: %v\n%s", err, out)
	}
	var checks struct {
		IdleFailed      bool `json:"idleFailed"`
		MalformedFailed bool `json:"malformedFailed"`
		MissingFailed   bool `json:"missingFailed"`
	}
	if err := json.Unmarshal(out, &checks); err != nil {
		t.Fatalf("parse runner output %q: %v", out, err)
	}
	if !checks.IdleFailed || !checks.MalformedFailed || !checks.MissingFailed {
		t.Fatalf("expected all fail-closed checks true, got %+v", checks)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(gotAuths) != 2 || gotAuths[0] != "Bearer tok-1|ws-1" || gotAuths[1] != "Bearer tok-2|ws-2" {
		t.Fatalf("observed API auth headers = %v, want [Bearer tok-1|ws-1 Bearer tok-2|ws-2]", gotAuths)
	}
}
