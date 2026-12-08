//go:build unix

package codex

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"baton/server/pkg/agent"
	"baton/server/pkg/protocol"
)

const runToken = "bat_run_abcdef0123456789abcdef0123456789abcdef01"

func fakeCodex(t *testing.T, script string) Adapter {
	t.Helper()
	path := filepath.Join(t.TempDir(), "codex")
	if err := os.WriteFile(path, []byte("#!/bin/sh\nset -eu\n"+script), 0700); err != nil {
		t.Fatal(err)
	}
	return Adapter{BinaryPath: path}
}

func readFile(t *testing.T, dir, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func collect(s agent.Session) ([]agent.Event, []protocol.UsageSnapshot, []string, agent.Result) {
	var events []agent.Event
	var usage []protocol.UsageSnapshot
	var ids []string
	for ev, us, id := s.Events(), s.Usage(), s.SessionID(); ev != nil || us != nil || id != nil; {
		select {
		case e, ok := <-ev:
			if !ok {
				ev = nil
				continue
			}
			events = append(events, e)
		case u, ok := <-us:
			if !ok {
				us = nil
				continue
			}
			usage = append(usage, u)
		case v, ok := <-id:
			if !ok {
				id = nil
				continue
			}
			ids = append(ids, v)
		}
	}
	result, _ := s.Wait()
	return events, usage, ids, result
}

func kinds(events []agent.Event) []string {
	out := make([]string, len(events))
	for i, e := range events {
		out[i] = e.Kind
	}
	return out
}

func containsRun(args, want []string) bool {
	for i := 0; i+len(want) <= len(args); i++ {
		if slices.Equal(args[i:i+len(want)], want) {
			return true
		}
	}
	return false
}

func TestProbe(t *testing.T) {
	t.Parallel()
	a := fakeCodex(t, `test "$1" = --version; printf 'codex-cli 0.171.0-alpha.13.2\n'`)
	info, err := a.Probe(t.Context())
	if err != nil || info != (agent.ProbeInfo{CLIKind: "codex", Version: "0.171.0-alpha.13.2", Available: true}) {
		t.Fatalf("probe = %+v, %v", info, err)
	}
	a.BinaryPath = filepath.Join(t.TempDir(), "missing")
	if info, err := a.Probe(t.Context()); err == nil || info.Available {
		t.Fatalf("missing binary probe = %+v, %v", info, err)
	}
}

const streamScript = `
printf '%s\n' "$@" > args.txt
/bin/cat > prompt.txt
printf '%s|%s|%s|%s\n' "$BATON_RUN_TOKEN" "$BATON_RUN_ID" "${AGENT_SECRET-}" "${MCP_KEY-}" > env.txt
env | grep '^BATON_MCP_HEADER_' | cut -d= -f2- > header-env.txt || true
test -z "${BATON_TOKEN-}"
printf '%s\n' '{"type":"thread.started","thread_id":"thread-1"}'
printf '%s\n' '{"type":"turn.started"}'
printf '%s\n' '{"type":"item.completed","item":{"id":"r1","type":"reasoning","text":"thinking about s3cr3t-value"}}'
printf '%s\n' '{"type":"item.started","item":{"id":"c1","type":"command_execution","command":"cat ` + runToken + `","aggregated_output":"","exit_code":null,"status":"in_progress"}}'
printf '%s\n' '{"type":"item.updated","item":{"id":"c1","type":"command_execution","command":"cat","aggregated_output":"partial","status":"in_progress"}}'
printf '%s\n' '{"type":"item.completed","item":{"id":"c1","type":"command_execution","command":"cat","aggregated_output":"s3cr3t-value\n","exit_code":1,"status":"failed"}}'
printf '%s\n' '{"type":"item.completed","item":{"id":"f1","type":"file_change","changes":[{"path":"a.go","kind":"update"}],"status":"completed"}}'
printf '%s\n' '{"type":"item.completed","item":{"id":"m1","type":"agent_message","text":"first"}}'
printf '%s\n' '{"type":"item.completed","item":{"id":"m2","type":"agent_message","text":"final answer"}}'
printf '%s\n' '{"type":"turn.completed","usage":{"input_tokens":100,"cached_input_tokens":40,"output_tokens":7}}'
`

func TestStartStreamsEventsAndUsage(t *testing.T) {
	t.Parallel()
	a := fakeCodex(t, streamScript)
	dir := t.TempDir()
	s, err := a.Start(t.Context(), agent.RunOptions{
		WorkDir: dir, Prompt: "Do the task", SystemPrompt: "You are careful", Model: "openai/gpt-5.4", ThinkingLevel: "max",
		SkillPaths: []string{"/staged/skill-a"}, EnvVars: map[string]string{"AGENT_SECRET": "s3cr3t-value"},
		WorkspaceMCP: []protocol.MCPServerConfig{
			{Name: "tools", Transport: "stdio", Command: "/bin/echo", Args: []string{"a b"}, Env: map[string]string{"MCP_KEY": "mcp-env-secret"}},
			{Name: "bad name!", Transport: "stdio", Command: "/bin/true"},
		},
		AgentPrivateMCP: []protocol.MCPServerConfig{{Name: "remote", Transport: "http", URL: "https://example.test/mcp", Headers: map[string]string{"Authorization": "Bearer mcp-header-secret"}}},
		CustomArgs:      []string{"--color", "never"},
		BatonEnv:        agent.BatonRunEnv{RunToken: runToken, RunID: "run-1"},
		Timeout:         10 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	events, usage, ids, result := collect(s)
	if result.Outcome != "completed" || result.FinalText != "final answer" || result.SessionID != "thread-1" {
		t.Fatalf("result = %+v", result)
	}
	if !slices.Equal(ids, []string{"thread-1"}) {
		t.Fatalf("ids = %v", ids)
	}
	want := []string{"thinking", "tool_start", "tool_end", "tool_start", "tool_end", "message", "message", "status"}
	if got := kinds(events); !slices.Equal(got, want) {
		t.Fatalf("event kinds = %v", got)
	}
	var all strings.Builder
	for _, e := range events {
		all.Write(e.Payload)
	}
	for _, secret := range []string{runToken, "s3cr3t-value"} {
		if strings.Contains(all.String(), secret) {
			t.Fatalf("events leaked %q: %s", secret, all.String())
		}
	}
	if end := protocol.NormalizeRunEvent(events[2].Kind, events[2].Payload).Tool; end == nil || end.CallID != "c1" || !end.IsError {
		t.Fatalf("tool_end = %s", events[2].Payload)
	}
	if message := protocol.NormalizeRunEvent(events[5].Kind, events[5].Payload).Text; message == nil || message.Type != protocol.TextBlock {
		t.Fatalf("message = %s", events[5].Payload)
	}
	if len(usage) != 1 || usage[0] != (protocol.UsageSnapshot{Provider: "openai", Model: "gpt-5.4", InputTokens: 60, CacheReadTokens: 40,
		OutputTokens: 7, TotalTokens: 107, ObservationSeq: 1}) {
		t.Fatalf("usage = %+v", usage)
	}

	args := strings.Split(strings.TrimSuffix(readFile(t, dir, "args.txt"), "\n"), "\n")
	for _, run := range [][]string{
		{"exec", "--json", "--dangerously-bypass-approvals-and-sandbox", "--skip-git-repo-check", "-C", dir, "-c", "project_doc_max_bytes=131072"},
		{"-m", "gpt-5.4"}, {"-c", `model_reasoning_effort="xhigh"`},
		{"-c", `mcp_servers.tools.command="/bin/echo"`}, {"-c", `mcp_servers.tools.args=["a b"]`},
		{"-c", `mcp_servers.tools.env_vars=["MCP_KEY"]`}, {"-c", `mcp_servers.remote.url="https://example.test/mcp"`},
		{"-c", `mcp_servers.remote.env_http_headers={"Authorization"="BATON_MCP_HEADER_2_0"}`},
		{"--color", "never", "-"},
	} {
		if !containsRun(args, run) {
			t.Errorf("args %q missing %q", args, run)
		}
	}
	joined := strings.Join(args, "\n")
	for _, absent := range []string{"bad name", "mcp-env-secret", "mcp-header-secret", "resume"} {
		if strings.Contains(joined, absent) {
			t.Errorf("args contain %q: %q", absent, args)
		}
	}
	if args[len(args)-1] != "-" {
		t.Errorf("prompt is not read from stdin: %q", args)
	}
	prompt := readFile(t, dir, "prompt.txt")
	if !strings.Contains(prompt, "You are careful") || !strings.Contains(prompt, "/staged/skill-a") || !strings.HasSuffix(prompt, "Do the task") {
		t.Errorf("prompt = %q", prompt)
	}
	if env := strings.TrimSpace(readFile(t, dir, "env.txt")); env != runToken+"|run-1|s3cr3t-value|mcp-env-secret" {
		t.Errorf("env = %q", env)
	}
	if header := strings.TrimSpace(readFile(t, dir, "header-env.txt")); header != "Bearer mcp-header-secret" {
		t.Errorf("header env = %q", header)
	}
}

func TestResumeArgs(t *testing.T) {
	t.Parallel()
	a := fakeCodex(t, `printf '%s\n' "$@" > args.txt
/bin/cat > /dev/null
printf '%s\n' '{"type":"thread.started","thread_id":"thread-9"}' '{"type":"item.completed","item":{"id":"m","type":"agent_message","text":"ok"}}' '{"type":"turn.completed","usage":{"input_tokens":1,"cached_input_tokens":0,"output_tokens":1}}'
`)
	dir := t.TempDir()
	s, err := a.Start(t.Context(), agent.RunOptions{WorkDir: dir, SessionID: "thread-9", Prompt: "continue"})
	if err != nil {
		t.Fatal(err)
	}
	if _, usage, _, result := collect(s); result.Outcome != "completed" || result.SessionID != "thread-9" || len(usage) != 1 || usage[0].Model != "default" {
		t.Fatalf("result = %+v usage = %+v", result, usage)
	}
	args := strings.Split(strings.TrimSuffix(readFile(t, dir, "args.txt"), "\n"), "\n")
	if !slices.Equal(args, []string{"exec", "resume", "thread-9", "--json", "--dangerously-bypass-approvals-and-sandbox", "--skip-git-repo-check", "-c", "project_doc_max_bytes=131072", "-"}) {
		t.Fatalf("resume args = %q", args)
	}
}

func TestRunFailures(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct{ script, kind, message string }{
		"turn failed": {`printf '%s\n' '{"type":"thread.started","thread_id":"t"}' '{"type":"turn.failed","error":{"message":"401 Unauthorized: s3cr3t-value"}}'; exit 1`,
			agent.FailurePermanent, "401 Unauthorized: [REDACTED]"},
		"stream error": {`printf '%s\n' '{"type":"error","message":"stream disconnected"}'; exit 1`, agent.FailureTransient, "stream disconnected"},
		"crash":        {`printf 'panic s3cr3t-value\n' >&2; exit 101`, agent.FailureTransient, "panic [REDACTED]"},
		"no turn end":  {`printf '%s\n' '{"type":"thread.started","thread_id":"t"}'`, agent.FailureTransient, "before the turn completed"},
	} {
		t.Run(name, func(t *testing.T) {
			s, err := fakeCodex(t, test.script).Start(t.Context(), agent.RunOptions{WorkDir: t.TempDir(), EnvVars: map[string]string{"AGENT_SECRET": "s3cr3t-value"}})
			if err != nil {
				t.Fatal(err)
			}
			events, _, _, result := collect(s)
			if result.Outcome != "failed" || result.FailureKind != test.kind || !strings.Contains(result.FailureMessage, test.message) {
				t.Fatalf("result = %+v", result)
			}
			if events[len(events)-1].Kind != "error" {
				t.Fatalf("missing error event: %v", kinds(events))
			}
		})
	}
	recovered := fakeCodex(t, `printf '%s\n' '{"type":"error","message":"Reconnecting 1/5"}' '{"type":"item.completed","item":{"id":"m","type":"agent_message","text":"ok"}}' '{"type":"turn.completed"}'`)
	s, err := recovered.Start(t.Context(), agent.RunOptions{WorkDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, result := collect(s); result.Outcome != "completed" || result.FinalText != "ok" {
		t.Fatalf("recovered error result = %+v", result)
	}
}

func TestMCPEnvConflictRejected(t *testing.T) {
	t.Parallel()
	a := fakeCodex(t, "exit 0\n")
	_, err := a.Start(t.Context(), agent.RunOptions{WorkDir: t.TempDir(),
		EnvVars:      map[string]string{"SHARED": "agent-value"},
		WorkspaceMCP: []protocol.MCPServerConfig{{Name: "x", Transport: "stdio", Command: "/bin/true", Env: map[string]string{"SHARED": "mcp-value-secret"}}}})
	if err == nil || strings.Contains(err.Error(), "mcp-value-secret") {
		t.Fatalf("conflict err = %v", err)
	}
}

func TestCancelTerminatesProcessGroup(t *testing.T) {
	t.Parallel()
	a := fakeCodex(t, `
trap 'exit 0' TERM
(
  trap 'printf term > child-term' TERM
  printf ready > child-ready
  while :; do
    printf '.' >> child-heartbeat
    /bin/sleep 0.03
  done
) </dev/null >/dev/null 2>&1 &
while [ ! -f child-ready ]; do /bin/sleep 0.01; done
printf '%s\n' '{"type":"thread.started","thread_id":"ready"}'
wait
`)
	dir := t.TempDir()
	s, err := a.Start(t.Context(), agent.RunOptions{WorkDir: dir, Timeout: 10 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Cancel()
	select {
	case id := <-s.SessionID():
		if id != "ready" {
			t.Fatalf("thread = %q", id)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("fake CLI did not start")
	}
	s.Cancel()
	if _, _, _, result := collect(s); result.Outcome != "cancelled" {
		t.Fatalf("cancel result = %+v", result)
	}
	if got := readFile(t, dir, "child-term"); got != "term" {
		t.Errorf("child missed SIGTERM: %q", got)
	}
	time.Sleep(50 * time.Millisecond)
	before := len(readFile(t, dir, "child-heartbeat"))
	time.Sleep(100 * time.Millisecond)
	if after := len(readFile(t, dir, "child-heartbeat")); after != before {
		t.Fatalf("descendant survived cancel: %d -> %d", before, after)
	}
}

func TestGenerateDraft(t *testing.T) {
	skillID := "4b0d3c1e-6c55-4a43-9a51-6f1d63d9f7a1"
	a := fakeCodex(t, `printf '%s\n' "$@" > "$OUT/args.txt"
/bin/cat > "$OUT/prompt.txt"
printf '%s\n' '{"type":"thread.started","thread_id":"t"}'
printf '%s\n' '{"type":"item.completed","item":{"id":"m","type":"agent_message","text":"{\"name\":\"Planner\",\"description\":\"Plans\",\"instructions\":\"Plan work\",\"suggested_skill_ids\":[\"`+skillID+`\"]}"}}'
printf '%s\n' '{"type":"turn.completed","usage":{"input_tokens":1,"cached_input_tokens":0,"output_tokens":1}}'
`)
	out := t.TempDir()
	t.Setenv("OUT", out)
	draft, err := a.GenerateDraft(t.Context(), agent.GenerateOptions{Prompt: "a planner", CurrentDraft: &protocol.AgentDraft{Name: "Old"}})
	if err != nil {
		t.Fatal(err)
	}
	if draft.Name != "Planner" || len(draft.SuggestedSkillIDs) != 1 || draft.SuggestedSkillIDs[0].String() != skillID {
		t.Fatalf("draft = %+v", draft)
	}
	args := strings.Split(strings.TrimSuffix(readFile(t, out, "args.txt"), "\n"), "\n")
	if !containsRun(args, []string{"exec", "--json", "--ephemeral", "--skip-git-repo-check", "-s", "read-only"}) || args[len(args)-1] != "-" {
		t.Fatalf("draft args = %q", args)
	}
	if prompt := readFile(t, out, "prompt.txt"); !strings.Contains(prompt, "a planner") || !strings.Contains(prompt, `"current_draft"`) {
		t.Errorf("draft prompt = %q", prompt)
	}
	failing := fakeCodex(t, `/bin/cat >/dev/null; printf '%s\n' '{"type":"turn.failed","error":{"message":"quota exceeded"}}'; exit 1`)
	if _, err := failing.GenerateDraft(t.Context(), agent.GenerateOptions{Prompt: "x"}); err == nil || !strings.Contains(err.Error(), "quota exceeded") {
		t.Fatalf("failing draft err = %v", err)
	}
}

var wantCodexModels = []protocol.RuntimeModel{
	{ID: "gpt-6.2-sol", ModelID: "gpt-6.2-sol", Name: "GPT-6.2 Sol", Provider: "openai", Reasoning: true},
	{ID: "gpt-6.2-astra", ModelID: "gpt-6.2-astra", Name: "GPT-6.2 Astra", Provider: "openai", Reasoning: true},
}

func TestListModels(t *testing.T) {
	t.Parallel()
	a := fakeCodex(t, `test "$#" = 2 && test "$1 $2" = 'debug models' || exit 2
exec /bin/cat testdata/models.json`)
	out, err := a.ListModels(t.Context(), agent.ListModelsOptions{})
	if err != nil || out.DefaultModel != "" {
		t.Fatalf("models = %+v, %v", out, err)
	}
	if !reflect.DeepEqual(out.Models, wantCodexModels) {
		t.Fatalf("models do not match the fixture: %+v", out.Models)
	}
}

func TestListModelsValidatesAndRedactsFields(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "codex-model-secret")
	a := fakeCodex(t, `printf '%s\n' '{"models":[
{"slug":"", "visibility":"list"},
{"slug":"bad model", "visibility":"list"},
{"slug":"model-'"$OPENAI_API_KEY"'", "visibility":"list"},
{"slug":"gpt-visible", "display_name":"Visible '"$OPENAI_API_KEY"'", "visibility":"list"},
{"slug":"gpt-no-name", "visibility":"list", "priority":1},
{"slug":"gpt-no-visibility"}
]}'`)
	out, err := a.ListModels(t.Context(), agent.ListModelsOptions{})
	want := []protocol.RuntimeModel{
		{ID: "gpt-visible", ModelID: "gpt-visible", Name: "Visible [REDACTED]", Provider: "openai", Reasoning: true},
		{ID: "gpt-no-name", ModelID: "gpt-no-name", Name: "gpt-no-name", Provider: "openai", Reasoning: true},
	}
	if err != nil || !reflect.DeepEqual(out.Models, want) {
		t.Fatalf("models = %+v, %v", out, err)
	}
}

func TestListModelsLargeOutput(t *testing.T) {
	fixture := filepath.Join(t.TempDir(), "models.json")
	data := `{"models":[{"slug":"gpt-large", "visibility":"list", "base_instructions":"` + strings.Repeat("a", 1<<20) + `"}]}`
	if err := os.WriteFile(fixture, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_MODELS_FIXTURE", fixture)
	a := fakeCodex(t, `exec /bin/cat "$CODEX_MODELS_FIXTURE"`)
	out, err := a.ListModels(t.Context(), agent.ListModelsOptions{})
	if err != nil || len(out.Models) != 1 || out.Models[0].ID != "gpt-large" {
		t.Fatalf("models = %+v, %v", out, err)
	}
}

func TestListModelsErrors(t *testing.T) {
	t.Parallel()
	for name, script := range map[string]string{
		"unsupported command": `printf 'private-cli-output\n' >&2; exit 2`,
		"invalid JSON":        `printf 'private-cli-output\n'`,
		"no visible models":   `printf '%s\n' '{"models":[{"slug":"private-cli-output","visibility":"hide"}]}'`,
	} {
		t.Run(name, func(t *testing.T) {
			a := fakeCodex(t, script)
			out, err := a.ListModels(t.Context(), agent.ListModelsOptions{})
			if err == nil || len(out.Models) != 0 {
				t.Fatalf("models = %+v, %v", out, err)
			}
			if strings.Contains(err.Error(), "private-cli-output") {
				t.Fatalf("model error leaked output: %v", err)
			}
		})
	}
}

func TestListModelsTimeout(t *testing.T) {
	t.Parallel()
	a := fakeCodex(t, `exec /bin/sleep 30`)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	_, err := a.ListModels(ctx, agent.ListModelsOptions{Timeout: 50 * time.Millisecond})
	if !errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil {
		t.Fatalf("models error = %v, parent context = %v", err, ctx.Err())
	}
}

func TestProviderStatus(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		script, status, authType, reason string
		modelsFail                       bool
	}{
		"chatgpt":       {`printf 'Logged in using ChatGPT\n' >&2`, "ready", "oauth", "", false},
		"api key":       {`printf 'Logged in using an API key - sk-proj-***ABCD\n'`, "ready", "api_key", "", false},
		"not logged in": {`printf 'Not logged in\n' >&2; exit 1`, "not_ready", "", "credentials_not_configured", false},
		"not logged 0":  {`printf 'Not logged in\n'`, "not_ready", "", "credentials_not_configured", false},
		"crash":         {`exit 3`, "not_ready", "", "credentials_not_configured", false},
		"models fail":   {`printf 'Logged in using ChatGPT\n' >&2`, "ready", "oauth", "", true},
	} {
		t.Run(name, func(t *testing.T) {
			modelsScript := `exec /bin/cat testdata/models.json`
			wantModelCount := len(wantCodexModels)
			if test.modelsFail {
				modelsScript = `exit 2`
				wantModelCount = 0
			}
			a := fakeCodex(t, "case \"$1 $2\" in\n'login status') "+test.script+" ;;\n'debug models') "+modelsScript+" ;;\n*) exit 2 ;;\nesac")
			out, err := a.ProviderStatus(t.Context(), agent.ProviderStatusOptions{})
			if err != nil || len(out.Providers) != 1 || out.CheckedAt.IsZero() {
				t.Fatalf("status = %+v, %v", out, err)
			}
			p := out.Providers[0]
			if p.Provider != "openai" || p.Status != test.status || p.AuthType != test.authType || p.Reason != test.reason || p.ModelCount != wantModelCount {
				t.Fatalf("provider = %+v", p)
			}
			if raw, _ := json.Marshal(out); strings.Contains(string(raw), "sk-proj") || strings.Contains(string(raw), "ABCD") {
				t.Fatalf("status leaked output: %s", raw)
			}
		})
	}
}

func TestCodexXMLSkillsCatalogSSEAndAutoBatonMCP(t *testing.T) {
	t.Parallel()
	a := fakeCodex(t, `
printf '%s\n' "$@" > args.txt
/bin/cat > prompt.txt
printf '%s\n' '{"type":"thread.started","thread_id":"t-xml"}' '{"type":"item.completed","item":{"id":"m","type":"agent_message","text":"ok"}}' '{"type":"turn.completed","usage":{"input_tokens":1,"cached_input_tokens":0,"output_tokens":1}}'
`)
	dir := t.TempDir()
	s, err := a.Start(t.Context(), agent.RunOptions{
		WorkDir: dir,
		Prompt:  "Ship it",
		Skills: []agent.StagedSkill{
			{Name: "zebra-lint", Description: "Run zebra linter", DirPath: "/skills/zebra"},
			{Name: "alpha-test", Description: "Run alpha tests", DirPath: "/skills/alpha"},
		},
		WorkspaceMCP: []protocol.MCPServerConfig{
			{Name: "events", Transport: "sse", URL: "https://mcp.example.test/sse", Headers: map[string]string{"Authorization": "Bearer sse-secret"}},
		},
		BatonEnv: agent.BatonRunEnv{CLIPath: "/opt/baton/bin/baton", RunToken: runToken, RunID: "run-xml"},
		Timeout:  10 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, _, _, res := collect(s)
	if res.Outcome != "completed" {
		t.Fatalf("result = %+v", res)
	}
	prompt := readFile(t, dir, "prompt.txt")
	wantCatalog := "<available_skills>\n<skill name=\"alpha-test\" path=\"/skills/alpha\">Run alpha tests</skill>\n<skill name=\"zebra-lint\" path=\"/skills/zebra\">Run zebra linter</skill>\n</available_skills>"
	if !strings.Contains(prompt, wantCatalog) {
		t.Fatalf("prompt missing sorted XML skill catalog:\n%s", prompt)
	}
	args := strings.Split(strings.TrimSuffix(readFile(t, dir, "args.txt"), "\n"), "\n")
	for _, want := range [][]string{
		{"-c", `mcp_servers.baton.command="/opt/baton/bin/baton"`},
		{"-c", `mcp_servers.baton.args=["mcp","serve"]`},
		{"-c", `mcp_servers.events.url="https://mcp.example.test/sse"`},
	} {
		if !containsRun(args, want) {
			t.Errorf("args %q missing %q", args, want)
		}
	}
	if strings.Contains(strings.Join(args, "\n"), "sse-secret") {
		t.Fatal("SSE secret leaked into Codex argv")
	}
}

func TestStructuredProviderFailureSurvivesAdapter(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ raw, want string }{
		{`{"status":403,"code":"rate_limit_exceeded","message":"forbidden"}`, agent.FailureTransient},
		{`{"status_code":429,"type":"insufficient_quota","message":"稍后再试"}`, agent.FailurePermanent},
		{`{"status":403,"code":"invalid_api_key","message":"too many requests"}`, agent.FailurePermanent},
		{`{"status":503,"message":"unknown model"}`, agent.FailureTransient},
		{`{"codexErrorInfo":{"httpConnectionFailed":{"httpStatusCode":429}},"message":"insufficient quota"}`, agent.FailureTransient},
		{`{"codexErrorInfo":"usageLimitExceeded","message":"You’ve hit your usage limit. Visit https://chatgpt.com/settings/usage to purchase more credits or try again at Dec 9th, 2026 1:41 PM."}`, agent.FailurePermanent},
	} {
		a := fakeCodex(t, "cat >/dev/null\nprintf '%s\\n' '{\"type\":\"turn.failed\",\"error\":"+tc.raw+"}'")
		s, err := a.Start(t.Context(), agent.RunOptions{WorkDir: t.TempDir(), Prompt: "fixture"})
		if err != nil {
			t.Fatal(err)
		}
		_, _, _, res := collect(s)
		if res.FailureKind != tc.want {
			t.Fatalf("result: %+v", res)
		}
	}
}
