package daemon

import (
	"encoding/base64"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"baton/server/pkg/protocol"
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

// TestCombinedGitOutputIsRedactedInErrors keeps raw Git output out of
// errors: output from gitRunner.Combined may echo remote URLs with
// credentials, terminal escapes, or megabytes of text, so every error built
// from it goes through redactGitDiagnostic, as Raw does for stderr.
func TestCombinedGitOutputIsRedactedInErrors(t *testing.T) {
	paths, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	checked := 0
	for _, path := range paths {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			combined := map[string]bool{}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				if assign, ok := n.(*ast.AssignStmt); ok && len(assign.Rhs) == 1 {
					if call, ok := assign.Rhs[0].(*ast.CallExpr); ok {
						if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Combined" {
							if id, ok := assign.Lhs[0].(*ast.Ident); ok && id.Name != "_" {
								combined[id.Name] = true
							}
						}
					}
				}
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok || sel.Sel.Name != "Errorf" {
					return true
				}
				for _, arg := range call.Args {
					if inner, ok := arg.(*ast.CallExpr); ok {
						if id, ok := inner.Fun.(*ast.Ident); ok && id.Name == "redactGitDiagnostic" {
							checked++
							continue
						}
					}
					ast.Inspect(arg, func(n ast.Node) bool {
						if id, ok := n.(*ast.Ident); ok && combined[id.Name] {
							t.Errorf("%s: %s puts Combined output %s in an error without redactGitDiagnostic", fset.Position(id.Pos()), fn.Name.Name, id.Name)
						}
						return true
					})
				}
				return true
			})
		}
	}
	if checked == 0 {
		t.Fatal("no redacted Combined output found; update this test")
	}
}

func TestRemoteGitCredentialsAreScopedAndRedacted(t *testing.T) {
	const token = "example-agent-token"
	var bundle protocol.RunExecutionBundle
	bundle.Agent.EnvVars = map[string]string{"GITLAB_API_URL": "https://code.example.test/api/v4", "GITLAB_TOKEN": token}
	remote := "https://code.example.test/team/repo.git"
	info := parseRemoteRepoInfo(remote, &bundle)
	runner := gitRunner{}.withRemoteAuth(remote, info)
	basic := base64.StdEncoding.EncodeToString([]byte("oauth2:" + token))
	if !strings.Contains(strings.Join(runner.env, "\n"), "Authorization: Basic "+basic) {
		t.Fatal("missing GitLab authorization")
	}
	diagnostic := runner.redact("remote: " + basic + " " + token)
	if strings.Contains(diagnostic, token) || strings.Contains(diagnostic, basic) {
		t.Fatal("credential escaped redaction")
	}
	for _, url := range []string{"https://gitlab.example.invalid/team/repo.git", "https://code.example.test:9000/team/repo.git", "http://code.example.test/team/repo.git", "ssh://git@code.example.test/team/repo.git"} {
		if git := (gitRunner{}).withRemoteAuth(url, parseRemoteRepoInfo(url, &bundle)); len(git.env) != 0 {
			t.Errorf("unexpected HTTP credentials for %s", url)
		}
	}
}

func TestTokenTransportPolicy(t *testing.T) {
	info := remoteRepoInfo{Token: "fixture"}
	for _, key := range []string{"GIT_TRACE", "GIT_TRACE_CURL", "GIT_CURL_VERBOSE", "GIT_TRACE2_EVENT", "GIT_TRACE2_PERF", "GIT_TRACE2"} {
		t.Setenv(key, "fixture-trace")
	}
	httpRunner := gitRunner{}.withRemoteAuth("http://localhost/repo", info)
	if strings.Contains(strings.Join(httpRunner.env, " "), "Authorization") {
		t.Error("HTTP repository selected token")
	}
	https := gitRunner{}.withRemoteAuth("https://localhost/repo", info)
	mode, err := https.Output(t.Context(), "", "config", "--get-urlmatch", "http.followRedirects", "https://localhost/repo")
	if mode != "false" || err != nil {
		t.Errorf("followRedirects = %q, expected false", mode)
	}
	if strings.Contains(strings.Join(https.command(t.Context(), "", []string{"version"}).Env, " "), "fixture-trace") {
		t.Error("trace target inherited")
	}
}
