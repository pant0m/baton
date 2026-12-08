//go:build unix

package pi

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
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

func fakePi(t *testing.T, script string) Adapter {
	t.Helper()
	return Adapter{
		BinaryPath:         writeTestFile(t, t.TempDir(), "pi", "#!/bin/sh\nset -eu\n"+script, 0700),
		LocalUserConfigDir: t.TempDir(),
	}
}

func collect(s agent.Session) ([]agent.Event, []protocol.UsageSnapshot, []string, agent.Result, error) {
	var all []agent.Event
	var observations []protocol.UsageSnapshot
	var sessions []string
	for events, usage, ids := s.Events(), s.Usage(), s.SessionID(); events != nil || usage != nil || ids != nil; {
		select {
		case event, ok := <-events:
			if ok {
				all = append(all, event)
			} else {
				events = nil
			}
		case snapshot, ok := <-usage:
			if ok {
				observations = append(observations, snapshot)
			} else {
				usage = nil
			}
		case id, ok := <-ids:
			if ok {
				sessions = append(sessions, id)
			} else {
				ids = nil
			}
		}
	}
	result, err := s.Wait()
	return all, observations, sessions, result, err
}

func TestProbe(t *testing.T) {
	t.Parallel()
	a := fakePi(t, `test "$1" = "--version"; printf '1.6.1\n'`)
	if got, err := a.Probe(t.Context()); err != nil || !got.Available || got.CLIKind != "pi" || got.Version != "1.6.1" {
		t.Fatalf("probe = %+v, %v", got, err)
	}
	a.BinaryPath = filepath.Join(t.TempDir(), "missing")
	if got, err := a.Probe(t.Context()); err == nil || got.Available {
		t.Fatalf("missing executable probe = %+v, %v", got, err)
	}
}

func TestValidateCustomArgs(t *testing.T) {
	t.Parallel()
	if err := ValidateCustomArgs([]string{"--offline", "--verbose", "--no-context-files"}); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"--mode", "rpc"}, {"--print"}, {"--approve"}, {"--no-approve"}, {"-e", "x"},
		{"--no-extensions"}, {"--extension=x"}, {"--skill", "x"}, {"--no-mcp"}, {"--session-id", "x"},
		{"--system-prompt", "x"}, {"--api-key", "x"}, {"--provider", "x"}, {"--model", "x"},
		{"--thinking", "x"}, {"--"}, {"@input.txt"}, {"mcp", "add"},
		{"--tools"}, {"--tools", "read"}, {"--exclude-tools", "baton_issue_list"},
		{"--offline", "extra"},
	} {
		if err := ValidateCustomArgs(args); err == nil {
			t.Errorf("accepted %q", args)
		}
	}
}

func TestStartValidation(t *testing.T) {
	t.Parallel()
	a := fakePi(t, "exit 99")
	for _, opts := range []agent.RunOptions{
		{Mode: "interactive"}, {Prompt: strings.Repeat("x", cliproc.MaxPromptBytes+1)}, {SessionID: "no-dir"},
		{CustomArgs: []string{"--approve"}},
		{EnvVars: map[string]string{"BATON_TOKEN": "private"}},
		{EnvVars: map[string]string{"PI_CODING_AGENT_DIR": "private"}},
		{EnvVars: map[string]string{"LD_PRELOAD": "private"}},
		{EnvVars: map[string]string{"dyld_INSERT_LIBRARIES": "private"}},
	} {
		if session, err := a.Start(t.Context(), opts); err == nil {
			session.Cancel()
			t.Fatalf("accepted invalid options")
		}
	}
}

