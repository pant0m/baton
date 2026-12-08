//go:build unix

package catalog

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"baton/server/pkg/agent"
	"baton/server/pkg/agent/internal/cliproc"
)

func writeCLI(t *testing.T, path, script string) {
	t.Helper()
	if err := os.WriteFile(path, []byte("#!/bin/sh\nset -eu\n"+script+"\n"), 0700); err != nil {
		t.Fatal(err)
	}
}

func TestHeadlessCommands(t *testing.T) {
	t.Parallel()
	const prompt = "reply to this"
	for _, tc := range []struct {
		kind, managed string
		args          []string
	}{
		{"opencode", "--format=text", []string{"run", "--format", "json", "--model", "model", "--session", "previous", "--extra", prompt}},
		{"gemini", "-pother", []string{"-p", prompt, "--output-format", "stream-json", "--yolo", "--model", "model", "--resume", "previous", "--extra"}},
		{"cursor_cli", "--resume=other", []string{"--print", "--output-format", "stream-json", "--force", "--model", "model", "--resume", "previous", "--extra", prompt}},
		{"qwen", "--output-format=text", []string{"-p", prompt, "--output-format", "stream-json", "--yolo", "--model", "model", "--resume", "previous", "--extra"}},
		{"copilot", "--allow-all-tools", []string{"-p", prompt, "--allow-all-tools", "--model", "model", "--extra"}},
		{"cline", "-y", []string{"-y", "--output-format", "stream-json", "--extra", prompt}},
		{"amp", "--stream-json", []string{"-x", prompt, "--stream-json", "--dangerously-allow-all", "--extra"}},
		{"kiro", "--trust-all-tools", []string{"chat", "--no-interactive", "--trust-all-tools", "--model", "model", "--extra", prompt}},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			dir := t.TempDir()
			binary := filepath.Join(dir, "cli")
			writeCLI(t, binary, `if [ "$1" = "--version" ]; then echo 'cli v2.3.4'; exit 0; fi
case "$*" in
  *"Create a Baton agent"*) test -z "${BATON_RUN_TOKEN+x}"
    case " $* " in *" --yolo "*|*" --force "*|*" --allow-all-tools "*|*" -y "*|*" --dangerously-allow-all "*|*" --trust-all-tools "*) exit 4;; esac
    echo '{"name":"A","description":"D","instructions":"I","suggested_skill_ids":[]}'
    exit 0;;
esac
printf '%s\n' "$@" > args
printf '  first\n\n    %s\n' "$BATON_RUN_TOKEN"`)
			adapter, err := New(tc.kind, Options{Binary: binary})
			if err != nil {
				t.Fatal(err)
			}
			probe, err := adapter.Probe(t.Context())
			if err != nil || !probe.Available || probe.CLIKind != tc.kind || probe.Version != "2.3.4" {
				t.Fatalf("probe = %+v, %v", probe, err)
			}
			opts := agent.RunOptions{WorkDir: dir, Prompt: prompt, SessionID: "previous", Model: "model", CustomArgs: []string{tc.managed}, BatonEnv: agent.BatonRunEnv{RunToken: "hidden-credential"}}
			if _, err := adapter.Start(t.Context(), opts); err == nil || !strings.Contains(err.Error(), "Baton-managed") {
				t.Fatalf("managed argument accepted: %v", err)
			}
			opts.CustomArgs = []string{"--extra"}
			session, err := adapter.Start(t.Context(), opts)
			if err != nil {
				t.Fatal(err)
			}
			result, err := cliproc.Drain(session)
			if err != nil || result.Outcome != "completed" || result.FinalText != "  first\n\n    [REDACTED]" {
				t.Fatalf("result = %+v, %v", result, err)
			}
			data, err := os.ReadFile(filepath.Join(dir, "args"))
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n"); !slices.Equal(got, tc.args) {
				t.Errorf("args = %q, want %q", got, tc.args)
			}
			draft, err := adapter.GenerateDraft(t.Context(), agent.GenerateOptions{Prompt: prompt, Timeout: time.Second * 5})
			if err != nil || draft.Name != "A" {
				t.Fatalf("draft = %+v, %v", draft, err)
			}
		})
	}
}

func TestCursorExecutableSelection(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	writeCLI(t, filepath.Join(dir, "agent"), "echo 1.2.3")
	adapter, err := New(agent.KindCursor, Options{})
	if err != nil {
		t.Fatal(err)
	}
	probe, err := adapter.Probe(t.Context())
	if err != nil || probe.Version != "1.2.3" {
		t.Fatalf("fallback probe = %+v, %v", probe, err)
	}
	writeCLI(t, filepath.Join(dir, "cursor-agent"), "echo 2.3.4")
	probe, err = adapter.Probe(t.Context())
	if err != nil || probe.Version != "2.3.4" {
		t.Fatalf("primary probe = %+v, %v", probe, err)
	}
}

func TestStreamCLIHandlesSplitSecretsAndFailure(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	binary := filepath.Join(dir, "gemini")
	writeCLI(t, binary, `cat <<'JSON'
{"type":"message","role":"assistant","content":"one secret-","delta":true}
{"type":"message","role":"assistant","content":"value here","delta":true}
{"type":"result","status":"error","error":{"message":"invalid api key secret-value"}}
JSON`)
	adapter, err := New(agent.KindGemini, Options{Binary: binary})
	if err != nil {
		t.Fatal(err)
	}
	session, err := adapter.Start(t.Context(), agent.RunOptions{WorkDir: dir, Prompt: "x", EnvVars: map[string]string{"EXAMPLE_KEY": "secret-value"}})
	if err != nil {
		t.Fatal(err)
	}
	for event := range session.Events() {
		if strings.Contains(string(event.Payload), "secret-") || strings.Contains(string(event.Payload), "value here") {
			t.Fatalf("credential fragment in event %s", event.Payload)
		}
	}
	result, err := session.Wait()
	if err != nil || result.Outcome != "failed" || result.FinalText != "one [REDACTED] here" || result.FailureMessage != "invalid api key [REDACTED]" {
		t.Fatalf("result = %+v, %v", result, err)
	}
}
