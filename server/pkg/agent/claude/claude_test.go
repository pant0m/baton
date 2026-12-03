//go:build unix

package claude

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"baton/server/pkg/agent"
	"baton/server/pkg/protocol"
)

const runToken = "bat_run_abcdef0123456789abcdef0123456789abcdef01"

func fakeClaude(t *testing.T, script string) Adapter {
	t.Helper()
	path := filepath.Join(t.TempDir(), "claude")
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

func TestProbe(t *testing.T) {
	a := fakeClaude(t, `test "$1" = --version; printf '2.1.332 (Claude Code)\n'`)
	info, err := a.Probe(t.Context())
	if err != nil || info != (agent.ProbeInfo{CLIKind: "claude", Version: "2.1.332", Available: true, MidRunInput: true}) {
		t.Fatalf("probe = %+v, %v", info, err)
	}
	a.BinaryPath = filepath.Join(t.TempDir(), "missing")
	if info, err := a.Probe(t.Context()); err == nil || info.Available || info.MidRunInput {
		t.Fatalf("missing binary probe = %+v, %v", info, err)
	}
	if _, err := fakeClaude(t, `printf 'no version here\n'`).Probe(t.Context()); err == nil {
		t.Fatal("probe accepted output without a version")
	}
}

const streamScript = `
printf '%s\n' "$@" > args.txt
/bin/cat > prompt.txt
printf '%s|%s|%s|%s|%s|%s|%s|%s\n' "$BATON_API_URL" "$BATON_RUN_TOKEN" "$BATON_RUN_ID" "$BATON_AGENT_ID" "$BATON_WORKSPACE_ID" "$BATON_RUN_SCOPE" "${AGENT_SECRET-}" "${ENABLE_TOOL_SEARCH-}" > env.txt
test -z "${BATON_TOKEN-}"
prev=""
for arg in "$@"; do
  if [ "$prev" = --mcp-config ]; then
    /bin/cat "$arg" > mcp-copy.json
    ls -l "$arg" | cut -c1-10 > mcp-perms.txt
    printf '%s' "$arg" > mcp-path.txt
  fi
  if [ "$prev" = --plugin-dir ]; then
    printf '%s\n' "$arg" >> plugin-dirs.txt
    if [ -f "$arg/.claude-plugin/plugin.json" ]; then
      /bin/cat "$arg/.claude-plugin/plugin.json" >> plugin-manifests.txt
      printf '\n' >> plugin-manifests.txt
    fi
    if [ -d "$arg/skills" ]; then
      ls "$arg/skills" >> plugin-skills.txt
    fi
  fi
  prev="$arg"
done
printf '%s\n' '{"type":"system","subtype":"init","session_id":"sess-1","model":"claude-sonnet-4-6"}'
printf '%s\n' '{"type":"assistant","session_id":"sess-1","message":{"model":"claude-sonnet-4-6","content":[{"type":"thinking","thinking":"plan with s3cr3t-value"},{"type":"text","text":"working on it ` + runToken + `"},{"type":"tool_use","id":"tu1","name":"Bash","input":{"command":"echo mcp-header-secret"}}]}}'
printf '%s\n' '{"type":"user","session_id":"sess-1","message":{"content":[{"type":"tool_result","tool_use_id":"tu1","is_error":false,"content":[{"type":"text","text":"output s3cr3t-value"}]}]}}'
printf '%s\n' 'not json at all'
printf '%s\n' '{"type":"result","subtype":"success","is_error":false,"result":"all done","session_id":"sess-1","total_cost_usd":0.25,"usage":{"input_tokens":10,"output_tokens":5,"cache_read_input_tokens":3,"cache_creation_input_tokens":2}}'
`

func TestStartStreamsEventsUsageAndSession(t *testing.T) {
	a := fakeClaude(t, streamScript)
	dir := t.TempDir()
	skillDir := filepath.Join(t.TempDir(), "staged", "baton-1-review")
	s, err := a.Start(t.Context(), agent.RunOptions{
		WorkDir: dir, Prompt: "Fix the bug", SystemPrompt: "Be careful", Model: "claude/opus", ThinkingLevel: "minimal",
		SessionID: "prev-session", SkillPaths: []string{skillDir, filepath.Join(dir, ".pi", "skills", "local", "SKILL.md")},
		EnvVars:      map[string]string{"AGENT_SECRET": "s3cr3t-value"},
		WorkspaceMCP: []protocol.MCPServerConfig{{Name: "docs", Transport: "http", URL: "https://example.test/old"}},
		AgentPrivateMCP: []protocol.MCPServerConfig{
			{Name: "docs", Transport: "http", URL: "https://example.test/mcp", Headers: map[string]string{"Authorization": "Bearer mcp-header-secret"}},
			{Name: "local", Transport: "stdio", Command: "/bin/echo", Args: []string{"hi"}, Env: map[string]string{"K": "mcp-env-secret"}},
		},
		CustomArgs: []string{"--max-turns", "3"},
		BatonEnv:   agent.BatonRunEnv{APIURL: "http://api.test", RunToken: runToken, RunID: "run-1", AgentID: "agent-1", WorkspaceID: "ws-1", Scope: "issue"},
		Timeout:    10 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	events, usage, ids, result := collect(s)
	if result.Outcome != "completed" || result.FinalText != "all done" || result.SessionID != "sess-1" {
		t.Fatalf("result = %+v", result)
	}
	if !slices.Equal(ids, []string{"sess-1"}) {
		t.Fatalf("session IDs = %v", ids)
	}
	if got := kinds(events); !slices.Equal(got, []string{"thinking", "message", "tool_start", "tool_end", "status"}) {
		t.Fatalf("event kinds = %v", got)
	}
	var all strings.Builder
	for _, e := range events {
		all.Write(e.Payload)
	}
	for _, secret := range []string{runToken, "s3cr3t-value", "mcp-header-secret"} {
		if strings.Contains(all.String(), secret) {
			t.Fatalf("events leaked %q: %s", secret, all.String())
		}
	}
	if start := protocol.NormalizeRunEvent(events[2].Kind, events[2].Payload).Tool; start == nil || start.CallID != "tu1" || start.Name != "Bash" ||
		string(start.Args) != `{"command":"echo [REDACTED]"}` {
		t.Fatalf("tool_start = %s", events[2].Payload)
	}
	if end := protocol.NormalizeRunEvent(events[3].Kind, events[3].Payload).Tool; end == nil || end.CallID != "tu1" || end.IsError ||
		string(end.Result) != `"output [REDACTED]"` {
		t.Fatalf("tool_end = %s", events[3].Payload)
	}
	if message := protocol.NormalizeRunEvent(events[1].Kind, events[1].Payload).Text; message == nil ||
		message.Type != protocol.TextBlock || message.Text != "working on it [REDACTED]" {
		t.Fatalf("message = %s", events[1].Payload)
	}
	if string(events[0].Payload) != `{"type":"block","text":"plan with [REDACTED]"}` {
		t.Fatalf("thinking = %s", events[0].Payload)
	}
	if string(events[4].Payload) != `{"phase":"turn_end","subtype":"success"}` {
		t.Fatalf("status = %s", events[4].Payload)
	}
	if len(usage) != 1 {
		t.Fatalf("usage = %+v", usage)
	}
	u := usage[0]
	if u.Provider != "anthropic" || u.Model != "claude-sonnet-4-6" || u.InputTokens != 10 || u.OutputTokens != 5 ||
		u.CacheReadTokens != 3 || u.CacheWriteTokens != 2 || u.TotalTokens != 20 || u.CostUSD == nil || *u.CostUSD != 0.25 || u.ObservationSeq != 1 {
		t.Fatalf("usage snapshot = %+v", u)
	}

	args := strings.Split(strings.TrimSpace(readFile(t, dir, "args.txt")), "\n")
	for _, want := range [][]string{
		{"-p", "--output-format", "stream-json", "--verbose", "--permission-mode", "bypassPermissions"},
		{"--model", "opus"}, {"--effort", "low"}, {"--append-system-prompt", "Be careful"},
		{"--resume", "prev-session"}, {"--max-turns", "3"},
	} {
		if !containsRun(args, want) {
			t.Errorf("args %q missing %q", args, want)
		}
	}
	pluginDirs := strings.Split(strings.TrimSpace(readFile(t, dir, "plugin-dirs.txt")), "\n")
	if len(pluginDirs) != 1 || filepath.Base(pluginDirs[0]) != "baton-run-plugin" {
		t.Fatalf("plugin-dirs = %q, want single baton-run-plugin dir", pluginDirs)
	}
	if _, err := os.Stat(pluginDirs[0]); !os.IsNotExist(err) {
		t.Errorf("run plugin dir survived run cleanup: %v", err)
	}
	if manifests := readFile(t, dir, "plugin-manifests.txt"); !strings.Contains(manifests, `"baton-run-skills"`) {
		t.Errorf("plugin manifest missing baton-run-skills: %q", manifests)
	}
	if skills := readFile(t, dir, "plugin-skills.txt"); !strings.Contains(skills, "baton-1-review") || !strings.Contains(skills, "local") {
		t.Errorf("plugin skills = %q, want baton-1-review and local", skills)
	}
	if prompt := readFile(t, dir, "prompt.txt"); prompt != "Fix the bug" {
		t.Errorf("prompt = %q, want clean prompt without bare skill path prepending", prompt)
	}
	if env := strings.TrimSpace(readFile(t, dir, "env.txt")); env != "http://api.test|"+runToken+"|run-1|agent-1|ws-1|issue|s3cr3t-value|auto:10%" {
		t.Errorf("env = %q", env)
	}
	var mcp struct {
		Servers map[string]map[string]any `json:"mcpServers"`
	}
	if err := json.Unmarshal([]byte(readFile(t, dir, "mcp-copy.json")), &mcp); err != nil {
		t.Fatal(err)
	}
	if mcp.Servers["docs"]["url"] != "https://example.test/mcp" || mcp.Servers["local"]["command"] != "/bin/echo" || mcp.Servers["local"]["type"] != "stdio" {
		t.Errorf("mcp config = %+v", mcp.Servers)
	}
	if perms := strings.TrimSpace(readFile(t, dir, "mcp-perms.txt")); perms != "-rw-------" {
		t.Errorf("mcp config permissions = %q", perms)
	}
	if _, err := os.Stat(readFile(t, dir, "mcp-path.txt")); !os.IsNotExist(err) {
		t.Errorf("mcp config survived the run: %v", err)
	}
	if again, _ := s.Wait(); again != result {
		t.Errorf("second Wait = %+v", again)
	}
}

func containsRun(args, want []string) bool {
	for i := 0; i+len(want) <= len(args); i++ {
		if slices.Equal(args[i:i+len(want)], want) {
			return true
		}
	}
	return false
}

func TestStartOmitsOptionalFlags(t *testing.T) {
	a := fakeClaude(t, `printf '%s\n' "$@" > args.txt
printf '%s\n' '{"type":"assistant","message":{"content":[{"type":"text","text":"fallback text"}]}}' '{"type":"result","subtype":"success","is_error":false,"result":"","session_id":"s2","modelUsage":{"claude-opus-4-6":{"inputTokens":1,"outputTokens":2,"cacheReadInputTokens":0,"cacheCreationInputTokens":0,"costUSD":0.5},"claude-haiku-4-5":{"inputTokens":3,"outputTokens":4,"costUSD":0.01}}}'
`)
	dir := t.TempDir()
	s, err := a.Start(t.Context(), agent.RunOptions{WorkDir: dir, Prompt: "hi", ThinkingLevel: "off", Model: "anthropic/claude-opus-4-6"})
	if err != nil {
		t.Fatal(err)
	}
	_, usage, _, result := collect(s)
	if result.Outcome != "completed" || result.FinalText != "fallback text" || result.SessionID != "s2" {
		t.Fatalf("result = %+v", result)
	}
	args := readFile(t, dir, "args.txt")
	for _, absent := range []string{"--resume", "--effort", "--mcp-config", "--append-system-prompt", "--add-dir"} {
		if strings.Contains(args, absent) {
			t.Errorf("unexpected %s in %q", absent, args)
		}
	}
	if !strings.Contains(args, "--model\nclaude-opus-4-6\n") {
		t.Errorf("model prefix not stripped: %q", args)
	}
	if len(usage) != 2 || usage[0].Model != "claude-haiku-4-5" || usage[1].Model != "claude-opus-4-6" ||
		usage[1].TotalTokens != 3 || *usage[1].CostUSD != 0.5 || usage[1].ObservationSeq != 2 {
		t.Fatalf("per-model usage = %+v", usage)
	}
	if _, err := a.Start(t.Context(), agent.RunOptions{WorkDir: dir, ThinkingLevel: "ultra"}); err == nil {
		t.Fatal("unknown thinking level accepted")
	}
	if _, err := a.Start(t.Context(), agent.RunOptions{WorkDir: dir, EnvVars: map[string]string{"BATON_X": "1"}}); err == nil {
		t.Fatal("reserved environment variable accepted")
	}
}

func TestRunFailures(t *testing.T) {
	for name, test := range map[string]struct {
		script, kind, message string
	}{
		"result error":        {`printf '%s\n' '{"type":"result","subtype":"success","is_error":true,"result":"Invalid API key. Please run /login"}'`, agent.FailurePermanent, "Invalid API key"},
		"exit without result": {`printf 'boom s3cr3t-value\n' >&2; exit 3`, agent.FailureTransient, "boom [REDACTED]"},
		"no result":           {`printf '%s\n' '{"type":"system","session_id":"x"}'`, agent.FailureTransient, "without a result"},
		"max turns":           {`printf '%s\n' '{"type":"result","subtype":"error_max_turns","is_error":false}'`, agent.FailureTransient, "error_max_turns"},
	} {
		t.Run(name, func(t *testing.T) {
			a := fakeClaude(t, test.script)
			s, err := a.Start(t.Context(), agent.RunOptions{WorkDir: t.TempDir(), EnvVars: map[string]string{"AGENT_SECRET": "s3cr3t-value"}})
			if err != nil {
				t.Fatal(err)
			}
			events, _, _, result := collect(s)
			if result.Outcome != "failed" || result.FailureKind != test.kind || !strings.Contains(result.FailureMessage, test.message) {
				t.Fatalf("result = %+v", result)
			}
			if len(events) == 0 || events[len(events)-1].Kind != "error" {
				t.Fatalf("missing error event: %v", kinds(events))
			}
		})
	}
}

func TestCancelTerminatesProcessGroup(t *testing.T) {
	a := fakeClaude(t, `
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
printf '%s\n' '{"type":"system","session_id":"ready"}'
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
			t.Fatalf("session = %q", id)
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

func TestTimeoutFailsRun(t *testing.T) {
	a := fakeClaude(t, "exec /bin/sleep 30\n")
	s, err := a.Start(t.Context(), agent.RunOptions{WorkDir: t.TempDir(), Timeout: 200 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, result := collect(s); result.Outcome != "failed" || !strings.Contains(result.FailureMessage, "timed out") {
		t.Fatalf("timeout result = %+v", result)
	}
}

func TestGenerateDraft(t *testing.T) {
	skillID := "4b0d3c1e-6c55-4a43-9a51-6f1d63d9f7a1"
	for name, output := range map[string]string{
		"wrapped": `{"type":"result","subtype":"success","is_error":false,"result":"` + "```json\\n" + `{\"name\":\"Reviewer\",\"description\":\"Reviews\",\"instructions\":\"Review code\",\"suggested_skill_ids\":[\"` + skillID + `\"]}` + "\\n```" + `"}`,
		"direct":  `{"name":"Reviewer","description":"Reviews","instructions":"Review code","suggested_skill_ids":["` + skillID + `"]}`,
	} {
		t.Run(name, func(t *testing.T) {
			a := fakeClaude(t, `printf '%s\n' "$@" > "$OUT/args.txt"
/bin/cat > "$OUT/prompt.txt"
printf '%s\n' '`+output+`'
`)
			out := t.TempDir()
			t.Setenv("OUT", out)
			draft, err := a.GenerateDraft(t.Context(), agent.GenerateOptions{Prompt: "a code reviewer", Model: "sonnet",
				ExistingSkills: []protocol.SkillCatalogHint{{Name: "review", Description: "review skill"}}})
			if err != nil {
				t.Fatal(err)
			}
			if draft.Name != "Reviewer" || len(draft.SuggestedSkillIDs) != 1 || draft.SuggestedSkillIDs[0].String() != skillID {
				t.Fatalf("draft = %+v", draft)
			}
			args := readFile(t, out, "args.txt")
			if !strings.Contains(args, "-p\n--output-format\njson\n--no-session-persistence\n--tools\n\n--model\nsonnet\n") {
				t.Errorf("draft args = %q", args)
			}
			if prompt := readFile(t, out, "prompt.txt"); !strings.Contains(prompt, "a code reviewer") || !strings.Contains(prompt, "review skill") {
				t.Errorf("draft prompt = %q", prompt)
			}
		})
	}
	bad := fakeClaude(t, `/bin/cat >/dev/null; printf '%s\n' '{"type":"result","subtype":"success","is_error":false,"result":"not json"}'`)
	if _, err := bad.GenerateDraft(t.Context(), agent.GenerateOptions{Prompt: "x"}); err == nil {
		t.Fatal("invalid draft accepted")
	}
	if _, err := bad.GenerateDraft(t.Context(), agent.GenerateOptions{Prompt: "  "}); err == nil {
		t.Fatal("empty draft prompt accepted")
	}
}

func TestListModels(t *testing.T) {
	out, err := Adapter{}.ListModels(t.Context(), agent.ListModelsOptions{})
	if err != nil || out.DefaultModel != "" || len(out.Models) != len(curatedModels) {
		t.Fatalf("models = %+v, %v", out, err)
	}
	var ids []string
	for _, m := range out.Models {
		if m.Provider != "anthropic" || !m.Reasoning || m.ModelID != m.ID {
			t.Fatalf("model = %+v", m)
		}
		ids = append(ids, m.ID)
	}
	wantIDs := []string{
		"opus", "sonnet", "haiku",
		"claude-opus-5-5", "claude-sonnet-5-5", "claude-haiku-5-5", "claude-fable-5-2",
	}
	if !slices.Equal(ids, wantIDs) {
		t.Fatalf("model IDs = %v, want %v", ids, wantIDs)
	}
}

func TestProviderStatus(t *testing.T) {
	expiry := time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC)
	for name, test := range map[string]struct {
		script, status, authType, reason string
		expires                          *time.Time
	}{
		"oauth": {`printf '%s\n' '{"loggedIn":true,"authMethod":"claude.ai","email":"person@example.com","orgId":"org-123456","orgName":"Acme Org","accessToken":"tok-secret-1","loginExpiresAt":"2027-01-02T03:04:05Z"}'`,
			"ready", "oauth", "", &expiry},
		"api key":       {`printf 'note\n{"loggedIn":true,"authMethod":"api_key","email":"person@example.com"}\n'`, "ready", "api_key", "", nil},
		"not logged in": {`printf '%s\n' '{"loggedIn":false}'; exit 1`, "not_ready", "", "credentials_not_configured", nil},
		"garbage":       {`printf 'person@example.com\n'`, "unknown", "", "invalid_output", nil},
		"crash":         {`exit 2`, "unknown", "", "check_unavailable", nil},
	} {
		t.Run(name, func(t *testing.T) {
			a := fakeClaude(t, `test "$1 $2" = "auth status"
`+test.script)
			out, err := a.ProviderStatus(t.Context(), agent.ProviderStatusOptions{})
			if err != nil || len(out.Providers) != 1 || out.CheckedAt.IsZero() {
				t.Fatalf("status = %+v, %v", out, err)
			}
			p := out.Providers[0]
			if p.Provider != "anthropic" || p.Status != test.status || p.AuthType != test.authType || p.Reason != test.reason || p.ModelCount != len(curatedModels) {
				t.Fatalf("provider = %+v", p)
			}
			if (test.expires == nil) != (p.ExpiresAt == nil) || test.expires != nil && !p.ExpiresAt.Equal(*test.expires) {
				t.Fatalf("expires = %v", p.ExpiresAt)
			}
			raw, _ := json.Marshal(out)
			for _, leaked := range []string{"example.com", "org-123456", "Acme", "tok-secret"} {
				if strings.Contains(string(raw), leaked) {
					t.Fatalf("status leaked %q: %s", leaked, raw)
				}
			}
		})
	}
}

func TestPluginDirToolSearchSSEAndAutoBatonMCP(t *testing.T) {
	t.Setenv("ENABLE_TOOL_SEARCH", "")
	// Unset ENABLE_TOOL_SEARCH in test env so default applies when EnvVars doesn't set it.
	_ = os.Unsetenv("ENABLE_TOOL_SEARCH")

	a := fakeClaude(t, streamScript)
	dir := t.TempDir()
	skillSrc := filepath.Join(t.TempDir(), "go-review")
	if err := os.MkdirAll(skillSrc, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillSrc, "SKILL.md"), []byte("---\nname: go-review\ndescription: Review Go code\n---\nCheck errors.\n"), 0600); err != nil {
		t.Fatal(err)
	}
	extPlugin := filepath.Join(t.TempDir(), "custom-plugin")
	if err := os.MkdirAll(filepath.Join(extPlugin, ".claude-plugin"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(extPlugin, ".claude-plugin", "plugin.json"), []byte(`{"name":"custom-plugin","version":"1.0.0"}`), 0600); err != nil {
		t.Fatal(err)
	}

	// 1. Auto baton MCP + SSE transport + custom plugin dir + custom ENABLE_TOOL_SEARCH override.
	s, err := a.Start(t.Context(), agent.RunOptions{
		WorkDir: dir,
		Prompt:  "Review patch",
		Skills:  []agent.StagedSkill{{Name: "go-review", Description: "Review Go code", DirPath: skillSrc}},
		Plugins: []agent.StagedPlugin{{ID: "p1", Name: "custom-plugin", Version: "1.0.0", DirPath: extPlugin}},
		EnvVars: map[string]string{
			"AGENT_SECRET":       "s3cr3t-value",
			"ENABLE_TOOL_SEARCH": "auto:5%",
		},
		WorkspaceMCP: []protocol.MCPServerConfig{
			{Name: "events-sse", Transport: "sse", URL: "https://mcp.example.test/sse", Headers: map[string]string{"Authorization": "Bearer mcp-header-secret"}},
		},
		BatonEnv: agent.BatonRunEnv{
			CLIPath:     "/usr/local/bin/baton",
			APIURL:      "http://api.test",
			RunToken:    runToken,
			RunID:       "run-2",
			AgentID:     "agent-1",
			WorkspaceID: "ws-1",
			Scope:       "issue",
		},
		Timeout: 10 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, _, _, res := collect(s)
	if res.Outcome != "completed" {
		t.Fatalf("result = %+v", res)
	}
	pluginDirs := strings.Split(strings.TrimSpace(readFile(t, dir, "plugin-dirs.txt")), "\n")
	if len(pluginDirs) != 2 || filepath.Base(pluginDirs[0]) != "baton-run-plugin" || pluginDirs[1] != extPlugin {
		t.Fatalf("plugin-dirs = %q, want [baton-run-plugin, %s]", pluginDirs, extPlugin)
	}
	if env := strings.TrimSpace(readFile(t, dir, "env.txt")); !strings.HasSuffix(env, "|auto:5%") {
		t.Fatalf("expected user ENABLE_TOOL_SEARCH=auto:5%% to win, got env = %q", env)
	}
	var mcp struct {
		Servers map[string]map[string]any `json:"mcpServers"`
	}
	if err := json.Unmarshal([]byte(readFile(t, dir, "mcp-copy.json")), &mcp); err != nil {
		t.Fatal(err)
	}
	if mcp.Servers["baton"]["command"] != "/usr/local/bin/baton" || mcp.Servers["baton"]["type"] != "stdio" {
		t.Fatalf("auto baton MCP server missing or malformed: %+v", mcp.Servers["baton"])
	}
	if mcp.Servers["events-sse"]["type"] != "sse" || mcp.Servers["events-sse"]["url"] != "https://mcp.example.test/sse" {
		t.Fatalf("SSE MCP server missing or malformed: %+v", mcp.Servers["events-sse"])
	}

	// 2. User-defined "baton" MCP server overrides auto-injected default.
	dir2 := t.TempDir()
	s2, err := a.Start(t.Context(), agent.RunOptions{
		WorkDir: dir2,
		Prompt:  "Override baton",
		WorkspaceMCP: []protocol.MCPServerConfig{
			{Name: "baton", Transport: "http", URL: "https://custom-baton.example.test/mcp"},
		},
		BatonEnv: agent.BatonRunEnv{
			CLIPath:     "/usr/local/bin/baton",
			APIURL:      "http://api.test",
			RunToken:    runToken,
			RunID:       "run-3",
			AgentID:     "agent-1",
			WorkspaceID: "ws-1",
			Scope:       "issue",
		},
		Timeout: 10 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, _, _, res2 := collect(s2)
	if res2.Outcome != "completed" {
		t.Fatalf("result2 = %+v", res2)
	}
	mcp.Servers = nil
	if err := json.Unmarshal([]byte(readFile(t, dir2, "mcp-copy.json")), &mcp); err != nil {
		t.Fatal(err)
	}
	if mcp.Servers["baton"]["type"] != "http" || mcp.Servers["baton"]["url"] != "https://custom-baton.example.test/mcp" {
		t.Fatalf("user baton MCP override did not win: %+v", mcp.Servers["baton"])
	}
	if env := strings.TrimSpace(readFile(t, dir2, "env.txt")); !strings.HasSuffix(env, "|auto:10%") {
		t.Fatalf("expected default ENABLE_TOOL_SEARCH=auto:10%%, got env = %q", env)
	}

	// 3. Container mode mounts plugin dirs :ro and does NOT auto-inject host baton CLI MCP server.
	dockerDir := t.TempDir()
	dockerArgsFile := filepath.Join(dockerDir, "docker-args.txt")
	fakeDocker := filepath.Join(dockerDir, "docker")
	dockerScript := "#!/bin/sh\nset -eu\nprintf '%s\\n' \"$@\" > \"" + dockerArgsFile + "\"\n" +
		`printf '%s\n' '{"type":"result","subtype":"success","is_error":false,"result":"ok","session_id":"s-docker"}'` + "\n"
	if err := os.WriteFile(fakeDocker, []byte(dockerScript), 0700); err != nil {
		t.Fatal(err)
	}
	s3, err := a.Start(t.Context(), agent.RunOptions{
		WorkDir: dockerDir,
		Prompt:  "Inside container",
		Skills:  []agent.StagedSkill{{Name: "go-review", Description: "Review Go code", DirPath: skillSrc}},
		Plugins: []agent.StagedPlugin{{ID: "p1", Name: "custom-plugin", Version: "1.0.0", DirPath: extPlugin}},
		BatonEnv: agent.BatonRunEnv{
			CLIPath:     "/usr/local/bin/baton",
			APIURL:      "http://127.0.0.1:8080",
			RunToken:    runToken,
			RunID:       "run-4",
			AgentID:     "agent-1",
			WorkspaceID: "ws-1",
			Scope:       "issue",
		},
		Container: &agent.ContainerSpec{
			DockerBinary:     fakeDocker,
			Image:            "ubuntu:24.04",
			HostWorkDir:      dockerDir,
			ContainerWorkDir: dockerDir,
		},
		Timeout: 10 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, _, _, res3 := collect(s3)
	if res3.Outcome != "completed" {
		t.Fatalf("docker result = %+v", res3)
	}
	dockerArgs := readFile(t, dockerDir, "docker-args.txt")
	if !strings.Contains(dockerArgs, extPlugin+":"+extPlugin+":ro") {
		t.Fatalf("external plugin dir not mounted :ro in docker args:\n%s", dockerArgs)
	}
	if !strings.Contains(dockerArgs, "baton-run-plugin:ro") {
		t.Fatalf("synthesized run plugin dir not mounted :ro in docker args:\n%s", dockerArgs)
	}
	if strings.Contains(dockerArgs, "--mcp-config") {
		t.Fatalf("host baton MCP server should not be injected in container mode:\n%s", dockerArgs)
	}
}

func TestStartRelocatesClaudeSessionAcrossWorktrees(t *testing.T) {
	cfgDir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	oldWork, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	newWork, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	encode := func(p string) string {
		var b strings.Builder
		for _, r := range p {
			if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
				b.WriteRune(r)
			} else {
				b.WriteByte('-')
			}
		}
		return b.String()
	}
	oldProj := filepath.Join(cfgDir, "projects", encode(oldWork))
	if err := os.MkdirAll(oldProj, 0700); err != nil {
		t.Fatal(err)
	}
	sessionID := "migrated-sess-42"
	if err := os.WriteFile(filepath.Join(oldProj, sessionID+".jsonl"), []byte("{\"type\":\"user\"}\n"), 0600); err != nil {
		t.Fatal(err)
	}

	targetTranscript := filepath.Join(cfgDir, "projects", encode(newWork), sessionID+".jsonl")
	a := fakeClaude(t, `
test -f "`+targetTranscript+`"
printf '%s\n' '{"type":"result","subtype":"success","is_error":false,"result":"resumed","session_id":"`+sessionID+`"}'
`)
	s, err := a.Start(t.Context(), agent.RunOptions{
		WorkDir:   newWork,
		Prompt:    "Continue",
		SessionID: sessionID,
		EnvVars:   map[string]string{"CLAUDE_CONFIG_DIR": cfgDir},
		Timeout:   10 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, res := collect(s); res.Outcome != "completed" || res.SessionID != sessionID {
		t.Fatalf("result = %+v", res)
	}
}
