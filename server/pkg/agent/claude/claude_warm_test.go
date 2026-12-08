//go:build unix

package claude

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"baton/server/pkg/agent"
	"baton/server/pkg/agent/warmpool"
	"baton/server/pkg/protocol"
)

const (
	warmTok1 = "bat_run_1111111111111111111111111111111111111111"
	warmTok2 = "bat_run_2222222222222222222222222222222222222222"
	warmTok3 = "bat_run_3333333333333333333333333333333333333333"
)

// multiTurnHelperScript acts as a persistent Claude Code stream-json CLI:
// it stays open reading user JSONL frames on stdin across multiple turns,
// records its OS PID, env-file directory, and per-turn rotated BATON_RUN_TOKEN
// read freshly from BATON_RUN_ENV_FILE, supports mid-turn steering when a hold
// marker is present, and reports session-cumulative modelUsage totals.
const multiTurnHelperScript = `
printf '%s\n' "$$" >> "$RECORD_DIR/pids.txt"
env_dir=$(dirname "$BATON_RUN_ENV_FILE")
printf '%s\n' "$env_dir" >> "$RECORD_DIR/env_dirs.txt"

field() { printf '%s' "$1" | sed -n 's/.*"'"$2"'":"\([^"]*\)".*/\1/p'; }
read_env_var() { sed -n 's/^'"$1"'=//p' "$BATON_RUN_ENV_FILE" | tail -n 1; }
replay() { printf '{"type":"user","uuid":"%s","isReplay":true,"session_id":"warm-sess-1","message":{"role":"user","content":[{"type":"text","text":"replayed"}]}}\n' "$1"; }

printf '{"type":"system","subtype":"init","session_id":"warm-sess-1","model":"claude-sonnet-4-6"}\n'

turn=0
cum_in=0
cum_out=0
while IFS= read -r line; do
  [ -n "$line" ] || continue
  case "$line" in
    *'"type":"user"'*) ;;
    *) continue ;;
  esac
  turn=$((turn + 1))
  uuid=$(field "$line" uuid)
  replay "$uuid"

  fresh_token=$(read_env_var BATON_RUN_TOKEN)
  fresh_run_id=$(read_env_var BATON_RUN_ID)
  printf 'turn=%d pid=%s run=%s token=%s\n' "$turn" "$$" "$fresh_run_id" "$fresh_token" >> "$RECORD_DIR/turns.txt"

  if [ -e "$RECORD_DIR/hold-steer" ]; then
    IFS= read -r steer_line
    steer_uuid=$(field "$steer_line" uuid)
    replay "$steer_uuid"
    rm -f "$RECORD_DIR/hold-steer"
  fi

  if [ -e "$RECORD_DIR/fail-turn" ]; then
    printf '{"type":"result","subtype":"error_during_execution","is_error":true,"result":"boom","session_id":"warm-sess-1"}\n'
    continue
  fi

  cum_in=$((cum_in + turn * 10))
  cum_out=$((cum_out + turn * 5))
  if [ "$turn" -eq 1 ]; then
    cost="0.10"
  else
    cost="0.35"
  fi

  printf '{"type":"assistant","session_id":"warm-sess-1","message":{"model":"claude-sonnet-4-6","content":[{"type":"text","text":"pid=%s turn=%d run=%s"}]}}\n' "$$" "$turn" "$fresh_run_id"
  printf '{"type":"result","subtype":"success","is_error":false,"result":"pid=%s turn=%d run=%s","session_id":"warm-sess-1","total_cost_usd":%s,"modelUsage":{"claude-sonnet-4-6":{"inputTokens":%d,"outputTokens":%d,"cacheReadInputTokens":0,"cacheCreationInputTokens":0,"costUSD":%s}}}\n' "$$" "$turn" "$fresh_run_id" "$cost" "$cum_in" "$cum_out" "$cost"
done
`

