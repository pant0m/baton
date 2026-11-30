//go:build unix

package praisonai

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"baton/server/pkg/agent"
	"baton/server/pkg/protocol"
)

func isolateProviderEnv(t *testing.T) {
	t.Helper()
	// Ensure unit tests never connect to a host Ollama daemon or read host API keys.
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	t.Setenv("OLLAMA_HOST", closed.URL)
	t.Setenv("OPENAI_API_KEY", "")
	t.Setenv("OPENAI_BASE_URL", "")
	t.Setenv("OPENAI_API_BASE", "")
	t.Setenv("ANTHROPIC_API_KEY", "")
	t.Setenv("PRAISONAI_MODEL", "")
}

func fakeBinary(t *testing.T, dir, name, script string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\nset -eu\n"+script+"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	return path
}

func fakeAdapter(t *testing.T, script string) Adapter {
	t.Helper()
	return Adapter{BinaryPath: fakeBinary(t, t.TempDir(), "praisonai-code", script)}
}

func collect(t *testing.T, run agent.Session) (agent.Result, []agent.Event, []protocol.UsageSnapshot, []string) {
	t.Helper()
	var events []agent.Event
	var usage []protocol.UsageSnapshot
	var sessionIDs []string
	ev, us, ids := run.Events(), run.Usage(), run.SessionID()
	deadline := time.After(30 * time.Second)
	for ev != nil || us != nil || ids != nil {
		select {
		case <-deadline:
			run.Cancel()
			t.Fatal("run did not close its streams")
		case item, ok := <-ev:
			if ok {
				events = append(events, item)
			} else {
				ev = nil
			}
		case item, ok := <-us:
			if ok {
				usage = append(usage, item)
			} else {
				us = nil
			}
		case id, ok := <-ids:
			if ok {
				sessionIDs = append(sessionIDs, id)
			} else {
				ids = nil
			}
		}
	}
	result, err := run.Wait()
	if err != nil {
		t.Fatal(err)
	}
	return result, events, usage, sessionIDs
}

func TestBinaryCandidatesPrimaryAndFallback(t *testing.T) {
	isolateProviderEnv(t)

	// Fallback to "praisonai" when "praisonai-code" is absent on PATH.
	fallbackDir := t.TempDir()
	fakeBinary(t, fallbackDir, "praisonai", `
if [ "${1-}" = "--version" ]; then
  echo "praisonai 2.3.4"
  exit 0
fi
/bin/cat >/dev/null
echo '{"type":"session","session_id":"fallback-sess"}'
echo '{"type":"assistant","text":"from fallback"}'
echo '{"type":"end","session_id":"fallback-sess"}'
`)
	t.Setenv("PATH", fallbackDir+":/bin:/usr/bin")

	a := Adapter{}
	probe, err := a.Probe(t.Context())
	if err != nil || !probe.Available || probe.CLIKind != "praisonai" || probe.Version != "2.3.4" || probe.MidRunInput {
		t.Fatalf("fallback probe = %+v, %v", probe, err)
	}
	run, err := a.Start(t.Context(), agent.RunOptions{WorkDir: t.TempDir(), Prompt: "hi", Mode: "json"})
	if err != nil {
		t.Fatal(err)
	}
	res, _, _, _ := collect(t, run)
	if res.Outcome != "completed" || res.FinalText != "from fallback" || res.SessionID != "fallback-sess" {
		t.Fatalf("fallback run = %+v", res)
	}

	// Primary "praisonai-code" wins over "praisonai" when both exist on PATH.
	fakeBinary(t, fallbackDir, "praisonai-code", `
if [ "${1-}" = "--version" ]; then
  echo "praisonai-code 0.5.0"
  exit 0
fi
/bin/cat >/dev/null
echo '{"type":"assistant","text":"from primary"}'
echo '{"type":"end","session_id":"primary-sess"}'
`)
	probe, err = a.Probe(t.Context())
	if err != nil || probe.Version != "0.5.0" {
		t.Fatalf("primary probe = %+v, %v", probe, err)
	}
	run, err = a.Start(t.Context(), agent.RunOptions{WorkDir: t.TempDir(), Prompt: "hi", Mode: "rpc"})
	if err != nil {
		t.Fatal(err)
	}
	res, _, _, _ = collect(t, run)
	if res.Outcome != "completed" || res.FinalText != "from primary" || res.SessionID != "primary-sess" {
		t.Fatalf("primary run = %+v", res)
	}
	if _, ok := run.(agent.SteerableSession); ok {
		t.Fatal("PraisonAI session must not advertise mid-run steering")
	}
}

