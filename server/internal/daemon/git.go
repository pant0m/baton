package daemon

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"baton/server/pkg/agent"
)

const maxGitDiagnosticBytes = 2048

// gitEnvAllowlist is the only host environment Git inherits. Everything else,
// including GIT_DIR-style overrides and Baton or agent credentials, is dropped.
var gitEnvAllowlist = []string{"PATH", "HOME", "USER", "TMPDIR", "LANG", "LC_ALL", "SSH_AUTH_SOCK", "GIT_SSH_COMMAND"}

// gitRunner runs Git under the daemon's hardening: no terminal prompts, no
// system configuration, no hooks, no file:// transport unless allowed, a
// scrubbed environment, a timeout, and redacted diagnostics.
type gitRunner struct {
	allowFileURLs bool
	timeout       time.Duration
	env           []string
	redactors     []*agent.Redactor
	authHint      string
}

// workspaceGit prepares and fetches repositories; the caller's context bounds
// clones, which can legitimately take long.
func workspaceGit(cfg WorkspaceConfig) gitRunner {
	return gitRunner{allowFileURLs: cfg.AllowFileGitURLs}
}

// localGit operates on a local repository and its worktrees without consulting
// host system gitconfig.
func localGit(cfg WorkspaceConfig) gitRunner {
	return gitRunner{
		allowFileURLs: cfg.AllowFileGitURLs,
		timeout:       localWorktreeGitTimeout,
		env:           []string{"GIT_CONFIG_NOSYSTEM=1"},
	}
}

// Env returns a runner that adds Git variables such as GIT_INDEX_FILE.
func (g gitRunner) Env(env ...string) gitRunner {
	g.env = append(append([]string(nil), g.env...), env...)
	return g
}

// Scope the header to the repository and the lifetime of this git process.
func (g gitRunner) withRemoteAuth(remote string, info remoteRepoInfo) gitRunner {
	u, err := url.Parse(remote)
	if err == nil && u.Scheme == "http" && info.Token != "" {
		g.authHint = "repository tokens require HTTPS"
	}
	if err != nil || u.User != nil || u.Scheme != "https" || info.Token == "" {
		return g
	}
	user := "x-access-token"
	if info.Provider == "gitlab" {
		user = "oauth2"
	}
	basic := base64.StdEncoding.EncodeToString([]byte(user + ":" + info.Token))
	index := 2 * len(g.redactors)
	g.redactors = append(slices.Clone(g.redactors), agent.NewRedactor(info.Token, basic))
	g.authHint = "authenticated Git redirects are disabled; use the final HTTPS repository URL"
	return g.Env(
		"GIT_TRACE2=0", "GIT_TRACE2_EVENT=0", "GIT_TRACE2_PERF=0",
		"GIT_CONFIG_COUNT="+strconv.Itoa(index+2),
		"GIT_CONFIG_KEY_"+strconv.Itoa(index)+"=http."+remote+".extraHeader",
		"GIT_CONFIG_VALUE_"+strconv.Itoa(index)+"=Authorization: Basic "+basic,
		"GIT_CONFIG_KEY_"+strconv.Itoa(index+1)+"=http."+remote+".followRedirects",
		"GIT_CONFIG_VALUE_"+strconv.Itoa(index+1)+"=false",
	)
}

func (g gitRunner) redact(s string) string {
	for _, redactor := range g.redactors {
		s = redactor.RedactString(s)
	}
	return s
}

// scrubGitEnv returns the allowlisted host environment with Git's
// non-interactive setting while preserving system credential helpers for remote clones.
func scrubGitEnv() []string {
	env := []string{"GIT_TERMINAL_PROMPT=0"}
	for _, key := range gitEnvAllowlist {
		if value, ok := os.LookupEnv(key); ok {
			env = append(env, key+"="+value)
		}
	}
	return env
}

func (g gitRunner) command(ctx context.Context, dir string, args []string) *exec.Cmd {
	full := make([]string, 0, len(args)+6)
	if !g.allowFileURLs {
		full = append(full, "-c", "protocol.file.allow=never")
	}
	full = append(full, "-c", "core.hooksPath=/dev/null")
	if dir != "" {
		full = append(full, "-C", dir)
	}
	cmd := exec.CommandContext(ctx, "git", append(full, args...)...)
	cmd.Env = append(scrubGitEnv(), g.env...)
	cmd.WaitDelay = time.Second
	return cmd
}

func (g gitRunner) context(ctx context.Context) (context.Context, context.CancelFunc) {
	if g.timeout > 0 {
		return context.WithTimeout(ctx, g.timeout)
	}
	return context.WithCancel(ctx)
}

// Raw runs git in dir ("" for the current directory) and returns stdout. A
// failure carries Git's redacted stderr and wraps the *exec.ExitError.
func (g gitRunner) Raw(ctx context.Context, dir string, args ...string) ([]byte, error) {
	ctx, cancel := g.context(ctx)
	defer cancel()
	cmd := g.command(ctx, dir, args)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if g.authHint != "" {
			err = fmt.Errorf("%w (%s)", err, g.authHint)
		}
		if diagnostic := redactGitDiagnostic(g.redact(stderr.String())); diagnostic != "" {
			return out, fmt.Errorf("git command failed: %w: %s", err, diagnostic)
		}
		return out, fmt.Errorf("git command failed: %w", err)
	}
	return out, nil
}

// Output is Raw with surrounding whitespace trimmed.
func (g gitRunner) Output(ctx context.Context, dir string, args ...string) (string, error) {
	out, err := g.Raw(ctx, dir, args...)
	return strings.TrimSpace(string(out)), err
}

// Combined returns stdout and stderr together, for callers that inspect Git's
// messages, and the unwrapped run error.
func (g gitRunner) Combined(ctx context.Context, dir string, args ...string) (string, error) {
	ctx, cancel := g.context(ctx)
	defer cancel()
	out, err := g.command(ctx, dir, args).CombinedOutput()
	if err != nil && g.authHint != "" {
		err = fmt.Errorf("%w (%s)", err, g.authHint)
	}
	return g.redact(string(out)), err
}

// CombinedInput runs git with stdin supplied from input and returns combined output.
func (g gitRunner) CombinedInput(ctx context.Context, dir, input string, args ...string) (string, error) {
	ctx, cancel := g.context(ctx)
	defer cancel()
	cmd := g.command(ctx, dir, args)
	cmd.Stdin = strings.NewReader(input)
	out, err := cmd.CombinedOutput()
	if err != nil && g.authHint != "" {
		err = fmt.Errorf("%w (%s)", err, g.authHint)
	}
	return g.redact(string(out)), err
}

var (
	urlCredentials = regexp.MustCompile(`([A-Za-z][A-Za-z0-9+.-]*://)[^/@\s]+@`)
	terminalEscape = regexp.MustCompile(`\x1b\[[0-?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)|\x1b[ -/]*[0-~]`)
)

// redactGitDiagnostic removes URL credentials, terminal escapes, and control characters from
// Git's stderr and bounds its length.
func redactGitDiagnostic(stderr string) string {
	stderr = urlCredentials.ReplaceAllString(stderr, "${1}[REDACTED]@")
	stderr = terminalEscape.ReplaceAllString(stderr, "")
	stderr = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return ' '
		}
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(stderr, "�"))
	return truncateUTF8(strings.TrimSpace(stderr), maxGitDiagnosticBytes)
}