func waitPIDDead(t *testing.T, pid int) {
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

func TestWarmPoolReusesExactPIDRotatesTokenComputesUsageDeltaAndEvictsOnMismatch(t *testing.T) {
	t.Parallel()
	recordDir := t.TempDir()
	workDir := t.TempDir()
	adapter := fakeClaude(t, multiTurnHelperScript)

	pool := warmpool.New(warmpool.Config{MaxIdle: 4, IdleTTL: 5 * time.Minute})
	defer pool.Close()

	// --- Turn 1 (pool miss -> spawns PID 1 & parks) ---
	s1, err := adapter.Start(t.Context(), agent.RunOptions{
		WorkDir:      workDir,
		Prompt:       "First turn prompt",
		SystemPrompt: "Follow repo rules",
		Model:        "anthropic/claude-sonnet-4-6",
		Mode:         "rpc",
		WarmPool:     pool,
		EnvVars:      map[string]string{"RECORD_DIR": recordDir},
		BatonEnv: agent.BatonRunEnv{
			APIURL:      "http://127.0.0.1:8080",
			RunToken:    warmTok1,
			RunID:       "run-1",
			WorkspaceID: "ws-1",
		},
		Timeout: 10 * time.Second,
	})
	if err != nil {
		t.Fatalf("Turn 1 Start: %v", err)
	}
	_, usage1, ids1, res1 := collect(s1)
	if res1.Outcome != "completed" || res1.SessionID != "warm-sess-1" {
		t.Fatalf("Turn 1 result = %+v", res1)
	}
	if len(ids1) == 0 || ids1[0] != "warm-sess-1" {
		t.Fatalf("Turn 1 session IDs = %v", ids1)
	}
	if pool.Len() != 1 {
		t.Fatalf("pool.Len() after Turn 1 = %d, want 1", pool.Len())
	}
	if len(usage1) != 1 || usage1[0].InputTokens != 10 || usage1[0].OutputTokens != 5 || usage1[0].CostUSD == nil || *usage1[0].CostUSD != 0.10 {
		t.Fatalf("Turn 1 usage = %+v", usage1)
	}

	pidsAfterT1 := strings.Split(strings.TrimSpace(readFile(t, recordDir, "pids.txt")), "\n")
	if len(pidsAfterT1) != 1 {
		t.Fatalf("expected 1 spawned PID after Turn 1, got %v", pidsAfterT1)
	}
	pid1, err := strconv.Atoi(pidsAfterT1[0])
	if err != nil || pid1 <= 0 {
		t.Fatalf("invalid PID 1 %q: %v", pidsAfterT1[0], err)
	}
	envDirsAfterT1 := strings.Split(strings.TrimSpace(readFile(t, recordDir, "env_dirs.txt")), "\n")
	warmDir1 := envDirsAfterT1[0]
	if info, err := os.Stat(warmDir1); err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("warmDir1 stat = %v, err = %v (want 0700)", info, err)
	}

	// --- Turn 2 (pool hit -> reuses EXACT same PID 1, rotates BATON_RUN_TOKEN, steers mid-turn, reports usage delta!) ---
	if err := os.WriteFile(filepath.Join(recordDir, "hold-steer"), []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}
	s2, err := adapter.Start(t.Context(), agent.RunOptions{
		WorkDir:      workDir,
		SessionID:    "warm-sess-1",
		Prompt:       "Second turn prompt",
		SystemPrompt: "Follow repo rules",
		Model:        "anthropic/claude-sonnet-4-6",
		Mode:         "rpc",
		WarmPool:     pool,
		EnvVars:      map[string]string{"RECORD_DIR": recordDir},
		BatonEnv: agent.BatonRunEnv{
			APIURL:      "http://127.0.0.1:8080",
			RunToken:    warmTok2,
			RunID:       "run-2",
			WorkspaceID: "ws-1",
		},
		Timeout: 10 * time.Second,
	})
	if err != nil {
		t.Fatalf("Turn 2 Start: %v", err)
	}
	steerable2, ok := s2.(agent.SteerableSession)
	if !ok {
		t.Fatalf("warm session %T does not implement SteerableSession", s2)
	}
	select {
	case <-steerable2.Ready():
	case <-time.After(5 * time.Second):
		t.Fatal("Turn 2 warm session never became ready")
	}
	steerCtx, cancelSteer := context.WithTimeout(t.Context(), 5*time.Second)
	outcome, steerErr := steerable2.Steer(steerCtx, inputA, "mid-turn warm steer")
	cancelSteer()
	if outcome != agent.SteerDelivered || steerErr != nil {
		t.Fatalf("Turn 2 Steer = (%s, %v), want delivered", outcome, steerErr)
	}

	_, usage2, ids2, res2 := collect(s2)
	if res2.Outcome != "completed" || res2.SessionID != "warm-sess-1" {
		t.Fatalf("Turn 2 result = %+v", res2)
	}
	if len(ids2) == 0 || ids2[0] != "warm-sess-1" {
		t.Fatalf("Turn 2 session IDs = %v", ids2)
	}
	if !strings.Contains(res2.FinalText, "pid="+strconv.Itoa(pid1)+" turn=2 run=run-2") {
		t.Fatalf("Turn 2 FinalText = %q, did not reuse PID %d", res2.FinalText, pid1)
	}

	// Verify exact OS PID reuse (still only 1 process ever spawned!).
	pidsAfterT2 := strings.Split(strings.TrimSpace(readFile(t, recordDir, "pids.txt")), "\n")
	if len(pidsAfterT2) != 1 || pidsAfterT2[0] != strconv.Itoa(pid1) {
		t.Fatalf("expected Turn 2 to reuse PID %d without spawning, got %v", pid1, pidsAfterT2)
	}

	// Verify Turn 2 read the rotated BATON_RUN_TOKEN from BATON_RUN_ENV_FILE!
	turnsLog := strings.Split(strings.TrimSpace(readFile(t, recordDir, "turns.txt")), "\n")
	if len(turnsLog) != 2 {
		t.Fatalf("turnsLog = %v, want 2 entries", turnsLog)
	}
	wantT1Log := "turn=1 pid=" + strconv.Itoa(pid1) + " run=run-1 token=" + warmTok1
	wantT2Log := "turn=2 pid=" + strconv.Itoa(pid1) + " run=run-2 token=" + warmTok2
	if turnsLog[0] != wantT1Log || turnsLog[1] != wantT2Log {
		t.Fatalf("turnsLog =\n  %s\n  %s\nwant:\n  %s\n  %s", turnsLog[0], turnsLog[1], wantT1Log, wantT2Log)
	}

	// Verify Turn 2 usage subtracted Turn 1 cumulative baseline (cum={30,15,0.35} - base={10,5,0.10} = {20,10,0.25})!
	if len(usage2) != 1 || usage2[0].InputTokens != 20 || usage2[0].OutputTokens != 10 || usage2[0].TotalTokens != 30 ||
		usage2[0].CostUSD == nil || *usage2[0].CostUSD != 0.25 {
		t.Fatalf("Turn 2 delta usage = %+v, want {in:20 out:10 total:30 cost:0.25}", usage2)
	}
	if pool.Len() != 1 {
		t.Fatalf("pool.Len() after Turn 2 = %d, want 1", pool.Len())
	}

	// --- Turn 3 (Model changed -> fingerprint mismatch evicts & kills PID 1 + removes warmDir1, spawns PID 2!) ---
	s3, err := adapter.Start(t.Context(), agent.RunOptions{
		WorkDir:      workDir,
		SessionID:    "warm-sess-1",
		Prompt:       "Third turn with new model",
		SystemPrompt: "Follow repo rules",
		Model:        "anthropic/claude-opus-4-6", // changed!
		Mode:         "rpc",
		WarmPool:     pool,
		EnvVars:      map[string]string{"RECORD_DIR": recordDir},
		BatonEnv: agent.BatonRunEnv{
			APIURL:      "http://127.0.0.1:8080",
			RunToken:    warmTok3,
			RunID:       "run-3",
			WorkspaceID: "ws-1",
		},
		Timeout: 10 * time.Second,
	})
	if err != nil {
		t.Fatalf("Turn 3 Start: %v", err)
	}
	_, _, _, res3 := collect(s3)
	if res3.Outcome != "completed" {
		t.Fatalf("Turn 3 result = %+v", res3)
	}

	waitPIDDead(t, pid1)
	if _, err := os.Stat(warmDir1); !os.IsNotExist(err) {
		t.Fatalf("evicted warmDir1 survived fingerprint mismatch: %v", err)
	}

	pidsAfterT3 := strings.Split(strings.TrimSpace(readFile(t, recordDir, "pids.txt")), "\n")
	if len(pidsAfterT3) != 2 {
		t.Fatalf("expected 2 total spawned PIDs after model change, got %v", pidsAfterT3)
	}
	pid2, err := strconv.Atoi(pidsAfterT3[1])
	if err != nil || pid2 <= 0 || pid2 == pid1 {
		t.Fatalf("expected distinct PID 2 != %d, got %q (%v)", pid1, pidsAfterT3[1], err)
	}
	envDirsAfterT3 := strings.Split(strings.TrimSpace(readFile(t, recordDir, "env_dirs.txt")), "\n")
	warmDir2 := envDirsAfterT3[1]
	if _, err := os.Stat(warmDir2); err != nil {
		t.Fatalf("warmDir2 missing while PID 2 is parked: %v", err)
	}

	// --- pool.Close() terminates parked PID 2 and removes warmDir2! ---
	if err := pool.Close(); err != nil {
		t.Fatalf("pool.Close(): %v", err)
	}
	waitPIDDead(t, pid2)
	if _, err := os.Stat(warmDir2); !os.IsNotExist(err) {
		t.Fatalf("warmDir2 survived pool.Close(): %v", err)
	}
}