func TestStreamEventsToolCallsSessionResumeAndRedaction(t *testing.T) {
	isolateProviderEnv(t)
	t.Setenv("BATON_TOKEN", "host-daemon-pat-secret")
	t.Setenv("OPENAI_API_KEY", "sk-host-secret-key")

	workDir := t.TempDir()
	a := fakeAdapter(t, `
[ "${BATON_TOKEN:-}" = "" ]
[ "$BATON_RUN_TOKEN" = "bat_run_0123456789abcdef0123456789abcdef01234567" ]
[ "$OLLAMA_HOST" = "http://127.0.0.1:11434" ]
[ "$OPENAI_BASE_URL" = "http://127.0.0.1:8000/v1" ]
[ "$PRAISONAI_MODEL" = "ollama/qwen2.5-coder:7b" ]
printf '%s\n' "$@" > args.txt
/bin/cat > prompt.txt
! grep -q "bat_run_0123456789abcdef0123456789abcdef01234567" prompt.txt
cat <<'JSONL'
{"type":"session","session_id":"resumed-sess-42"}
{"type":"reasoning_delta","delta":"Plan "}
{"type":"reasoning_delta","delta":"offline."}
{"type":"text_delta","delta":"Checking secret sk-host-secret-"}
{"type":"text_delta","delta":"key and agent-private-secret."}
{"type":"tool_call","call_id":"tc-1","name":"shell","arguments":"{\"cmd\":\"ls -la\",\"secret\":\"mcp-header-secret\"}"}
{"type":"tool_update","call_id":"tc-1","name":"shell","output":"running"}
{"type":"tool_result","call_id":"tc-1","name":"shell","result":{"stdout":"ok bat_run_0123456789abcdef0123456789abcdef01234567","truncated":true},"duration_ms":18}
{"type":"text_delta","delta":"\n\nAll done on http://127.0.0.1:11434."}
{"type":"future_event","info":"agent-private-secret"}
{"type":"usage","provider":"ollama","model":"ollama/qwen2.5-coder:7b","prompt_tokens":100,"completion_tokens":25,"cached_tokens":10,"cache_write_tokens":5,"cost_usd":0}
{"type":"end","session_id":"resumed-sess-42"}
JSONL
`)

	runToken := "bat_run_0123456789abcdef0123456789abcdef01234567"
	run, err := a.Start(t.Context(), agent.RunOptions{
		WorkDir:      workDir,
		SessionID:    "resumed-sess-42",
		Model:        "ollama/qwen2.5-coder:7b",
		SystemPrompt: "Work offline.",
		SkillPaths:   []string{"skills/local-audit/SKILL.md"},
		Prompt:       "Inspect repo without leaking " + runToken,
		CustomArgs:   []string{"--verbose"},
		EnvVars: map[string]string{
			"OLLAMA_HOST":     "http://127.0.0.1:11434",
			"OPENAI_BASE_URL": "http://127.0.0.1:8000/v1",
			"PRAISONAI_MODEL": "ollama/qwen2.5-coder:7b",
			"AGENT_SECRET":    "agent-private-secret",
		},
		WorkspaceMCP: []protocol.MCPServerConfig{{
			Name: "docs", Transport: "http", URL: "http://127.0.0.1:9000/mcp",
			Headers: map[string]string{"Authorization": "Bearer mcp-header-secret"},
		}},
		BatonEnv: agent.BatonRunEnv{
			CLIPath: "/usr/local/bin/baton", APIURL: "http://127.0.0.1:8080",
			RunToken: runToken, RunID: "run-1", AgentID: "agent-1", WorkspaceID: "ws-1",
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	result, events, usage, sids := collect(t, run)
	if result.Outcome != "completed" || result.SessionID != "resumed-sess-42" || !slices.Equal(sids, []string{"resumed-sess-42"}) {
		t.Fatalf("unexpected result = %+v, sids = %v", result, sids)
	}
	if !strings.Contains(result.FinalText, "All done on http://127.0.0.1:11434.") {
		t.Fatalf("local endpoint was unexpectedly stripped from final text: %q", result.FinalText)
	}

	argsBytes, err := os.ReadFile(filepath.Join(workDir, "args.txt"))
	if err != nil {
		t.Fatal(err)
	}
	argsLines := strings.Split(strings.TrimSpace(string(argsBytes)), "\n")
	for _, wantPair := range [][2]string{
		{"--output", "stream-json"},
		{"--session", "resumed-sess-42"},
		{"--model", "ollama/qwen2.5-coder:7b"},
	} {
		idx := slices.Index(argsLines, wantPair[0])
		if idx < 0 || idx+1 >= len(argsLines) || argsLines[idx+1] != wantPair[1] {
			t.Fatalf("args %v missing %v", argsLines, wantPair)
		}
	}
	if argsLines[0] != "run" || argsLines[len(argsLines)-1] != "-" || !slices.Contains(argsLines, "--verbose") {
		t.Fatalf("unexpected args layout: %v", argsLines)
	}

	promptBytes, err := os.ReadFile(filepath.Join(workDir, "prompt.txt"))
	if err != nil {
		t.Fatal(err)
	}
	promptStr := string(promptBytes)
	if !strings.Contains(promptStr, "Work offline.") || !strings.Contains(promptStr, "skills/local-audit/SKILL.md") {
		t.Fatalf("prompt missing instructions or skills: %q", promptStr)
	}

	if len(usage) != 1 {
		t.Fatalf("usage count = %d, want 1: %+v", len(usage), usage)
	}
	u := usage[0]
	if u.Provider != "ollama" || u.Model != "qwen2.5-coder:7b" || u.InputTokens != 100 || u.OutputTokens != 25 ||
		u.CacheReadTokens != 10 || u.CacheWriteTokens != 5 || u.TotalTokens != 140 || u.CostUSD == nil || *u.CostUSD != 0 {
		t.Fatalf("unexpected usage snapshot: %+v", u)
	}

	var kinds []string
	var items []protocol.RunEventItem
	for i, ev := range events {
		kinds = append(kinds, ev.Kind)
		raw := string(ev.Payload)
		for _, secret := range []string{"sk-host-secret-key", "agent-private-secret", "mcp-header-secret", runToken} {
			if strings.Contains(raw, secret) {
				t.Fatalf("event %d (%s) leaked %q: %s", i, ev.Kind, secret, raw)
			}
		}
		items = append(items, protocol.RunEventItem{Seq: int64(i + 1), Kind: ev.Kind, Payload: ev.Payload})
		if ev.Kind != protocol.EventKindOther {
			norm := protocol.NormalizeRunEvent(ev.Kind, ev.Payload)
			if norm.Kind != ev.Kind {
				t.Fatalf("event %d (%s) failed canonical normalization: %s", i, ev.Kind, raw)
			}
			if ev.Kind == protocol.EventKindToolEnd && (!norm.Tool.Truncated || norm.Tool.DurationMs == nil || *norm.Tool.DurationMs != 18) {
				t.Fatalf("tool_end metadata lost: %+v", norm.Tool)
			}
		}
	}
	reconstructed, hadActivity := protocol.ReconstructAssistantText(items)
	if !hadActivity || !strings.Contains(reconstructed, "Checking secret [REDACTED] and [REDACTED].") ||
		!strings.Contains(reconstructed, "All done on http://127.0.0.1:11434.") {
		t.Fatalf("reconstructed = %q", reconstructed)
	}
	if !slices.Contains(kinds, protocol.EventKindOther) || !slices.Contains(kinds, protocol.EventKindStatus) {
		t.Fatalf("missing expected event kinds in %v", kinds)
	}
}

func TestNonZeroExitStreamErrorsAndManagedFlags(t *testing.T) {
	isolateProviderEnv(t)

	// Non-zero exit reports failure and redacts stderr secrets.
	a := fakeAdapter(t, `
/bin/cat >/dev/null
echo "Error: model not found for key sk-stderr-secret-9999" >&2
exit 1
`)
	run, err := a.Start(t.Context(), agent.RunOptions{
		WorkDir: t.TempDir(),
		Prompt:  "test",
		EnvVars: map[string]string{"OPENAI_API_KEY": "sk-stderr-secret-9999"},
	})
	if err != nil {
		t.Fatal(err)
	}
	res, events, _, _ := collect(t, run)
	if res.Outcome != "failed" || res.FailureKind != agent.FailurePermanent ||
		strings.Contains(res.FailureMessage, "sk-stderr-secret-9999") ||
		!strings.Contains(res.FailureMessage, "[REDACTED]") {
		t.Fatalf("unexpected non-zero exit result: %+v", res)
	}
	if len(events) == 0 || events[len(events)-1].Kind != protocol.EventKindError {
		t.Fatalf("expected canonical error event on failure, got %+v", events)
	}

	// Stream-level JSON error event fails the run with canonical ErrorPayload.
	b := fakeAdapter(t, `
/bin/cat >/dev/null
echo '{"type":"error","code":"ollama_unreachable","message":"connection refused to local endpoint"}'
`)
	run, err = b.Start(t.Context(), agent.RunOptions{WorkDir: t.TempDir(), Prompt: "test"})
	if err != nil {
		t.Fatal(err)
	}
	res, events, _, _ = collect(t, run)
	if res.Outcome != "failed" || res.FailureKind != agent.FailureTransient ||
		!strings.Contains(res.FailureMessage, "connection refused") {
		t.Fatalf("unexpected stream error result: %+v", res)
	}
	norm := protocol.NormalizeRunEvent(events[0].Kind, events[0].Payload)
	if norm.Kind != protocol.EventKindError || norm.Error == nil || norm.Error.Code != "ollama_unreachable" {
		t.Fatalf("stream error event not canonical: %s", events[0].Payload)
	}

	// CustomArgs attempting to override Baton-managed flags are rejected immediately.
	for _, bad := range [][]string{
		{"--output", "text"},
		{"--output=json"},
		{"--session", "hijack"},
		{"-p", "override"},
		{"--mcp-config=/etc/passwd"},
	} {
		if _, err := a.Start(t.Context(), agent.RunOptions{WorkDir: t.TempDir(), Prompt: "x", CustomArgs: bad}); err == nil ||
			agent.ClassifyFailure(err.Error()) != agent.FailurePermanent {
			t.Fatalf("CustomArgs %v = %v, want permanent validation error", bad, err)
		}
	}
}

func TestGenerateDraft(t *testing.T) {
	isolateProviderEnv(t)
	t.Setenv("BATON_TOKEN", "daemon-pat")

	a := fakeAdapter(t, `
[ "${BATON_TOKEN:-}" = "" ]
[ "${BATON_RUN_TOKEN:-}" = "" ]
case " $* " in *" --no-tools "*) ;; *) exit 3 ;; esac
/bin/cat >/dev/null
cat <<'JSONL'
{"type":"assistant","text":"\u0060\u0060\u0060json\n{\"name\":\"Offline Auditor\",\"description\":\"Audits code locally\",\"instructions\":\"Inspect diffs carefully.\",\"suggested_skill_ids\":[]}\n\u0060\u0060\u0060"}
{"type":"end","session_id":"draft-1"}
JSONL
`)
	draft, err := a.GenerateDraft(t.Context(), agent.GenerateOptions{Prompt: "Audit repository offline."})
	if err != nil || draft.Name != "Offline Auditor" || draft.Description != "Audits code locally" {
		t.Fatalf("draft = %+v, %v", draft, err)
	}
}

func TestOllamaReadinessProbeAndProviderEnv(t *testing.T) {
	isolateProviderEnv(t)

	// 1. Live local Ollama server via httptest with 2 offline models.
	ollamaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/tags" || r.Method != http.MethodGet {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"models":[{"name":"qwen2.5-coder:7b"},{"name":"deepseek-r1:8b"}]}`))
	}))
	defer ollamaSrv.Close()

	t.Setenv("OLLAMA_HOST", ollamaSrv.URL)
	a := fakeAdapter(t, "echo 'praisonai-code 0.4.12'")

	status, err := a.ProviderStatus(t.Context(), agent.ProviderStatusOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if status.DefaultModel != "ollama/qwen2.5-coder:7b" || len(status.Providers) != 1 {
		t.Fatalf("unexpected ollama status: %+v", status)
	}
	if p := status.Providers[0]; p.Provider != "ollama" || p.Status != "ready" || p.AuthType != "env" || p.ModelCount != 2 {
		t.Fatalf("unexpected ollama provider entry: %+v", p)
	}

	models, err := a.ListModels(t.Context(), agent.ListModelsOptions{})
	if err != nil || models.DefaultModel != "ollama/qwen2.5-coder:7b" || len(models.Models) != 2 ||
		models.Models[0].ID != "ollama/qwen2.5-coder:7b" || models.Models[1].ID != "ollama/deepseek-r1:8b" {
		t.Fatalf("unexpected models: %+v, %v", models, err)
	}

	// 2. Empty Ollama daemon (0 pulled models) reports not_ready / no_models_installed.
	emptySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"models":[]}`))
	}))
	defer emptySrv.Close()
	t.Setenv("OLLAMA_HOST", emptySrv.URL)

	status, err = a.ProviderStatus(t.Context(), agent.ProviderStatusOptions{})
	if err != nil || len(status.Providers) != 1 || status.Providers[0].Status != "not_ready" ||
		status.Providers[0].Reason != "no_models_installed" || status.Providers[0].ModelCount != 0 {
		t.Fatalf("empty ollama status = %+v, %v", status, err)
	}

	// 3. Ollama offline, but vLLM / LM Studio OPENAI_BASE_URL and ANTHROPIC_API_KEY configured:
	// reports ready without ever exposing secret values.
	closedSrv := httptest.NewServer(http.NotFoundHandler())
	closedSrv.Close()
	t.Setenv("OLLAMA_HOST", "")
	// Point default fallback away from host by overriding via a subtest-specific closed port?
	// Wait: when OLLAMA_HOST is set to closedSrv.URL AND OPENAI_BASE_URL + ANTHROPIC_API_KEY are set:
	t.Setenv("OLLAMA_HOST", closedSrv.URL)
	secretKey := "sk-ant-never-expose-987654321"
	t.Setenv("OPENAI_BASE_URL", "http://127.0.0.1:1234/v1")
	t.Setenv("ANTHROPIC_API_KEY", secretKey)
	t.Setenv("PRAISONAI_MODEL", "openai/qwen2.5-coder-14b-instruct")

	status, err = a.ProviderStatus(t.Context(), agent.ProviderStatusOptions{})
	if err != nil {
		t.Fatal(err)
	}
	rawJSON, _ := json.Marshal(status)
	if strings.Contains(string(rawJSON), secretKey) {
		t.Fatalf("ProviderStatus leaked ANTHROPIC_API_KEY: %s", rawJSON)
	}
	byName := map[string]protocol.RuntimeProviderStatus{}
	for _, p := range status.Providers {
		byName[p.Provider] = p
	}
	if byName["openai"].Status != "ready" || byName["anthropic"].Status != "ready" || byName["ollama"].Status != "not_ready" {
		t.Fatalf("hybrid provider status = %+v", status.Providers)
	}
	if status.DefaultModel != "openai/qwen2.5-coder-14b-instruct" {
		t.Fatalf("default model = %q", status.DefaultModel)
	}

	// 4. Slow Ollama server respects short timeout without hanging.
	slowDone := make(chan struct{})
	slowSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-slowDone:
		case <-r.Context().Done():
		}
	}))
	defer func() {
		close(slowDone)
		slowSrv.Close()
	}()
	t.Setenv("OLLAMA_HOST", slowSrv.URL)
	t.Setenv("OPENAI_BASE_URL", "")
	t.Setenv("ANTHROPIC_API_KEY", "")
	t.Setenv("PRAISONAI_MODEL", "")

	start := time.Now()
	status, err = a.ProviderStatus(t.Context(), agent.ProviderStatusOptions{Timeout: 120 * time.Millisecond})
	if err != nil || time.Since(start) > 2*time.Second {
		t.Fatalf("slow probe err = %v, elapsed = %v", err, time.Since(start))
	}
	if len(status.Providers) != 1 || status.Providers[0].Status != "not_ready" || status.Providers[0].Reason != "timeout" {
		t.Fatalf("slow probe status = %+v", status)
	}
}

func TestPraisonAISSEAndAutoBatonMCP(t *testing.T) {
	isolateProviderEnv(t)
	workDir := t.TempDir()
	a := fakeAdapter(t, `
prev=""
for arg in "$@"; do
  if [ "$prev" = --mcp-config ]; then
    cp "$arg" mcp-copy.json
  fi
  prev="$arg"
done
/bin/cat > prompt.txt
echo '{"type":"assistant","text":"ok"}'
echo '{"type":"end","session_id":"p-1"}'
`)
	run, err := a.Start(t.Context(), agent.RunOptions{
		WorkDir: workDir,
		Prompt:  "Check tools",
		Skills: []agent.StagedSkill{
			{Name: "b-skill", Description: "Second", DirPath: "/skills/b"},
			{Name: "a-skill", Description: "First", DirPath: "/skills/a"},
		},
		WorkspaceMCP: []protocol.MCPServerConfig{
			{Name: "stream", Transport: "sse", URL: "https://mcp.example.test/sse"},
		},
		BatonEnv: agent.BatonRunEnv{
			CLIPath:  "/opt/baton",
			RunToken: "bat_run_0123456789abcdef0123456789abcdef01234567",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	res, _, _, _ := collect(t, run)
	if res.Outcome != "completed" {
		t.Fatalf("result = %+v", res)
	}
	rawMCP, err := os.ReadFile(filepath.Join(workDir, "mcp-copy.json"))
	if err != nil {
		t.Fatal(err)
	}
	var mcp struct {
		Servers map[string]map[string]any `json:"mcpServers"`
	}
	if err := json.Unmarshal(rawMCP, &mcp); err != nil {
		t.Fatal(err)
	}
	if mcp.Servers["baton"]["command"] != "/opt/baton" || mcp.Servers["stream"]["type"] != "sse" {
		t.Fatalf("unexpected MCP config: %+v", mcp.Servers)
	}
	promptBytes, err := os.ReadFile(filepath.Join(workDir, "prompt.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(promptBytes), `<available_skills>`) || !strings.Contains(string(promptBytes), `<skill name="a-skill" path="/skills/a">First</skill>`) {
		t.Fatalf("prompt missing XML skills catalog: %s", string(promptBytes))
	}
}
