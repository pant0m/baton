package daemon

import (
	"errors"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

func TestGitRunnerHardening(t *testing.T) {
	t.Setenv("BATON_TOKEN", "bat-secret")
	t.Setenv("GIT_DIR", "/elsewhere")
	t.Setenv("GIT_CONFIG_GLOBAL", "/evil/config")
	env := scrubGitEnv()
	if !slices.Contains(env, "GIT_TERMINAL_PROMPT=0") {
		t.Error("git env lacks GIT_TERMINAL_PROMPT=0")
	}
	if slices.Contains(env, "GIT_CONFIG_NOSYSTEM=1") {
		t.Error("workspace git env must keep system credential helpers for remote clones")
	}
	for _, entry := range env {
		if strings.HasPrefix(entry, "BATON_") || strings.HasPrefix(entry, "GIT_DIR=") || strings.HasPrefix(entry, "GIT_CONFIG_GLOBAL=") {
			t.Errorf("git inherited %s", entry)
		}
	}

	cmd := localGit(WorkspaceConfig{}).Env("GIT_INDEX_FILE=/tmp/index").command(t.Context(), "/repo", []string{"status"})
	if want := []string{"git", "-c", "protocol.file.allow=never", "-c", "core.hooksPath=/dev/null", "-C", "/repo", "status"}; !slices.Equal(cmd.Args, want) {
		t.Errorf("args = %q, want %q", cmd.Args, want)
	}
	if !slices.Contains(cmd.Env, "GIT_INDEX_FILE=/tmp/index") || !slices.Contains(cmd.Env, "GIT_CONFIG_NOSYSTEM=1") {
		t.Error("localGit env missing GIT_INDEX_FILE or GIT_CONFIG_NOSYSTEM=1")
	}
	if cmd = workspaceGit(WorkspaceConfig{AllowFileGitURLs: true}).command(t.Context(), "", []string{"clone"}); slices.Contains(cmd.Args, "protocol.file.allow=never") || slices.Contains(cmd.Args, "-C") {
		t.Errorf("file URLs allowed args = %q", cmd.Args)
	}
	if localGit(WorkspaceConfig{}).timeout != localWorktreeGitTimeout || workspaceGit(WorkspaceConfig{}).timeout != 0 {
		t.Error("unexpected git timeouts")
	}
}

func TestGitRunnerReportsRedactedStderr(t *testing.T) {
	_, err := localGit(WorkspaceConfig{}).Output(t.Context(), t.TempDir(), "ls-remote", "https://user:hunter2@127.0.0.1:9/repo.git")
	var exitErr *exec.ExitError
	if err == nil || !errors.As(err, &exitErr) || strings.Contains(err.Error(), "hunter2") || strings.Contains(err.Error(), "user:") {
		t.Fatalf("err = %v", err)
	}
	for in, want := range map[string]string{
		"fatal: https://u:p@host/x\n\x1b[31mred":   "fatal: https://[REDACTED]@host/x red",
		"ssh://git@host:22/r and http://tok@h/":    "ssh://[REDACTED]@host:22/r and http://[REDACTED]@h/",
		strings.Repeat("é", maxGitDiagnosticBytes): strings.Repeat("é", maxGitDiagnosticBytes/2),
	} {
		if got := redactGitDiagnostic(in); got != want {
			t.Errorf("redactGitDiagnostic(%q) = %q, want %q", in[:min(len(in), 40)], got[:min(len(got), 40)], want[:min(len(want), 40)])
		}
	}
}
