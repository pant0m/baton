package service

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestRepositoryIndexSizeErrorMapsToURLValidation(t *testing.T) {
	t.Parallel()
	pgErr := &pgconn.PgError{Code: "54000"}
	err := projectResourceWriteError("add project resource", fmt.Errorf("insert: %w", pgErr))
	var validation ErrValidation
	if !errors.As(err, &validation) || validation.Field != "url" {
		t.Fatalf("index size error = %v, want validation on url", err)
	}
}

func TestRepositorySSHMatchesGitDestination(t *testing.T) {
	t.Parallel()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skipf("git is unavailable: %v", err)
	}
	dir := t.TempDir()
	ssh := filepath.Join(dir, "fake-ssh")
	script := "#!/bin/sh\nprintf 'ssh-arg:%s\\n' \"$@\" >&2\nexit 1\n"
	if err := os.WriteFile(ssh, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ url, destination string }{
		{"ssh://host/repo", "host"},
		{"ssh://git_user.name-1@[2001:db8::1]:2222/repo.git", "git_user.name-1@2001:db8::1"},
		{"git_user.name-1@host-1.example:Org/Repo.git", "git_user.name-1@host-1.example"},
		{"ssh://git@github.com:22/a/b.git", "git@github.com"},
		{"git@github.com:a/b.git", "git@github.com"},
		{"git@host:/srv/git/repo.git", "git@host"},
	} {
		t.Run(tc.url, func(t *testing.T) {
			validated, err := validateRepositoryURL(tc.url)
			if err != nil || validated != tc.destination {
				t.Fatalf("validated destination = %q, %v, want %q", validated, err, tc.destination)
			}
			cmd := exec.CommandContext(t.Context(), git, "ls-remote", "--", tc.url)
			cmd.Dir = dir
			cmd.Env = []string{
				"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_CEILING_DIRECTORIES=" + dir,
				"GIT_ALLOW_PROTOCOL=ssh", "GIT_SSH=" + ssh, "GIT_SSH_VARIANT=ssh",
			}
			output, err := cmd.CombinedOutput()
			if err == nil {
				t.Fatalf("git ls-remote succeeded with fake ssh: %s", output)
			}
			var args []string
			for line := range strings.SplitSeq(string(output), "\n") {
				if arg, ok := strings.CutPrefix(line, "ssh-arg:"); ok {
					args = append(args, arg)
				}
			}
			if len(args) < 2 {
				t.Fatalf("expected a destination and remote command from git: %s", output)
			}
			destination := args[len(args)-2]
			host := destination[strings.LastIndexByte(destination, '@')+1:]
			if destination != validated || strings.HasPrefix(destination, "-") || strings.HasPrefix(host, "-") {
				t.Errorf("git ssh destination = %q, want %q", destination, validated)
			}
		})
	}
}