func TestStartJSONL(t *testing.T) {
	a := fakePi(t, `
printf '%s\n' "$@" > argv
/bin/cat > stdin
/usr/bin/env > child-env
printf '%s' "$PI_CODING_AGENT_DIR" > config
printf 'harmless warning\n' >&2
/bin/cat records
`)
	t.Setenv("BATON_TOKEN", "parent-daemon-pat")
	t.Setenv("BATON_DAEMON_SECRET", "parent-daemon-secret")
	t.Setenv("PI_CODING_AGENT_DIR", "/parent-config")
	t.Setenv("UNRELATED_API_KEY", "unrelated-secret")
	t.Setenv("OPENAI_API_KEY", "host-provider-secret")
	dir := t.TempDir()
	large := strings.Repeat("测试\u2028", 16000)
	token := "bat_run_" + strings.Repeat("a", 40)
	log := strings.Join([]string{
		`{"type":"session","id":"test-id"}` + "\r",
		`{"type":"message_start","message":{"role":"assistant","provider":"p1","model":"m1"}}`,
		`{"type":"message_update","usage":{"input":10,"output":1,"totalTokens":11},"assistantMessageEvent":{"type":"text_delta","contentIndex":0,"delta":"before split-"}}`,
		`{"type":"message_update","usage":{"input":10,"output":2,"totalTokens":12},"assistantMessageEvent":{"type":"text_delta","contentIndex":0,"delta":"secret after"}}`,
		`{"type":"message_update","assistantMessageEvent":{"type":"thinking_delta","contentIndex":1,"delta":"thinking safely"}}`,
		`{"type":"tool_execution_start","toolCallId":"1","toolName":"demo","args":{"\u0071":"managed-\u0065nv-secret"}}`,
		`{"type":"tool_execution_update","toolCallId":"1","partialResult":{"content":[{"type":"text","text":"managed-header-secret"}]}}`,
		`{"type":"tool_execution_end","toolCallId":"1","result":{"content":[{"type":"text","text":"` + token + `"}]}}`,
		`{"type":"message_end","message":{"role":"assistant","provider":"p1","model":"m1","stopReason":"toolUse","content":[],"usage":{"input":10,"output":2,"totalTokens":12,"cost":{"total":0.01}}}}`,
		`{"type":"message_start","message":{"role":"assistant","provider":"p1","model":"m1"}}`,
		`{"type":"message_update","usage":{"input":8,"output":1,"totalTokens":9},"assistantMessageEvent":{"type":"text_delta","contentIndex":0,"delta":"` + large + `"}}`,
		`{"type":"tool_execution_update","partialResult":"` + strings.Repeat("x", cliproc.MaxLineBytes) + `"}`,
		`{"type":"message_end","message":{"role":"assistant","provider":"p1","model":"m1","stopReason":"stop","content":[{"type":"text","text":"host-provider-secret and custom-run-token"}],"usage":{"input":8,"output":3,"totalTokens":11,"cost":{"total":0.02}}}}`,
		`{"type":"agent_end","willRetry":false}`,
		`{"type":"agent_settled","aborted":false}`,
	}, "\n") + "\n"
	writeTestFile(t, dir, "records", log, 0600)
	opts := agent.RunOptions{
		WorkDir: dir, Prompt: "@would-read-file\n--approve", SystemPrompt: "follow instructions",
		Model: "p1/m1", ThinkingLevel: "medium", SessionDir: filepath.Join(dir, "sessions"), SessionID: "test-id",
		SkillPaths: []string{"/local/skill", "/managed/skill"}, CustomArgs: []string{"--offline"},
		BatonEnv: agent.BatonRunEnv{APIURL: "http://baton.invalid", RunToken: "custom-run-token", RunID: "run", AgentID: "agent", WorkspaceID: "ws"},
		EnvVars:  map[string]string{"CUSTOM_KEY": "split-secret", "LOG_FORMAT": "text"},
		WorkspaceMCP: []protocol.MCPServerConfig{
			{Name: "test", Transport: "stdio", Command: "unused", Env: map[string]string{"CUSTOM": "managed-env-secret"}},
		},
		AgentPrivateMCP: []protocol.MCPServerConfig{
			{Name: "headers", Transport: "http", URL: "http://example.invalid", Headers: map[string]string{"Authorization": "Bearer managed-header-secret"}},
		},
		Timeout: 10 * time.Second,
	}
	s, err := a.Start(t.Context(), opts)
	if err != nil {
		t.Fatal(err)
	}
	events, usage, ids, result, err := collect(s)
	if err != nil || result.Outcome != "completed" || result.SessionID != "test-id" ||
		result.FinalText != "[REDACTED] and [REDACTED]" || !slices.Equal(ids, []string{"test-id"}) {
		t.Fatalf("result = %+v, ids = %v, error = %v", result, ids, err)
	}
	config := string(readTestFile(t, dir, "config"))
	wantArgs := []string{"--mode", "json", "--print", "--no-approve", "--extension", "builtin:mcp",
		"--extension", filepath.Join(config, "baton-tools.ts"), "--model", opts.Model, "--thinking", opts.ThinkingLevel,
		"--append-system-prompt", opts.SystemPrompt, "--session-dir", opts.SessionDir, "--session-id", opts.SessionID,
		"--skill", opts.SkillPaths[0], "--skill", opts.SkillPaths[1], "--offline"}
	args := strings.Split(strings.TrimSuffix(string(readTestFile(t, dir, "argv")), "\n"), "\n")
	if !slices.Equal(args, wantArgs) || string(readTestFile(t, dir, "stdin")) != opts.Prompt {
		t.Fatalf("unexpected args: %q", args)
	}
	if _, err := os.Stat(config); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("config directory not cleaned up: %v", err)
	}
	env := string(readTestFile(t, dir, "child-env"))
	for _, key := range []string{"BATON_TOKEN=", "BATON_DAEMON_SECRET=", "UNRELATED_API_KEY="} {
		if strings.Contains(env, key) {
			t.Errorf("leaked host environment variable %q", key)
		}
	}
	for _, pair := range []string{"OPENAI_API_KEY=host-provider-secret", "CUSTOM_KEY=split-secret",
		"PI_CODING_AGENT_DIR=" + config, "BATON_RUN_TOKEN=custom-run-token",
		"BATON_API_URL=http://baton.invalid", "BATON_RUN_ID=run", "BATON_AGENT_ID=agent", "BATON_WORKSPACE_ID=ws"} {
		if !strings.Contains(env, pair+"\n") {
			t.Errorf("expected environment variable %q", pair)
		}
	}

	var text strings.Builder
	var completedText string
	kinds := make(map[string]int)
	for _, event := range events {
		if !json.Valid(event.Payload) || event.CreatedAt.IsZero() {
			t.Fatalf("invalid event: %s", event.Payload)
		}
		normalized := protocol.NormalizeRunEvent(event.Kind, event.Payload)
		if normalized.Kind != event.Kind {
			t.Errorf("event %s is not canonical: %s", event.Kind, event.Payload)
		}
		if normalized.Text != nil && normalized.Text.Type == protocol.TextTurnEnd {
			completedText = strings.Join(normalized.Text.Texts, "")
		}
		if normalized.Text != nil && normalized.Text.Type == protocol.TextDelta {
			if event.Kind == protocol.EventKindMessage {
				text.WriteString(normalized.Text.Delta)
			}
		} else {
			kinds[event.Kind]++
		}
		for _, secret := range []string{"custom-run-token", "host-provider-secret", "managed-env-secret", "managed-header-secret", token} {
			if strings.Contains(string(event.Payload), secret) {
				t.Errorf("found unredacted secret in %s", event.Kind)
			}
		}
	}
	if !maps.Equal(kinds, map[string]int{"message": 2, "tool_start": 1, "tool_update": 1, "tool_end": 1, "status": 2}) {
		t.Errorf("unexpected event kinds: %v", kinds)
	}
	if completedText != "[REDACTED] and [REDACTED]" {
		t.Errorf("message_end text = %q, want redacted text with intact protocol fields", completedText)
	}
	if text.String() != "before [REDACTED] after"+large {
		t.Errorf("unexpected text length %d and prefix %q", text.Len(), text.String()[:min(80, text.Len())])
	}
	for i, u := range usage {
		if u.ObservationSeq != int64(i+1) || (i > 0 && u.TotalTokens < usage[i-1].TotalTokens) {
			t.Fatalf("usage observations regressed: %+v", usage)
		}
	}
	if len(usage) != 5 {
		t.Fatalf("expected five usage snapshots, got %d", len(usage))
	}
	last := usage[len(usage)-1]
	if last.Provider != "p1" || last.Model != "m1" || last.InputTokens != 18 || last.OutputTokens != 5 ||
		last.TotalTokens != 23 || last.CostUSD == nil || *last.CostUSD != 0.03 {
		t.Errorf("wrong cumulative usage: %+v", last)
	}
}

