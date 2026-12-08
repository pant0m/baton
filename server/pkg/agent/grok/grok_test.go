package grok

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"baton/server/pkg/agent"
	"baton/server/pkg/protocol"
)

func fake(t *testing.T, script string) Adapter {
	t.Helper()
	path := filepath.Join(t.TempDir(), "grok")
	if err := os.WriteFile(path, []byte("#!/bin/sh\nset -eu\n"+script), 0700); err != nil {
		t.Fatal(err)
	}
	return Adapter{BinaryPath: path}
}

func collect(t *testing.T, run agent.Session) (agent.Result, []agent.Event, []protocol.UsageSnapshot) {
	t.Helper()
	var events []agent.Event
	var usage []protocol.UsageSnapshot
	ev, us, ids := run.Events(), run.Usage(), run.SessionID()
	deadline := time.After(time.Minute)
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
		case _, ok := <-ids:
			if !ok {
				ids = nil
			}
		}
	}
	result, err := run.Wait()
	if err != nil {
		t.Fatal(err)
	}
	return result, events, usage
}

func TestSampleStreams(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		file, reply, session string
		total                int64
		cost                 float64
		updates              int
	}{
		{"out1", "ok", "01a222a4-fa91-7270-ade2-f9d4aead0d7c", 22311, .08254, 0},
		{"out2", "The command printed `baton-probe`.", "01a222a5-5fe6-7fe3-80ed-16f417ea2926", 41672, .078776, 3},
	} {
		t.Run(test.file, func(t *testing.T) {
			raw, err := os.ReadFile("testdata/" + test.file + ".sample.jsonl")
			if err != nil {
				t.Fatal(err)
			}
			a := fake(t, "cat <<'JSONL'\n"+string(raw)+"\nJSONL\nexit 7")
			run, err := a.Start(t.Context(), agent.RunOptions{Prompt: "test", WorkDir: t.TempDir()})
			if err != nil {
				t.Fatal(err)
			}
			result, events, usage := collect(t, run)
			if result.Outcome != "completed" || result.FinalText != test.reply || result.SessionID != test.session {
				t.Fatalf("unexpected result: %+v", result)
			}
			if len(usage) != 1 || usage[0].Provider != "xai" || usage[0].Model != "grok-4.7-build-fast" ||
				usage[0].TotalTokens != test.total || usage[0].CostUSD == nil || *usage[0].CostUSD != test.cost {
				t.Fatalf("unexpected usage: %+v", usage)
			}
			var tools []string
			for _, event := range events {
				if strings.HasPrefix(event.Kind, "tool_") {
					tools = append(tools, event.Kind)
				}
				if strings.Contains(string(event.Payload), "available_commands") || strings.Contains(string(event.Payload), "98,97,116") {
					t.Fatalf("unexpected captured output in %s", event.Kind)
				}
			}
			if test.updates != 0 && !slices.Equal(tools, []string{"tool_start", "tool_update", "tool_update", "tool_update", "tool_end"}) {
				t.Fatalf("unexpected tool lifecycle: %v", tools)
			}
		})
	}
}

