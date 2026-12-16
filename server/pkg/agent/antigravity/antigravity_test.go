//go:build unix

package antigravity

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"baton/server/pkg/agent"
	"baton/server/pkg/agent/internal/cliproc"
	"baton/server/pkg/protocol"
)

func writeFakeCLI(t *testing.T, script string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "agy")
	if err := os.WriteFile(path, []byte("#!/bin/sh\nset -eu\n"+script+"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestCustomArgsCannotOverrideManagedFlags(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{
		{"--dangerously-skip-permissions"},
		{"--output-format", "text"},
		{"--input-format", "stream-json"},
		{"--resume", "conv-1"},
		{"-r", "conv-1"},
		{"--print", "hi"},
		{"-p", "hi"},
		{"--model", "other"},
		{"--effort", "max"},
	} {
		_, err := Adapter{BinaryPath: "/nonexistent/agy"}.Start(t.Context(), agent.RunOptions{
			WorkDir:    t.TempDir(),
			Prompt:     "p",
			CustomArgs: args,
		})
		if err == nil || !strings.HasPrefix(err.Error(), "invalid args:") || agent.ClassifyFailure(err.Error()) != agent.FailurePermanent {
			t.Errorf("custom args %q: err = %v", args, err)
		}
	}
	if err := managedFlags.Validate([]string{"--print-timeout", "30s"}); err != nil {
		t.Fatalf("ordinary custom args rejected: %v", err)
	}
}

func TestCredentialsNeverEnterArgv(t *testing.T) {
	t.Parallel()
	_, err := Adapter{BinaryPath: "/nonexistent/agy"}.Start(t.Context(), agent.RunOptions{
		WorkDir: t.TempDir(),
		Prompt:  "p",
		Model:   "model-hunter22",
		EnvVars: map[string]string{"API_TOKEN": "model-hunter22"},
	})
	if err == nil || err.Error() != "Antigravity argument contains a credential" {
		t.Fatalf("err = %v", err)
	}
}

func TestProbeStartStreamAndRedaction(t *testing.T) {
	t.Parallel()
	workDir := t.TempDir()
	argsFile := filepath.Join(workDir, "args.txt")
	binary := writeFakeCLI(t, `
if [ "$1" = "--version" ]; then
  echo "1.5.20"
  exit 0
fi
printf '%s\n' "$@" > "`+argsFile+`"
cat <<'JSON'
{"event":"init","conversation_id":"conv-123","init":{"model":"gemini-4-neon-high"}}
{"event":"step_update","step_update":{"conversation_id":"conv-123","step_index":0,"state":"DONE","step_type":"user_input"}}
{"event":"step_update","step_update":{"conversation_id":"conv-123","step_index":1,"state":"ACTIVE","step_type":"agent_response","thinking_delta":"plan secret-","text_delta":"Hel"}}
{"event":"step_update","step_update":{"conversation_id":"conv-123","step_index":1,"state":"DONE","step_type":"agent_response","thinking_delta":"val","text_delta":"lo secret-val"}}
{"event":"step_update","step_update":{"conversation_id":"conv-123","step_index":2,"state":"ACTIVE","step_type":"tool","tool_name":"run_command","tool_info":{"name":"run_command","parameters":{"CommandLine":"echo hi"}}}}
{"event":"step_update","step_update":{"conversation_id":"conv-123","step_index":2,"state":"DONE","step_type":"tool","tool_name":"run_command","tool_info":{"name":"run_command","parameters":{"CommandLine":"echo hi"},"output":"hi\n"}}}
{"event":"step_update","step_update":{"conversation_id":"conv-123","step_index":3,"state":"ACTIVE","step_type":"agent_response","text_delta":"Done"}}
{"event":"step_update","step_update":{"conversation_id":"conv-123","step_index":3,"state":"DONE","step_type":"agent_response","text_delta":"!"}}
{"event":"result","result":{"conversation_id":"conv-123","status":"SUCCESS","response":"Done!","usage":{"input_tokens":100,"output_tokens":20,"thinking_tokens":10,"cache_read_tokens":50,"total_tokens":170}}}
JSON
`)

	adapter := Adapter{BinaryPath: binary}
	probe, err := adapter.Probe(t.Context())
	if err != nil || !probe.Available || probe.CLIKind != agent.KindAntigravity || probe.Version != "1.5.20" {
		t.Fatalf("probe = %+v, %v", probe, err)
	}

	session, err := adapter.Start(t.Context(), agent.RunOptions{
		WorkDir:       workDir,
		Prompt:        "do work",
		Model:         "gemini-4-neon-high",
		ThinkingLevel: "high",
		SessionID:     "prev-conv",
		EnvVars:       map[string]string{"MY_SECRET": "secret-val"},
		CustomArgs:    []string{"--print-timeout", "60s"},
	})
	if err != nil {
		t.Fatal(err)
	}

	var events []agent.Event
	var usages []protocol.UsageSnapshot
	var sessions []string
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		evCh, usCh, sidCh := session.Events(), session.Usage(), session.SessionID()
		for evCh != nil || usCh != nil || sidCh != nil {
			select {
			case ev, ok := <-evCh:
				if !ok {
					evCh = nil
					continue
				}
				events = append(events, ev)
			case u, ok := <-usCh:
				if !ok {
					usCh = nil
					continue
				}
				usages = append(usages, u)
			case sid, ok := <-sidCh:
				if !ok {
					sidCh = nil
					continue
				}
				sessions = append(sessions, sid)
			}
		}
	}()
	<-drained

	result, err := session.Wait()
	if err != nil {
		t.Fatal(err)
	}
	if result.Outcome != "completed" || result.SessionID != "conv-123" || result.FinalText != "Done!" {
		t.Fatalf("result = %+v", result)
	}
	if len(sessions) == 0 || sessions[0] != "conv-123" {
		t.Fatalf("sessions = %v", sessions)
	}
	if len(usages) != 1 || usages[0].Provider != "antigravity" || usages[0].Model != "gemini-4-neon-high" ||
		usages[0].InputTokens != 100 || usages[0].OutputTokens != 20 || usages[0].CacheReadTokens != 50 || usages[0].TotalTokens != 170 {
		t.Fatalf("usages = %+v", usages)
	}
	for _, ev := range events {
		if strings.Contains(string(ev.Payload), "secret-val") {
			t.Fatalf("secret leaked in event %s: %s", ev.Kind, ev.Payload)
		}
	}

	rawArgs, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatal(err)
	}
	gotArgs := strings.Split(strings.TrimSuffix(string(rawArgs), "\n"), "\n")
	wantArgs := []string{
		"--output-format", "stream-json",
		"--dangerously-skip-permissions",
		"--model", "gemini-4-neon-high",
		"--effort", "high",
		"--resume", "prev-conv",
		"--print-timeout", "60s",
		"--print=do work",
	}
	if !slices.Equal(gotArgs, wantArgs) {
		t.Fatalf("args = %q, want %q", gotArgs, wantArgs)
	}
}