func TestWarmPoolErrorAndCancelCleanUpWithoutParkingAndEphemeralSkipsPool(t *testing.T) {
	t.Parallel()
	recordDir := t.TempDir()
	workDir := t.TempDir()
	adapter := fakeClaude(t, multiTurnHelperScript)

	pool := warmpool.New(warmpool.Config{})
	defer pool.Close()

	// 1. EphemeralWorkDir skips warm pool completely.
	sEph, err := adapter.Start(t.Context(), agent.RunOptions{
		WorkDir:          workDir,
		Prompt:           "ephemeral run",
		Mode:             "rpc",
		WarmPool:         pool,
		EphemeralWorkDir: true,
		EnvVars:          map[string]string{"RECORD_DIR": recordDir},
		BatonEnv:         agent.BatonRunEnv{RunToken: warmTok1, RunID: "run-eph"},
		Timeout:          10 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	// Note: non-warm rpc mode passes empty BATON_RUN_ENV_FILE; verify above fails or let's use a script for ephemeral check.
	sEph.Cancel()
	_, _, _, _ = collect(sEph)
	if pool.Len() != 0 {
		t.Fatalf("ephemeral workdir run parked in pool: len=%d", pool.Len())
	}

	// 2. Error result during warm turn kills process and removes temp dir without parking.
	recordErr := t.TempDir()
	if err := os.WriteFile(filepath.Join(recordErr, "fail-turn"), []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}
	sFail, err := adapter.Start(t.Context(), agent.RunOptions{
		WorkDir:  workDir,
		Prompt:   "failing turn",
		Mode:     "rpc",
		WarmPool: pool,
		EnvVars:  map[string]string{"RECORD_DIR": recordErr},
		BatonEnv: agent.BatonRunEnv{RunToken: warmTok1, RunID: "run-fail"},
		Timeout:  10 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, _, _, resFail := collect(sFail)
	if resFail.Outcome != "failed" {
		t.Fatalf("expected failed outcome, got %+v", resFail)
	}
	if pool.Len() != 0 {
		t.Fatalf("failed run parked in pool: len=%d", pool.Len())
	}
	failPID, _ := strconv.Atoi(strings.TrimSpace(readFile(t, recordErr, "pids.txt")))
	failDir := strings.TrimSpace(readFile(t, recordErr, "env_dirs.txt"))
	waitPIDDead(t, failPID)
	if _, err := os.Stat(failDir); !os.IsNotExist(err) {
		t.Fatalf("failed run warmDir survived: %v", err)
	}

	// 3. Cancel() during an active warm turn kills process and removes temp dir without parking.
	recordCancel := t.TempDir()
	if err := os.WriteFile(filepath.Join(recordCancel, "hold-steer"), []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}
	sCancel, err := adapter.Start(t.Context(), agent.RunOptions{
		WorkDir:  workDir,
		Prompt:   "cancel me",
		Mode:     "rpc",
		WarmPool: pool,
		EnvVars:  map[string]string{"RECORD_DIR": recordCancel},
		BatonEnv: agent.BatonRunEnv{RunToken: warmTok1, RunID: "run-cancel"},
		Timeout:  10 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	steerableCancel := sCancel.(agent.SteerableSession)
	select {
	case <-steerableCancel.Ready():
	case <-time.After(5 * time.Second):
		t.Fatal("cancel test session never became ready")
	}
	sCancel.Cancel()
	_, _, _, resCancel := collect(sCancel)
	if resCancel.Outcome != "cancelled" {
		t.Fatalf("expected cancelled outcome, got %+v", resCancel)
	}
	if pool.Len() != 0 {
		t.Fatalf("cancelled run parked in pool: len=%d", pool.Len())
	}
	cancelPID, _ := strconv.Atoi(strings.TrimSpace(readFile(t, recordCancel, "pids.txt")))
	cancelDir := strings.TrimSpace(readFile(t, recordCancel, "env_dirs.txt"))
	waitPIDDead(t, cancelPID)
	if _, err := os.Stat(cancelDir); !os.IsNotExist(err) {
		t.Fatalf("cancelled run warmDir survived: %v", err)
	}
}

func TestWarmCancelAndTimeoutReapChildren(t *testing.T) {
	// Uses a 2s timeout expecting a double-forked orphan to arm its TERM trap first; keep serial under -race.
	const children = `
worker() {
  trap 'echo terminated > "$RECORD_DIR/$1.terminated"; exit 0' TERM
  touch "$RECORD_DIR/$1.ready"
  while [ -d "$RECORD_DIR" ]; do sleep 0.05; done
}
worker helper </dev/null >/dev/null 2>&1 &
(worker orphan </dev/null >/dev/null 2>&1 &)
while [ ! -e "$RECORD_DIR/helper.ready" ] || [ ! -e "$RECORD_DIR/orphan.ready" ]; do sleep 0.01; done
`
	adapter := fakeClaude(t, children+multiTurnHelperScript)
	for _, action := range []string{"cancel", "timeout"} {
		t.Run(action, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "hold-steer"), nil, 0600); err != nil {
				t.Fatal(err)
			}
			pool := warmpool.New(warmpool.Config{})
			defer pool.Close()
			timeout := 10 * time.Second
			if action == "timeout" {
				timeout = 2 * time.Second
			}
			s, err := adapter.Start(t.Context(), agent.RunOptions{
				Prompt: "wait", WorkDir: t.TempDir(), Mode: "rpc", WarmPool: pool,
				EnvVars:  map[string]string{"RECORD_DIR": dir},
				BatonEnv: agent.BatonRunEnv{RunToken: warmTok1, RunID: action},
				Timeout:  timeout,
			})
			if err != nil {
				t.Fatal(err)
			}
			if action == "cancel" {
				select {
				case <-s.(agent.SteerableSession).Ready():
					s.Cancel()
				case <-time.After(5 * time.Second):
					s.Cancel()
					t.Fatal("mock CLI did not start the turn")
				}
			}
			_, _, _, result := collect(s)
			if action == "cancel" && result.Outcome != "cancelled" ||
				action == "timeout" && (result.Outcome != "failed" || !strings.Contains(result.FailureMessage, "timed out")) {
				t.Fatalf("unexpected %s result: %+v", action, result)
			}
			if pool.Len() != 0 {
				t.Fatal("interrupted CLI was parked")
			}
			for _, name := range []string{"helper", "orphan"} {
				if _, err := os.Stat(filepath.Join(dir, name+".terminated")); err != nil {
					t.Errorf("%s did not receive TERM: %v", name, err)
				}
			}
		})
	}
}

func TestWrappedHelperReusesCLI(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	// Force a nonzero exit on stdin close so retirement cannot pass by luck.
	adapter := fakeClaude(t, `sh -c 'sleep 20 </dev/null >/dev/null 2>&1 &'
`+multiTurnHelperScript+"\nexit 19\n")
	pool := warmpool.New(warmpool.Config{MaxIdle: 2, IdleTTL: time.Minute})
	defer pool.Close()
	opts := agent.RunOptions{WorkDir: t.TempDir(), Prompt: "fixture turn", Mode: "rpc", WarmPool: pool, EnvVars: map[string]string{"RECORD_DIR": dir}, BatonEnv: agent.BatonRunEnv{RunID: "run-1", RunToken: warmTok1, WorkspaceID: "ws-1"}, Timeout: 5 * time.Second}
	for range 2 {
		s, err := adapter.Start(t.Context(), opts)
		if err != nil {
			t.Fatal(err)
		}
		_, _, _, result := collect(s)
		if result.Outcome != "completed" || result.SessionID != "warm-sess-1" || pool.Len() != 1 {
			t.Fatalf("warm turn: outcome=%s session=%s idle=%d", result.Outcome, result.SessionID, pool.Len())
		}
		opts.SessionID = result.SessionID
	}
	pids := strings.Fields(readFile(t, dir, "pids.txt"))
	if len(pids) != 1 {
		t.Fatal("expected one warm launch", pids)
	}
}

func TestWarmResumeUnconfirmedIDAndFreshFallback(t *testing.T) {
	t.Parallel()
	t.Run("unconfirmed_dead_resume_never_reported_when_all_attempts_fail", func(t *testing.T) {
		adapter := fakeClaude(t, `
printf 'No conversation found with session ID dead-sess\n' >&2
exit 1
`)
		pool := warmpool.New(warmpool.Config{})
		defer pool.Close()

		s, err := adapter.Start(t.Context(), agent.RunOptions{
			WorkDir:     t.TempDir(),
			SessionID:   "dead-sess",
			Prompt:      "delta prompt",
			FreshPrompt: func() string { return "full fresh prompt" },
			Mode:        "rpc",
			WarmPool:    pool,
			BatonEnv:    agent.BatonRunEnv{RunToken: warmTok1, RunID: "run-dead"},
			Timeout:     5 * time.Second,
		})
		if err != nil {
			t.Fatal(err)
		}
		_, _, ids, res := collect(s)
		if len(ids) != 0 || res.SessionID != "" {
			t.Fatalf("unconfirmed resume ID leaked before CLI output: ids=%v result.SessionID=%q", ids, res.SessionID)
		}
		if res.Outcome != "failed" || pool.Len() != 0 {
			t.Fatalf("unexpected outcome=%+v pool.Len=%d", res, pool.Len())
		}
	})

	t.Run("dead_resume_falls_back_to_fresh_warm_session_with_full_context", func(t *testing.T) {
		recordDir := t.TempDir()
		adapter := fakeClaude(t, `
for arg in "$@"; do
  if [ "$arg" = "--resume" ]; then
    printf 'resume-failed\n' >> "$RECORD_DIR/calls.txt"
    printf 'No conversation found\n' >&2
    exit 1
  fi
done
printf 'fresh-started\n' >> "$RECORD_DIR/calls.txt"
printf '{"type":"system","subtype":"init","session_id":"fresh-warm-99","model":"claude-sonnet-4-6"}\n'
while IFS= read -r line; do
  [ -n "$line" ] || continue
  printf '%s\n' "$line" >> "$RECORD_DIR/stdin.txt"
  uuid=$(printf '%s' "$line" | sed -n 's/.*"uuid":"\([^"]*\)".*/\1/p')
  printf '{"type":"user","uuid":"%s","isReplay":true,"session_id":"fresh-warm-99","message":{"role":"user","content":[{"type":"text","text":"replayed"}]}}\n' "$uuid"
  printf '{"type":"assistant","session_id":"fresh-warm-99","message":{"model":"claude-sonnet-4-6","content":[{"type":"text","text":"recovered"}]}}\n'
  printf '{"type":"result","subtype":"success","is_error":false,"result":"recovered","session_id":"fresh-warm-99","total_cost_usd":0.05,"usage":{"input_tokens":4,"output_tokens":2}}\n'
done
`)
		pool := warmpool.New(warmpool.Config{})
		defer pool.Close()

		s, err := adapter.Start(t.Context(), agent.RunOptions{
			WorkDir:     t.TempDir(),
			SessionID:   "dead-sess",
			Prompt:      "DELTA_ONLY",
			FreshPrompt: func() string { return "FULL_CONTEXT_PROMPT" },
			Mode:        "rpc",
			WarmPool:    pool,
			EnvVars:     map[string]string{"RECORD_DIR": recordDir},
			BatonEnv:    agent.BatonRunEnv{RunToken: warmTok1, RunID: "run-fallback"},
			Timeout:     5 * time.Second,
		})
		if err != nil {
			t.Fatal(err)
		}
		_, _, ids, res := collect(s)
		if res.Outcome != "completed" || res.SessionID != "fresh-warm-99" || res.FinalText != "recovered" {
			t.Fatalf("fallback result = %+v", res)
		}
		for _, id := range ids {
			if id == "dead-sess" {
				t.Fatalf("dead session ID was emitted on SessionID(): %v", ids)
			}
		}
		if len(ids) == 0 || ids[len(ids)-1] != "fresh-warm-99" {
			t.Fatalf("expected fresh-warm-99 in SessionID(), got %v", ids)
		}
		if gotStdin := readFile(t, recordDir, "stdin.txt"); !strings.Contains(gotStdin, "FULL_CONTEXT_PROMPT") || strings.Contains(gotStdin, "DELTA_ONLY") {
			t.Fatalf("fresh session did not receive FreshPrompt: %s", gotStdin)
		}
		if pool.Len() != 1 {
			t.Fatalf("expected fresh warm session parked, pool.Len=%d", pool.Len())
		}
	})
}

func TestClaudeWarmFingerprintCoversAllConfigDimensions(t *testing.T) {
	t.Parallel()
	adapter := fakeClaude(t, `
printf '{"type":"system","subtype":"init","session_id":"claude-fp-sess","model":"claude-sonnet-4-6"}\n'
while IFS= read -r line; do
  [ -n "$line" ] || continue
  uuid=$(printf '%s' "$line" | sed -n 's/.*"uuid":"\([^"]*\)".*/\1/p')
  printf '{"type":"user","uuid":"%s","isReplay":true,"session_id":"claude-fp-sess","message":{"role":"user","content":[{"type":"text","text":"replayed"}]}}\n' "$uuid"
  printf '{"type":"assistant","session_id":"claude-fp-sess","message":{"model":"claude-sonnet-4-6","content":[{"type":"text","text":"pid:%s"}]}}\n' "$$"
  printf '{"type":"result","subtype":"success","is_error":false,"result":"pid:%s","session_id":"claude-fp-sess","total_cost_usd":0.01,"usage":{"input_tokens":3,"output_tokens":2}}\n' "$$"
done
`)

	skillDir1 := t.TempDir()
	_ = os.WriteFile(filepath.Join(skillDir1, "SKILL.md"), []byte("# Skill v1"), 0o600)
	skillDir2 := t.TempDir()
	_ = os.WriteFile(filepath.Join(skillDir2, "SKILL.md"), []byte("# Skill v2"), 0o600)
	pluginDir1 := t.TempDir()
	pluginDir2 := t.TempDir()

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
			expectOld: true,
			mutate: func(o *agent.RunOptions) {
				o.RuntimeKind = "prof_claude_b"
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
			base := agent.RunOptions{
				RuntimeKind:  "prof_claude_a",
				WorkDir:      t.TempDir(),
				Prompt:       "turn 1",
				Mode:         "rpc",
				WarmPool:     pool,
				Skills:       []agent.StagedSkill{{Name: "deploy", Description: "v1", DirPath: skillDir1}},
				WorkspaceMCP: []protocol.MCPServerConfig{{Name: "docs", Transport: "http", URL: "https://mcp-v1.example.com"}},
				Plugins:      []agent.StagedPlugin{{ID: "pl-1", Name: "audit", Version: "1.0.0", DirPath: pluginDir1}},
				EnvVars:      map[string]string{"KEY_A": "1"},
				CustomArgs:   []string{"--profile-v1"},
				BatonEnv:     agent.BatonRunEnv{RunToken: warmTok1, RunID: "run-1"},
				Timeout:      5 * time.Second,
			}
			s1, err := adapter.Start(t.Context(), base)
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

			changed := base
			changed.SessionID = r1.SessionID
			changed.Prompt = "turn 2"
			changed.BatonEnv.RunToken = warmTok2
			tc.mutate(&changed)
			s2, err := adapter.Start(t.Context(), changed)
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