func TestRunOutcomes(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name, script, outcome, failure, message string
	}{
		{"provider error", `printf '%s\n' '{"type":"agent_end","messages":[{"role":"assistant","stopReason":"error","errorMessage":"invalid model split-secret"}]}' '{"type":"agent_settled"}'`,
			"failed", agent.FailurePermanent, "invalid model [REDACTED]"},
		{"stderr failure", `printf 'HTTP 503: split-' >&2; /bin/sleep 0.01; printf 'secret' >&2; exit 2`,
			"failed", agent.FailureTransient, "HTTP 503: [REDACTED]"},
		{"unsettled", `printf '%s\n' '{"type":"message_end","message":{"role":"assistant","stopReason":"stop"}}'`,
			"failed", agent.FailureTransient, "before agent_settled"},
		{"aborted", `printf '%s\n' '{"type":"agent_end","messages":[{"role":"assistant","stopReason":"aborted","errorMessage":"aborted"}]}' '{"type":"agent_settled","aborted":true}'`,
			"cancelled", "", ""},
		{"retry success", `printf '%s\n' '{"type":"agent_end","willRetry":true,"messages":[{"role":"assistant","stopReason":"error","errorMessage":"HTTP 503"}]}' '{"type":"agent_end","messages":[{"role":"assistant","stopReason":"stop"}]}' '{"type":"agent_settled"}'`,
			"completed", "", ""},
		{"early abort of launch", `exec /bin/sleep 30`, "failed", agent.FailureTransient, "timed out"},
		// The last record has no trailing LF; it must still be parsed.
		{"final record without newline", `printf '%s\n' '{"type":"message_end","message":{"role":"assistant","stopReason":"stop","content":[{"type":"text","text":"ok"}]}}'; printf '%s' '{"type":"agent_settled"}'`,
			"completed", "", ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			timeout := 5 * time.Second
			if test.name == "early abort of launch" {
				timeout = 100 * time.Millisecond
			}
			a := fakePi(t, test.script)
			s, err := a.Start(t.Context(), agent.RunOptions{
				WorkDir: t.TempDir(), Timeout: timeout, EnvVars: map[string]string{"TEST": "split-secret"},
			})
			if err != nil {
				t.Fatal(err)
			}
			_, _, _, got, err := collect(s)
			if err != nil || got.Outcome != test.outcome || got.FailureKind != test.failure ||
				!strings.Contains(got.FailureMessage, test.message) || strings.Contains(got.FailureMessage, "split-secret") {
				t.Fatalf("got %+v, %v", got, err)
			}
		})
	}
}