func TestStreamErrorReturnsFailure(t *testing.T) {
	t.Parallel()
	binary := writeFakeCLI(t, `
cat <<'JSON'
{"event":"result","result":{"conversation_id":"","status":"ERROR","response":"","error":"invalid model selection: unknown model","finished_reason":"error"}}
JSON
exit 1
`)
	session, err := Adapter{BinaryPath: binary}.Start(t.Context(), agent.RunOptions{
		WorkDir: t.TempDir(),
		Prompt:  "hi",
	})
	if err != nil {
		t.Fatal(err)
	}
	result, err := cliproc.Drain(session)
	if err != nil {
		t.Fatal(err)
	}
	if result.Outcome != "failed" || result.FailureKind != agent.FailurePermanent || !strings.Contains(result.FailureMessage, "invalid model selection") {
		t.Fatalf("result = %+v", result)
	}
}

func TestListModelsProviderStatusAndDraft(t *testing.T) {
	t.Parallel()
	binary := writeFakeCLI(t, `
if [ "$1" = "models" ]; then
  echo "Fetching available models..."
  printf 'gemini-4-neon-high\tGemini 4 Neon (High)\n'
  printf 'gemini-3.8-flash-low\tGemini 3.8 Flash (Low)\n'
  exit 0
fi
for arg in "$@"; do
  if [ "$arg" = "--dangerously-skip-permissions" ]; then
    exit 9
  fi
done
cat <<'JSON'
{"event":"result","result":{"conversation_id":"draft-1","status":"SUCCESS","response":"{\"name\":\"Reviewer\",\"description\":\"Reviews PRs\",\"instructions\":\"Check diffs\",\"suggested_skill_ids\":[]}"}}
JSON
`)

	adapter := Adapter{BinaryPath: binary}
	models, err := adapter.ListModels(t.Context(), agent.ListModelsOptions{Timeout: 5 * time.Second})
	if err != nil || len(models.Models) != 2 {
		t.Fatalf("ListModels = %+v, %v", models, err)
	}
	if models.Models[0].ID != "gemini-4-neon-high" || models.Models[0].Name != "Gemini 4 Neon (High)" || models.Models[0].Provider != "antigravity" {
		t.Fatalf("first model = %+v", models.Models[0])
	}

	status, err := adapter.ProviderStatus(t.Context(), agent.ProviderStatusOptions{Timeout: 5 * time.Second})
	if err != nil || len(status.Providers) != 1 || status.Providers[0].Status != "ready" || status.Providers[0].ModelCount != 2 {
		t.Fatalf("ProviderStatus = %+v, %v", status, err)
	}

	draft, err := adapter.GenerateDraft(t.Context(), agent.GenerateOptions{Prompt: "Build a reviewer", Timeout: 5 * time.Second})
	if err != nil || draft.Name != "Reviewer" {
		t.Fatalf("GenerateDraft = %+v, %v", draft, err)
	}
}

