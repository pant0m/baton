package claude

import (
	"strings"
	"testing"

	"baton/server/pkg/agent"
)

func TestCustomArgsCannotOverrideManagedFlags(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{
		{"--permission-mode", "default"},
		{"--dangerously-skip-permissions"},
		{"--mcp-config", "/tmp/x.json"},
		{"--strict-mcp-config"},
		{"--output-format=text"},
		{"--input-format", "text"},
		{"--resume", "other"},
		{"--session-id", "s"},
		{"-p"},
		{"--print"},
	} {
		_, err := Adapter{BinaryPath: "/nonexistent/claude"}.Start(t.Context(), agent.RunOptions{WorkDir: t.TempDir(), Prompt: "p", CustomArgs: args})
		if err == nil || !strings.HasPrefix(err.Error(), "invalid args:") || agent.ClassifyFailure(err.Error()) != agent.FailurePermanent {
			t.Errorf("custom args %q: err = %v", args, err)
		}
	}
	if err := managedFlags.Validate([]string{"--max-turns", "3"}); err != nil {
		t.Fatalf("ordinary custom args rejected: %v", err)
	}
}

func TestCredentialsNeverEnterArgv(t *testing.T) {
	t.Parallel()
	_, err := Adapter{BinaryPath: "/nonexistent/claude"}.Start(t.Context(), agent.RunOptions{
		WorkDir: t.TempDir(), Prompt: "p", Model: "model-hunter22", EnvVars: map[string]string{"API_TOKEN": "model-hunter22"},
	})
	if err == nil || err.Error() != "Claude argument contains a credential" {
		t.Fatalf("err = %v", err)
	}
}