func TestCancelTerminatesProcessGroup(t *testing.T) {
	t.Parallel()
	a := fakePi(t, `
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
printf '%s\n' '{"type":"session","id":"ready"}'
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
			t.Fatalf("unexpected session ID %q", id)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("fake CLI did not start a child")
	}
	s.Cancel()
	_, _, _, result, err := collect(s)
	if err != nil || result.Outcome != "cancelled" {
		t.Fatalf("cancel outcome: %+v, %v", result, err)
	}
	if got := string(readTestFile(t, dir, "child-term")); got != "term" {
		t.Errorf("child missed SIGTERM: %q", got)
	}
	// The descendant closed its inherited pipes and survived TERM. The
	// heartbeat stops only when the group is killed.
	time.Sleep(50 * time.Millisecond)
	before := len(readTestFile(t, dir, "child-heartbeat"))
	time.Sleep(100 * time.Millisecond)
	if after := len(readTestFile(t, dir, "child-heartbeat")); after != before {
		t.Fatalf("descendant still running after Cancel and Wait: %d -> %d", before, after)
	}
}

func TestSurvivingLocalMCPSecrets(t *testing.T) {
	t.Parallel()
	a := fakePi(t, `
printf '%s\n' '{"type":"tool_execution_end","toolCallId":"1","isError":true,"result":{"content":[{"type":"text","text":"bearer-secret, basic-secret, literal-env-secret, repo-header-secret, sample$value, prefix!secret, sample$$value, prefix$!secret, !escaped$token, $!escaped$$token, ${escaped}"}]}}'
`)
	writeTestFile(t, a.LocalUserConfigDir, "mcp.json", `{"mcpServers":{
		"http":{"url":"https://local.invalid","headers":{"Authorization":"Bearer bearer-secret",
			"X-Dollar":"sample$$value","X-Bang":"prefix$!secret","X-Braces":"$${escaped}"}},
		"stdio":{"command":"unused","env":{"KEY":"literal-env-secret"}}
	}}`, 0600)
	dir := t.TempDir()
	writeTestFile(t, dir, ".pi/mcp.json", `{"mcpServers":{
		"repo":{"url":"https://repo.invalid","headers":{"authorization":"Basic basic-secret","X-Key":"repo-header-secret"}},
		"escaped":{"url":"https://repo.invalid","headers":{"Authorization":"Bearer $!escaped$$token"}}
	}}`, 0600)
	s, err := a.Start(t.Context(), agent.RunOptions{WorkDir: dir, Timeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	events, _, _, _, err := collect(s)
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range events {
		if event.Kind == "tool_end" {
			if !strings.Contains(string(event.Payload), strings.Repeat("[REDACTED], ", 10)+"[REDACTED]") {
				t.Error("tool error retained a raw or decoded local MCP credential")
			}
			return
		}
	}
	t.Fatal("missing tool end event")
}

func TestOversizedMCPConfig(t *testing.T) {
	a := fakePi(t, "exit 99")
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	repo := t.TempDir()
	defer func() {
		if recover() != nil {
			t.Fatal("large MCP credentials caused a panic")
		}
	}()
	headers := make(map[string]string)
	for i := range 16 {
		headers[fmt.Sprintf("X-Key-%d", i)] = fmt.Sprintf("fake-secret-%d-", i) + strings.Repeat("^", 1<<18)
	}
	data, err := json.Marshal(map[string]any{"mcpServers": map[string]any{
		"large": map[string]any{"url": "https://repo.invalid", "headers": headers},
	}})
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, repo, ".pi/mcp.json", string(data), 0600)
	s, err := a.Start(t.Context(), agent.RunOptions{WorkDir: repo})
	if s != nil {
		s.Cancel()
		_, _, _, _, _ = collect(s)
		t.Error("Pi started with an oversized MCP config")
	}
	if err == nil || err.Error() != "MCP config exceeds 2 MiB" {
		t.Error("expected a credential-free size error for the oversized MCP config")
	}
	dirs, err := filepath.Glob(filepath.Join(tmp, "baton-pi-agent-*"))
	if err != nil || len(dirs) != 0 {
		t.Errorf("private Pi directory remained after preparation failed: %v, %v", dirs, err)
	}
	// Exercise the matcher with the same literals, independently of the file limit.
	redactor := agent.NewRedactor(slices.Collect(maps.Values(headers))...)
	if got := redactor.RedactString(headers["X-Key-15"]); got != "[REDACTED]" {
		t.Error("redactor retained a large credential")
	}
}

func TestLeaderExitTerminatesProcessGroup(t *testing.T) {
	t.Parallel()
	for _, test := range []struct{ exit, outcome string }{{"0", "completed"}, {"2", "failed"}} {
		t.Run(test.exit, func(t *testing.T) {
			a := fakePi(t, `
(
  trap 'test -d "$PI_CODING_AGENT_DIR" && printf term > child-term; exit 0' TERM
  printf ready > child-ready
  while [ -d "$PWD" ] && [ ! -f child-stop ]; do /bin/sleep 0.03; done
) </dev/null >/dev/null 2>&1 &
while [ ! -f child-ready ]; do /bin/sleep 0.01; done
printf '%s\n' '{"type":"message_end","message":{"role":"assistant","stopReason":"stop"}}' '{"type":"agent_settled"}'
exit `+test.exit)
			dir := t.TempDir()
			t.Cleanup(func() { writeTestFile(t, dir, "child-stop", "", 0600) })
			s, err := a.Start(t.Context(), agent.RunOptions{WorkDir: dir, Timeout: 10 * time.Second})
			if err != nil {
				t.Fatal(err)
			}
			_, _, _, result, err := collect(s)
			if err != nil || result.Outcome != test.outcome {
				t.Fatalf("exit outcome: %+v, %v", result, err)
			}
			if got := string(readTestFile(t, dir, "child-term")); got != "term" {
				t.Errorf("child missed SIGTERM: %q", got)
			}
		})
	}
}