func TestStartPromptEnvironmentAndFallbackUsage(t *testing.T) {
	t.Setenv("BATON_TOKEN", "host-only")
	t.Setenv("XAI_API_KEY", "fake-xai-key")
	dir := t.TempDir()
	a := fake(t, `
case "$*" in "--output-format streaming-json --permission-mode bypassPermissions --no-memory --cwd "*) ;; *) exit 4;; esac
[ "${BATON_TOKEN:-}" = "" ]
[ "$BATON_RUN_TOKEN" = private-run-token ] && [ "$BATON_CLI" = /baton ]
case "$*" in *body-marker*|*private-run-token*) exit 2;; esac
case "$*" in *"--model grok-4.7 --reasoning-effort high --rules Be brief --resume prev --max-turns 2 --prompt-file "*) ;; *) exit 3;; esac
while [ "$1" != --prompt-file ]; do shift; done
printf %s "$2" > prompt-path
grep -q body-marker "$2"
grep -q skills/example "$2"
! grep -q private-run-token "$2"
cat <<'JSONL'
{"type":"text","data":"hello private-run-"}
{"type":"text","data":"token"}
{"type":"future","field":"fake-xai-key"}
{"type":"end","sessionId":"prev","usage":{"input_tokens":3,"output_tokens":4,"cache_read_input_tokens":1,"cache_creation_input_tokens":2,"total_tokens":10}}
JSONL
`)
	run, err := a.Start(t.Context(), agent.RunOptions{
		WorkDir: dir, Prompt: "body-marker", Model: "grok-4.7", SystemPrompt: "Be brief",
		ThinkingLevel: "high", SessionID: "prev", CustomArgs: []string{"--max-turns", "2"},
		SkillPaths: []string{"skills/example"}, BatonEnv: agent.BatonRunEnv{RunToken: "private-run-token", CLIPath: "/baton"},
	})
	if err != nil {
		t.Fatal(err)
	}
	result, events, usage := collect(t, run)
	if result.Outcome != "completed" || result.FinalText != "hello [REDACTED]" {
		t.Fatalf("unexpected result: %+v", result)
	}
	if len(usage) != 1 || usage[0].CostUSD != nil || usage[0].TotalTokens != 10 || usage[0].CacheWriteTokens != 2 {
		t.Fatalf("unexpected usage: %+v", usage)
	}
	foundOther := false
	for _, event := range events {
		if strings.Contains(string(event.Payload), "private-run-") || strings.Contains(string(event.Payload), "fake-xai-key") {
			t.Fatal("unredacted output")
		}
		foundOther = foundOther || (event.Kind == "other" && strings.Contains(string(event.Payload), "future"))
	}
	if !foundOther {
		t.Fatal("unknown record was not retained")
	}
	path, err := os.ReadFile(filepath.Join(dir, "prompt-path"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(string(path)); !os.IsNotExist(err) {
		t.Fatal("prompt file survived run")
	}
	if _, ok := run.(agent.SteerableSession); ok {
		t.Fatal("Grok session advertised steering")
	}
}

func TestCancelProcessGroup(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	a := fake(t, `
trap 'exit 0' TERM
(sh -c 'trap "touch child-cancelled; exit 0" TERM; printf "%s\\n" "{\"type\":\"child_ready\"}"; while :; do sleep 1; done') &
wait
`)
	run, err := a.Start(t.Context(), agent.RunOptions{WorkDir: dir, Prompt: "test"})
	if err != nil {
		t.Fatal(err)
	}
	defer run.Cancel()
	select {
	case event := <-run.Events():
		if event.Kind != "other" {
			t.Fatal(event.Kind)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("child did not start")
	}
	run.Cancel()
	result, err := run.Wait()
	if err != nil || result.Outcome != "cancelled" {
		t.Fatalf("%+v, %v", result, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "child-cancelled")); err != nil {
		t.Fatalf("descendant did not receive SIGTERM: %v", err)
	}
}

func TestModelsStatusAndDraft(t *testing.T) {
	t.Setenv("BATON_TOKEN", "host-only")
	a := fake(t, `
[ -z "${BATON_TOKEN:-}${BATON_RUN_TOKEN:-}" ]
case "$1" in
--version) echo 'grok 1.0.92 (abcdef)';;
models) cat <<'MODELS'
You are logged in with grok.com.

Default model: grok-4.7-build-fast

Available models:
  - grok-4.7
  * grok-4.7-build-fast (default)
  - magpie/provider/example[1M]
MODELS
;;
--output-format) cat <<'JSONL'
{"type":"text","data":"{\"name\":\"Reviewer\",\"description\":\"Reviews changes\","}
{"type":"text","data":"\"instructions\":\"Be brief\",\"suggested_skill_ids\":[]}"}
{"type":"end"}
JSONL
;;
*) exit 2;;
esac
`)
	ctx := t.Context()
	info, err := a.Probe(ctx)
	if err != nil || info.Version != "1.0.92" || !info.Available || info.CLIKind != "grok" {
		t.Fatalf("%+v, %v", info, err)
	}
	catalog, err := a.ListModels(ctx, agent.ListModelsOptions{})
	if err != nil || len(catalog.Models) != 3 || catalog.DefaultModel != "grok-4.7-build-fast" ||
		catalog.Models[2].ModelID != "magpie/provider/example[1M]" {
		t.Fatalf("%+v, %v", catalog, err)
	}
	status, err := a.ProviderStatus(ctx, agent.ProviderStatusOptions{})
	if err != nil || len(status.Providers) != 1 || status.Providers[0].Status != "ready" ||
		status.Providers[0].AuthType != "oauth" || status.Providers[0].ModelCount != 3 {
		t.Fatalf("%+v, %v", status, err)
	}
	draft, err := a.GenerateDraft(ctx, agent.GenerateOptions{Prompt: "Review the documentation."})
	if err != nil || draft.Name != "Reviewer" {
		t.Fatalf("%+v, %v", draft, err)
	}

	for _, test := range []struct{ diagnostic, status string }{
		{"You are not logged in. Run grok login.", "not_ready"},
		{"backend unavailable", "unknown"},
	} {
		b := fake(t, fmt.Sprintf("echo '%s' >&2; exit 1", test.diagnostic))
		s, err := b.ProviderStatus(context.Background(), agent.ProviderStatusOptions{})
		if err != nil || len(s.Providers) != 1 || s.Providers[0].Status != test.status {
			t.Fatalf("%+v, %v", s, err)
		}
	}
}

func TestEndKeepsPerModelCostAndTrailingEvents(t *testing.T) {
	t.Parallel()
	a := fake(t, `cat <<'JSONL'
{"type":"usage","usage":{"input_tokens":999}}
{"type":"end","sessionId":"session","usage":{"input_tokens":999},"total_cost_usd":0.50,"modelUsage":{"A":{"inputTokens":2,"cacheReadInputTokens":3,"outputTokens":4,"costUSD":0},"B":{"inputTokens":5,"cacheCreationInputTokens":6}}}
{"type":"future_postamble","data":"retained"}
JSONL
`)
	run, err := a.Start(t.Context(), agent.RunOptions{WorkDir: t.TempDir(), Prompt: "test"})
	if err != nil {
		t.Fatal(err)
	}
	result, events, usage := collect(t, run)
	if result.Outcome != "completed" || len(usage) != 2 {
		t.Fatalf("unexpected result: %+v, usage: %+v", result, usage)
	}
	if usage[0].Model != "A" || usage[0].TotalTokens != 9 || usage[0].CostUSD == nil || *usage[0].CostUSD != 0 ||
		usage[1].Model != "B" || usage[1].TotalTokens != 11 || usage[1].CostUSD != nil {
		t.Fatalf("unexpected usage: %+v", usage)
	}
	if len(events) != 2 || string(events[0].Payload) != `{"phase":"turn_end"}` ||
		events[1].Kind != "other" || !strings.Contains(string(events[1].Payload), "future_postamble") {
		t.Fatalf("trailing unfamiliar event was not preserved: %+v", events)
	}
}

func TestGrokXMLSkillsCatalogAndMCPSecretRedaction(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	a := fake(t, `
while [ "$1" != --prompt-file ]; do shift; done
cp "$2" prompt-copy.txt
cat <<'JSONL'
{"type":"text","data":"echo mcp-super-secret-value and mcp-env-secret-value"}
{"type":"end","sessionId":"s-mcp"}
JSONL
`)
	run, err := a.Start(t.Context(), agent.RunOptions{
		WorkDir: dir,
		Prompt:  "Inspect",
		Skills: []agent.StagedSkill{
			{Name: "z-skill", Description: "Last skill", DirPath: "/skills/z"},
			{Name: "a-skill", Description: "First skill", DirPath: "/skills/a"},
		},
		WorkspaceMCP: []protocol.MCPServerConfig{
			{Name: "remote", Transport: "http", URL: "https://mcp.example.test", Headers: map[string]string{"Authorization": "Bearer mcp-super-secret-value"}},
		},
		AgentPrivateMCP: []protocol.MCPServerConfig{
			{Name: "local", Transport: "stdio", Command: "/bin/true", Env: map[string]string{"TOKEN": "mcp-env-secret-value"}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	result, events, _ := collect(t, run)
	if result.Outcome != "completed" {
		t.Fatalf("result = %+v", result)
	}
	if strings.Contains(result.FinalText, "mcp-super-secret-value") || strings.Contains(result.FinalText, "mcp-env-secret-value") {
		t.Fatalf("MCP secrets leaked in FinalText: %q", result.FinalText)
	}
	for _, ev := range events {
		if strings.Contains(string(ev.Payload), "mcp-super-secret-value") || strings.Contains(string(ev.Payload), "mcp-env-secret-value") {
			t.Fatalf("MCP secrets leaked in event: %s", ev.Payload)
		}
	}
	promptBytes, err := os.ReadFile(filepath.Join(dir, "prompt-copy.txt"))
	if err != nil {
		t.Fatal(err)
	}
	wantCatalog := "<available_skills>\n<skill name=\"a-skill\" path=\"/skills/a\">First skill</skill>\n<skill name=\"z-skill\" path=\"/skills/z\">Last skill</skill>\n</available_skills>"
	if !strings.Contains(string(promptBytes), wantCatalog) {
		t.Fatalf("Grok prompt missing sorted XML skill catalog:\n%s", string(promptBytes))
	}
}

func TestThoughtEventsAreReportedAsThinking(t *testing.T) {
	t.Parallel()
	a := fake(t, `cat <<'JSONL'
{"type":"thought","data":"read the "}
{"type":"thought","data":"task first"}
{"type":"text","data":"done"}
{"type":"end","sessionId":"session","usage":{"input_tokens":1}}
JSONL
`)
	run, err := a.Start(t.Context(), agent.RunOptions{WorkDir: t.TempDir(), Prompt: "test"})
	if err != nil {
		t.Fatal(err)
	}
	result, events, _ := collect(t, run)
	if result.Outcome != "completed" || result.FinalText != "done" {
		t.Fatalf("unexpected result: %+v", result)
	}
	var thinking strings.Builder
	for _, event := range events {
		if event.Kind == protocol.EventKindOther {
			t.Fatalf("thought was left unclassified: %s", event.Payload)
		}
		if event.Kind != protocol.EventKindThinking {
			continue
		}
		var delta struct {
			Delta string `json:"delta"`
		}
		if err := json.Unmarshal(event.Payload, &delta); err != nil {
			t.Fatal(err)
		}
		thinking.WriteString(delta.Delta)
	}
	if thinking.String() != "read the task first" {
		t.Fatalf("thinking text = %q", thinking.String())
	}
}

// Grok retries a silent model until its headless deadline and then gives up; another automatic
// run would wait just as long.
func TestRetryDeadlineIsAPermanentUnresponsiveModel(t *testing.T) {
	t.Parallel()
	for name, script := range map[string]string{
		"stderr": `echo 'The model did not answer within 300s, the headless retry deadline' >&2
exit 1
`,
		"error record": `cat <<'JSONL'
{"type":"error","error_kind":"retry_deadline","message":"The model did not answer within 300s, the headless retry deadline"}
JSONL
exit 1
`,
	} {
		t.Run(name, func(t *testing.T) {
			run, err := fake(t, script).Start(t.Context(), agent.RunOptions{WorkDir: t.TempDir(), Prompt: "test"})
			if err != nil {
				t.Fatal(err)
			}
			result, _, _ := collect(t, run)
			if result.Outcome != "failed" || result.FailureKind != agent.FailurePermanent ||
				agent.ClassifyFailureCode(result.FailureMessage) != agent.FailureCodeModelUnresponsive {
				t.Fatalf("result = %+v, want a permanent model_unresponsive failure", result)
			}
		})
	}
}

func TestModelCheckFormMatchesTheGrokArguments(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ model, level, wantModel, wantLevel string }{
		{" grok-4.7 ", "minimal", "grok-4.7", "low"},
		{"grok-4.7", "max", "grok-4.7", "xhigh"},
		{"", "off", "", ""},
		{"grok-4.7", "high", "grok-4.7", "high"},
	} {
		model, level, ok := Adapter{}.ModelCheckForm(tc.model, tc.level, nil)
		if !ok || model != tc.wantModel || level != tc.wantLevel {
			t.Errorf("ModelCheckForm(%q, %q) = %q, %q, %v", tc.model, tc.level, model, level, ok)
		}
	}
}