func TestProviderStatusNotReadyWhenUnauthenticated(t *testing.T) {
	t.Parallel()
	binary := writeFakeCLI(t, `
echo "Error: not logged in (HTTP 401)" >&2
exit 1
`)
	status, err := Adapter{BinaryPath: binary}.ProviderStatus(t.Context(), agent.ProviderStatusOptions{Timeout: 5 * time.Second})
	if err != nil || len(status.Providers) != 1 {
		t.Fatalf("ProviderStatus = %+v, %v", status, err)
	}
	if status.Providers[0].Status != "not_ready" || status.Providers[0].Reason != "credentials_not_configured" {
		t.Fatalf("provider = %+v", status.Providers[0])
	}
}

func TestAntigravityHookRelaySteerableSession(t *testing.T) {
	t.Parallel()
	workDir := t.TempDir()
	hookReplyPath := filepath.Join(t.TempDir(), "agy_hook_reply.json")

	fakeBaton := filepath.Join(t.TempDir(), "baton")
	batonScript := `#!/usr/bin/env python3
import json, os, sys, urllib.request
url = os.environ.get("BATON_HOOK_RELAY_URL", "")
tok = os.environ.get("BATON_HOOK_RELAY_TOKEN", "")
raw = sys.stdin.read().strip()
payload = json.loads(raw) if raw else {}
req = urllib.request.Request(
    url,
    data=json.dumps({"event": "PreInvocation", "conversation_id": payload.get("conversationId", "")}).encode("utf-8"),
    headers={"Authorization": "Bearer " + tok, "Content-Type": "application/json"},
    method="POST",
)
with urllib.request.urlopen(req, timeout=3) as resp:
    sys.stdout.write(resp.read().decode("utf-8") + "\n")
`
	if err := os.WriteFile(fakeBaton, []byte(batonScript), 0o700); err != nil {
		t.Fatal(err)
	}

	fakeAgy := filepath.Join(t.TempDir(), "agy")
	agyScript := `#!/usr/bin/env python3
import json, subprocess, sys, time

sys.stdout.write(json.dumps({"event": "init", "conversation_id": "agy-conv-1", "init": {"model": "m"}}) + "\n")
sys.stdout.flush()

with open(".agents/hooks.json", "r", encoding="utf-8") as f:
    hooks = json.load(f)
cmd = hooks["baton-steering"]["PreInvocation"][0]["command"]

reply = "{}"
deadline = time.time() + 3.0
while time.time() < deadline:
    proc = subprocess.run(
        ["/bin/sh", "-c", cmd],
        input=json.dumps({"conversationId": "agy-conv-1"}),
        text=True,
        capture_output=True,
    )
    cand = proc.stdout.strip()
    if "injectSteps" in cand:
        reply = cand
        break
    time.sleep(0.03)

with open("` + hookReplyPath + `", "w", encoding="utf-8") as f:
    f.write(reply)

sys.stdout.write(json.dumps({"event": "result", "result": {"conversation_id": "agy-conv-1", "status": "SUCCESS", "response": "Steered ok"}}) + "\n")
sys.stdout.flush()
`
	if err := os.WriteFile(fakeAgy, []byte(agyScript), 0o700); err != nil {
		t.Fatal(err)
	}

	sess, err := Adapter{BinaryPath: fakeAgy}.Start(t.Context(), agent.RunOptions{
		WorkDir:      workDir,
		Prompt:       "start task",
		SystemPrompt: "Follow repo rules.",
		BatonEnv:     agent.BatonRunEnv{CLIPath: fakeBaton, RunToken: "bat_run_agy_tok"},
		Timeout:      10 * time.Second,
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	steerable, ok := sess.(agent.SteerableSession)
	if !ok {
		t.Fatal("expected SteerableSession on host Antigravity run with CLIPath")
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		for range sess.Events() {
		}
	}()
	go func() {
		for range sess.Usage() {
		}
	}()
	go func() {
		for range sess.SessionID() {
		}
	}()

	<-steerable.Ready()
	outcome, err := steerable.Steer(t.Context(), "agy-in-1", "inject new constraint")
	if err != nil || outcome != agent.SteerDelivered {
		t.Fatalf("Steer = %v, %v", outcome, err)
	}

	<-done
	res, err := sess.Wait()
	if err != nil || res.Outcome != "completed" || res.FinalText != "Steered ok" {
		t.Fatalf("Wait = %+v, %v", res, err)
	}

	gotReply, err := os.ReadFile(hookReplyPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(gotReply), `"injectSteps"`) || !strings.Contains(string(gotReply), "inject new constraint") {
		t.Fatalf("unexpected PreInvocation reply: %s", string(gotReply))
	}
	if _, err := os.Stat(filepath.Join(workDir, ".agents")); !os.IsNotExist(err) {
		t.Fatalf("expected .agents dir cleaned up after run, stat err=%v", err)
	}
}

func TestModelCheckFormMatchesTheAntigravityArguments(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ model, level, wantModel, wantLevel string }{
		{" gemini-3-pro ", "minimal", "gemini-3-pro", "low"},
		{"gemini-3-pro", "max", "gemini-3-pro", "max"},
		{"", "off", "", ""},
	} {
		model, level, ok := Adapter{}.ModelCheckForm(tc.model, tc.level, nil)
		if !ok || model != tc.wantModel || level != tc.wantLevel {
			t.Errorf("ModelCheckForm(%q, %q) = %q, %q, %v", tc.model, tc.level, model, level, ok)
		}
	}
}

func TestResumedSessionEmitsPerTurnUsageDeltaAndHandlesResets(t *testing.T) {
	t.Parallel()
	sessionDir := t.TempDir()
	workDir := t.TempDir()

	// Fake agy echoes a cumulative result payload controlled via FAKE_AGY_RESULT.
	binary := writeFakeCLI(t, `printf '%s\n' "$FAKE_AGY_RESULT"`)
	adapter := Adapter{BinaryPath: binary}

	runTurn := func(t *testing.T, sessionID, resultJSON string) []protocol.UsageSnapshot {
		t.Helper()
		sess, err := adapter.Start(t.Context(), agent.RunOptions{
			WorkDir:    workDir,
			SessionDir: sessionDir,
			SessionID:  sessionID,
			Prompt:     "turn",
			Model:      "gemini-4-neon-high",
			EnvVars:    map[string]string{"FAKE_AGY_RESULT": resultJSON},
			Timeout:    5 * time.Second,
		})
		if err != nil {
			t.Fatalf("Start(%q): %v", sessionID, err)
		}
		var usages []protocol.UsageSnapshot
		done := make(chan struct{})
		go func() {
			defer close(done)
			evCh, usCh, sidCh := sess.Events(), sess.Usage(), sess.SessionID()
			for evCh != nil || usCh != nil || sidCh != nil {
				select {
				case _, ok := <-evCh:
					if !ok {
						evCh = nil
					}
				case u, ok := <-usCh:
					if !ok {
						usCh = nil
						continue
					}
					usages = append(usages, u)
				case _, ok := <-sidCh:
					if !ok {
						sidCh = nil
					}
				}
			}
		}()
		<-done
		res, err := sess.Wait()
		if err != nil || res.Outcome != "completed" {
			t.Fatalf("Wait = %+v, %v", res, err)
		}
		return usages
	}

	assertSingleUsage := func(t *testing.T, label string, got []protocol.UsageSnapshot, in, out, cache, total int64) {
		t.Helper()
		if len(got) != 1 {
			t.Fatalf("%s: got %d usage snapshots (%+v), want 1", label, len(got), got)
		}
		u := got[0]
		if u.InputTokens != in || u.OutputTokens != out || u.CacheReadTokens != cache || u.TotalTokens != total {
			t.Fatalf("%s: got usage {in:%d out:%d cache:%d total:%d}, want {in:%d out:%d cache:%d total:%d}",
				label, u.InputTokens, u.OutputTokens, u.CacheReadTokens, u.TotalTokens, in, out, cache, total)
		}
	}

	// Turn 1: fresh conversation reports full turn 1 usage and saves baseline.
	u1 := runTurn(t, "", `{"event":"result","result":{"conversation_id":"conv-delta-1","status":"SUCCESS","response":"t1","usage":{"input_tokens":11236,"output_tokens":253,"cache_read_tokens":0,"total_tokens":11489}}}`)
	assertSingleUsage(t, "turn 1", u1, 11236, 253, 0, 11489)

	// Turn 2: resumed conversation receives cumulative usage; emits only turn 2 delta.
	u2 := runTurn(t, "conv-delta-1", `{"event":"result","result":{"conversation_id":"conv-delta-1","status":"SUCCESS","response":"t2","usage":{"input_tokens":38206,"output_tokens":5528,"cache_read_tokens":72391,"total_tokens":116125}}}`)
	assertSingleUsage(t, "turn 2 delta", u2, 26970, 5275, 72391, 104636)

	// Turn 3: resumed again; emits only turn 3 delta.
	u3 := runTurn(t, "conv-delta-1", `{"event":"result","result":{"conversation_id":"conv-delta-1","status":"SUCCESS","response":"t3","usage":{"input_tokens":48138,"output_tokens":7269,"cache_read_tokens":240387,"total_tokens":295794}}}`)
	assertSingleUsage(t, "turn 3 delta", u3, 9932, 1741, 167996, 179669)

	// Turn 4: non-monotonic smaller counter (reset or per-turn engine switch) falls back cleanly without negative values.
	u4 := runTurn(t, "conv-delta-1", `{"event":"result","result":{"conversation_id":"conv-delta-1","status":"SUCCESS","response":"t4","usage":{"input_tokens":500,"output_tokens":100,"cache_read_tokens":0,"total_tokens":600}}}`)
	assertSingleUsage(t, "turn 4 reset fallback", u4, 500, 100, 0, 600)

	// Turn 5: resumes from the updated watermark saved on turn 4.
	u5 := runTurn(t, "conv-delta-1", `{"event":"result","result":{"conversation_id":"conv-delta-1","status":"SUCCESS","response":"t5","usage":{"input_tokens":900,"output_tokens":150,"cache_read_tokens":200,"total_tokens":1250}}}`)
	assertSingleUsage(t, "turn 5 after reset", u5, 400, 50, 200, 650)

	// Turn 6: resume fell back to a brand-new conversation_id; does not subtract conv-delta-1's baseline.
	u6 := runTurn(t, "conv-delta-1", `{"event":"result","result":{"conversation_id":"conv-fresh-2","status":"SUCCESS","response":"t6","usage":{"input_tokens":800,"output_tokens":200,"cache_read_tokens":0,"total_tokens":1000}}}`)
	assertSingleUsage(t, "turn 6 new conversation", u6, 800, 200, 0, 1000)
}

func TestResumeFallbackDoesNotAdvanceBaselineOrSwallowFailedAttemptUsage(t *testing.T) {
	t.Parallel()
	sessionDir := t.TempDir()
	workDir := t.TempDir()
	attemptCountFile := filepath.Join(t.TempDir(), "attempts.txt")

	// Fake agy supports scenario-driven responses:
	//   turn1: fresh conv-1 -> 100
	//   turn2_uncommitted_fail: --resume conv-1 emits no reply/tool and ERROR with cumulative 130 (exit 1);
	//                           fallback fresh call emits conv-2 SUCCESS with 20.
	//   turn2_standalone_error: --resume conv-1 emits standalone error event then status="" result with usage 130;
	//                           fallback fresh call emits conv-2b SUCCESS with 20.
	//   turn2_timeout_after_usage: --resume conv-1 emits empty-response SUCCESS result with usage 130 then hangs until timeout;
	//                              fallback fresh call emits conv-2c SUCCESS with 20.
	//   turn3_resume_conv1: --resume conv-1 emits SUCCESS with cumulative 150 (delta must be 50, not 20).
	//   turn4_committed_fail: --resume conv-1 emits a tool event then ERROR with cumulative 180 (exit 1);
	//                         no fallback retry happens, delta 30 is reported and baseline advances to 180.
	binary := writeFakeCLI(t, `
scenario="$FAKE_SCENARIO"
resumed=""
prev=""
for arg in "$@"; do
  if [ "$prev" = "--resume" ]; then
    resumed="$arg"
    break
  fi
  prev="$arg"
done
printf '%s:%s\n' "$scenario" "$resumed" >> "`+attemptCountFile+`"

case "$scenario" in
  turn1)
    printf '%s\n' '{"event":"result","result":{"conversation_id":"conv-1","status":"SUCCESS","response":"t1","usage":{"input_tokens":100,"output_tokens":0,"cache_read_tokens":0,"total_tokens":100}}}'
    ;;
  turn2_uncommitted_fail)
    if [ -n "$resumed" ]; then
      printf '%s\n' '{"event":"result","result":{"conversation_id":"conv-1","status":"ERROR","error":"resume session expired","finished_reason":"error","usage":{"input_tokens":130,"output_tokens":0,"cache_read_tokens":0,"total_tokens":130}}}'
      exit 1
    fi
    printf '%s\n' '{"event":"result","result":{"conversation_id":"conv-2","status":"SUCCESS","response":"fresh ok","usage":{"input_tokens":20,"output_tokens":0,"cache_read_tokens":0,"total_tokens":20}}}'
    ;;
  turn2_standalone_error)
    if [ -n "$resumed" ]; then
      printf '%s\n' '{"event":"error","conversation_id":"conv-1","error":"session broken"}'
      printf '%s\n' '{"event":"result","result":{"conversation_id":"conv-1","status":"","response":"","usage":{"input_tokens":130,"output_tokens":0,"cache_read_tokens":0,"total_tokens":130}}}'
      exit 0
    fi
    printf '%s\n' '{"event":"result","result":{"conversation_id":"conv-2b","status":"SUCCESS","response":"fresh after standalone error","usage":{"input_tokens":20,"output_tokens":0,"cache_read_tokens":0,"total_tokens":20}}}'
    ;;
  turn2_timeout_after_usage)
    if [ -n "$resumed" ]; then
      printf '%s\n' '{"event":"result","result":{"conversation_id":"conv-1","status":"SUCCESS","response":"","usage":{"input_tokens":130,"output_tokens":0,"cache_read_tokens":0,"total_tokens":130}}}'
      sleep 10
      exit 0
    fi
    printf '%s\n' '{"event":"result","result":{"conversation_id":"conv-2c","status":"SUCCESS","response":"fresh after timeout","usage":{"input_tokens":20,"output_tokens":0,"cache_read_tokens":0,"total_tokens":20}}}'
    ;;
  turn3_resume_conv1)
    printf '%s\n' '{"event":"result","result":{"conversation_id":"conv-1","status":"SUCCESS","response":"t3","usage":{"input_tokens":150,"output_tokens":0,"cache_read_tokens":0,"total_tokens":150}}}'
    ;;
  turn4_committed_fail)
    printf '%s\n' '{"event":"step_update","step_update":{"conversation_id":"conv-1","step_index":1,"state":"DONE","step_type":"tool","tool_name":"run_command","tool_info":{"name":"run_command","output":"ok"}}}'
    printf '%s\n' '{"event":"result","result":{"conversation_id":"conv-1","status":"ERROR","error":"tool step failed later","finished_reason":"error","usage":{"input_tokens":180,"output_tokens":0,"cache_read_tokens":0,"total_tokens":180}}}'
    exit 1
    ;;
  *)
    exit 9
    ;;
esac
`)

	adapter := Adapter{BinaryPath: binary}
	runScenarioWithTimeout := func(t *testing.T, sessionID, scenario string, timeout time.Duration) (agent.Result, []protocol.UsageSnapshot) {
		t.Helper()
		sess, err := adapter.Start(t.Context(), agent.RunOptions{
			WorkDir:    workDir,
			SessionDir: sessionDir,
			SessionID:  sessionID,
			Prompt:     "go",
			EnvVars:    map[string]string{"FAKE_SCENARIO": scenario},
			Timeout:    timeout,
		})
		if err != nil {
			t.Fatalf("Start(%s): %v", scenario, err)
		}
		var usages []protocol.UsageSnapshot
		done := make(chan struct{})
		go func() {
			defer close(done)
			evCh, usCh, sidCh := sess.Events(), sess.Usage(), sess.SessionID()
			for evCh != nil || usCh != nil || sidCh != nil {
				select {
				case _, ok := <-evCh:
					if !ok {
						evCh = nil
					}
				case u, ok := <-usCh:
					if !ok {
						usCh = nil
						continue
					}
					usages = append(usages, u)
				case _, ok := <-sidCh:
					if !ok {
						sidCh = nil
					}
				}
			}
		}()
		<-done
		res, err := sess.Wait()
		if err != nil {
			t.Fatalf("Wait(%s): %v", scenario, err)
		}
		return res, usages
	}
	runScenario := func(t *testing.T, sessionID, scenario string) (agent.Result, []protocol.UsageSnapshot) {
		t.Helper()
		return runScenarioWithTimeout(t, sessionID, scenario, 5*time.Second)
	}

	res1, u1 := runScenario(t, "", "turn1")
	if res1.Outcome != "completed" || len(u1) != 1 || u1[0].TotalTokens != 100 {
		t.Fatalf("turn1: res=%+v usages=%+v", res1, u1)
	}

	// Turn 2a: standard result ERROR on resume triggers fallback retry; conv-1 baseline must stay 100.
	res2, u2 := runScenario(t, "conv-1", "turn2_uncommitted_fail")
	if res2.Outcome != "completed" || res2.SessionID != "conv-2" || res2.FinalText != "fresh ok" {
		t.Fatalf("turn2: unexpected res=%+v", res2)
	}
	if len(u2) != 1 || u2[0].TotalTokens != 20 {
		t.Fatalf("turn2: usages=%+v, want single 20-token fresh usage", u2)
	}

	// Turn 2b: standalone error event followed by status="" result with usage 130 triggers fallback; conv-1 baseline stays 100.
	res2b, u2b := runScenario(t, "conv-1", "turn2_standalone_error")
	if res2b.Outcome != "completed" || res2b.SessionID != "conv-2b" || len(u2b) != 1 || u2b[0].TotalTokens != 20 {
		t.Fatalf("turn2b: res=%+v usages=%+v", res2b, u2b)
	}

	// Turn 2c: uncommitted SUCCESS result with empty response followed by per-attempt timeout triggers fallback; conv-1 baseline stays 100.
	res2c, u2c := runScenarioWithTimeout(t, "conv-1", "turn2_timeout_after_usage", 350*time.Millisecond)
	if res2c.Outcome != "completed" || res2c.SessionID != "conv-2c" || len(u2c) != 1 || u2c[0].TotalTokens != 20 {
		t.Fatalf("turn2c: res=%+v usages=%+v", res2c, u2c)
	}

	// Because none of attempts 2a/2b/2c reported conv-1's 30 tokens externally, conv-1's baseline must still be 100,
	// so resuming conv-1 with cumulative 150 reports delta 50 (not 20).
	res3, u3 := runScenario(t, "conv-1", "turn3_resume_conv1")
	if res3.Outcome != "completed" || len(u3) != 1 || u3[0].TotalTokens != 50 {
		t.Fatalf("turn3: res=%+v usages=%+v, want delta 50", res3, u3)
	}

	// Committed resume failure (tool already emitted): StartWithResumeFallback does NOT retry fresh,
	// reports delta 30 (180-150), and advances conv-1's baseline to 180.
	res4, u4 := runScenario(t, "conv-1", "turn4_committed_fail")
	if res4.Outcome != "failed" || len(u4) != 1 || u4[0].TotalTokens != 30 {
		t.Fatalf("turn4: res=%+v usages=%+v, want failed with delta 30", res4, u4)
	}

	attemptsRaw, err := os.ReadFile(attemptCountFile)
	if err != nil {
		t.Fatal(err)
	}
	wantAttempts := strings.Join([]string{
		"turn1:",
		"turn2_uncommitted_fail:conv-1",
		"turn2_uncommitted_fail:",
		"turn2_standalone_error:conv-1",
		"turn2_standalone_error:",
		"turn2_timeout_after_usage:conv-1",
		"turn2_timeout_after_usage:",
		"turn3_resume_conv1:conv-1",
		"turn4_committed_fail:conv-1",
		"",
	}, "\n")
	if string(attemptsRaw) != wantAttempts {
		t.Fatalf("attempts =\n%s\nwant:\n%s", string(attemptsRaw), wantAttempts)
	}
}

func TestUsageBaselineErrorHandlingAndInterleavedSessions(t *testing.T) {
	t.Parallel()

	// 1. Corrupt JSON file is preserved untouched and returns an error on both compute and commit paths.
	corruptDir := t.TempDir()
	corruptPath := filepath.Join(corruptDir, usageBaselinesFilename)
	corruptPayload := []byte("{corrupt-json")
	if err := os.WriteFile(corruptPath, corruptPayload, 0o600); err != nil {
		t.Fatal(err)
	}
	got, persistable, err := computeTurnUsageDelta(corruptDir, "conv-a", "conv-a", usageTotals{InputTokens: 50, TotalTokens: 50})
	if err == nil || persistable {
		t.Fatalf("expected error and persistable=false for corrupt baselines JSON, got persistable=%v err=%v", persistable, err)
	}
	if got.TotalTokens != 50 {
		t.Fatalf("corrupt fallback usage = %+v, want 50", got)
	}
	if commitErr := commitUsageBaseline(corruptDir, "conv-a", usageTotals{InputTokens: 50, TotalTokens: 50}); commitErr == nil {
		t.Fatal("expected commit error for corrupt baselines JSON")
	}
	afterCorrupt, readErr := os.ReadFile(corruptPath)
	if readErr != nil || string(afterCorrupt) != string(corruptPayload) {
		t.Fatalf("corrupt baselines file was modified: got %q, err %v", string(afterCorrupt), readErr)
	}

	// 2. Unreadable path (baselines file replaced with a directory) returns an error and is not overwritten.
	dirCollision := t.TempDir()
	if err := os.Mkdir(filepath.Join(dirCollision, usageBaselinesFilename), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, _, err := computeTurnUsageDelta(dirCollision, "conv-a", "conv-a", usageTotals{InputTokens: 40, TotalTokens: 40}); err == nil {
		t.Fatal("expected error when baseline path is a directory")
	}

	// 3. Read-only directory allows os.ErrNotExist on read and fails specifically in saveUsageBaselines.
	if os.Geteuid() != 0 {
		roDir := t.TempDir()
		if err := os.Chmod(roDir, 0o500); err != nil {
			t.Fatal(err)
		}
		defer func() { _ = os.Chmod(roDir, 0o700) }()
		if err := commitUsageBaseline(roDir, "conv-a", usageTotals{InputTokens: 25, TotalTokens: 25}); err == nil || !strings.Contains(err.Error(), "save usage baselines:") {
			t.Fatalf("expected save usage baselines error for read-only dir, got: %v", err)
		}
	}

	// 4. Interleaved compute + commit across two conversations preserves both baselines independently.
	sharedDir := t.TempDir()
	applyTurn := func(resumedID, convID string, current usageTotals) usageTotals {
		t.Helper()
		delta, ok, err := computeTurnUsageDelta(sharedDir, resumedID, convID, current)
		if err != nil || !ok {
			t.Fatalf("computeTurnUsageDelta(%q, %q): ok=%v err=%v", resumedID, convID, ok, err)
		}
		if err := commitUsageBaseline(sharedDir, convID, current); err != nil {
			t.Fatalf("commitUsageBaseline(%q): %v", convID, err)
		}
		return delta
	}

	dA1 := applyTurn("", "conv-A", usageTotals{InputTokens: 100, OutputTokens: 10, TotalTokens: 110})
	if dA1.TotalTokens != 110 {
		t.Fatalf("A1 = %+v", dA1)
	}
	dB1 := applyTurn("", "conv-B", usageTotals{InputTokens: 500, OutputTokens: 50, TotalTokens: 550})
	if dB1.TotalTokens != 550 {
		t.Fatalf("B1 = %+v", dB1)
	}
	dA2 := applyTurn("conv-A", "conv-A", usageTotals{InputTokens: 140, OutputTokens: 25, TotalTokens: 165})
	if dA2.InputTokens != 40 || dA2.OutputTokens != 15 || dA2.TotalTokens != 55 {
		t.Fatalf("A2 = %+v", dA2)
	}
	dB2 := applyTurn("conv-B", "conv-B", usageTotals{InputTokens: 600, OutputTokens: 70, TotalTokens: 670})
	if dB2.InputTokens != 100 || dB2.OutputTokens != 20 || dB2.TotalTokens != 120 {
		t.Fatalf("B2 = %+v", dB2)
	}
}

func TestUsageBaselineSanitizesAndValidatesConversationID(t *testing.T) {
	t.Parallel()
	sessionDir := t.TempDir()
	workDir := t.TempDir()

	// Secret embedded in conversation_id must never be persisted to disk in raw or redacted form.
	binary := writeFakeCLI(t, `printf '%s\n' "$FAKE_AGY_RESULT"`)
	adapter := Adapter{BinaryPath: binary}

	for _, tc := range []struct {
		name   string
		convID string
	}{
		{name: "contains secret", convID: "conv-secret-token-xyz"},
		{name: "contains ASCII control char", convID: "conv-\n-bad"},
		{name: "contains Unicode C1 control char", convID: "conv-\u0081-bad"},
	} {
		sess, err := adapter.Start(t.Context(), agent.RunOptions{
			WorkDir:    workDir,
			SessionDir: sessionDir,
			Prompt:     "hi",
			EnvVars: map[string]string{
				"API_KEY":         "secret-token-xyz",
				"FAKE_AGY_RESULT": `{"event":"result","result":{"conversation_id":` + `"` + strings.ReplaceAll(tc.convID, "\n", `\n`) + `"` + `,"status":"SUCCESS","response":"ok","usage":{"input_tokens":10,"output_tokens":5,"total_tokens":15}}}`,
			},
			Timeout: 5 * time.Second,
		})
		if err != nil {
			t.Fatalf("%s: Start: %v", tc.name, err)
		}
		res, err := cliproc.Drain(sess)
		if err != nil || res.Outcome != "completed" {
			t.Fatalf("%s: Drain = %+v, %v", tc.name, res, err)
		}
	}

	if data, err := os.ReadFile(filepath.Join(sessionDir, usageBaselinesFilename)); err == nil {
		t.Fatalf("expected unsafe/redacted conversation IDs to skip baseline persistence, but found file: %s", string(data))
	}
}
