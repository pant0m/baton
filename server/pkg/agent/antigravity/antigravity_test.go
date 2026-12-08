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
