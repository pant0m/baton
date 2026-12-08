package grok

import (
	"strings"
	"testing"

	"baton/server/pkg/agent"
)

func TestCustomArgsCannotOverrideManagedFlags(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{
		{"--permission-mode", "default"},
		{"--output-format", "json"},
		{"--cwd", "/"},
		{"--resume", "s"},
		{"--prompt-file", "/etc/passwd"},
		{"-p", "hi"},
		{"--mcp-config", "x"},
	} {
		_, err := Adapter{BinaryPath: "/nonexistent/grok"}.Start(t.Context(), agent.RunOptions{WorkDir: t.TempDir(), Prompt: "p", CustomArgs: args})
		if err == nil || !strings.HasPrefix(err.Error(), "invalid args:") || agent.ClassifyFailure(err.Error()) != agent.FailurePermanent {
			t.Errorf("custom args %q: err = %v", args, err)
		}
	}
	if err := managedFlags.Validate([]string{"--max-turns", "2"}); err != nil {
		t.Fatalf("ordinary custom args rejected: %v", err)
	}
}

func TestCredentialsNeverEnterArgv(t *testing.T) {
	t.Parallel()
	_, err := Adapter{BinaryPath: "/nonexistent/grok"}.Start(t.Context(), agent.RunOptions{
		WorkDir: t.TempDir(), Prompt: "p", Model: "model-hunter22", EnvVars: map[string]string{"API_TOKEN": "model-hunter22"},
	})
	if err == nil || err.Error() != "Grok argument contains a credential" {
		t.Fatalf("err = %v", err)
	}
}
