package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// exitStatusServer answers /api/me with a one-workspace profile and
// /api/issues/status-<code> with that HTTP status and its canonical error code.
func exitStatusServer(t *testing.T) string {
	t.Helper()
	codes := map[int]string{
		http.StatusBadRequest:          "validation",
		http.StatusUnauthorized:        "unauthorized",
		http.StatusForbidden:           "forbidden",
		http.StatusNotFound:            "not_found",
		http.StatusConflict:            "stale_generation",
		http.StatusTooManyRequests:     "rate_limited",
		http.StatusInternalServerError: "internal",
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet && r.URL.Path == "/api/me" {
			fmt.Fprint(w, singleWorkspaceProfile)
			return
		}
		if value, ok := strings.CutPrefix(r.URL.Path, "/api/issues/status-"); ok {
			if status, err := strconv.Atoi(value); err == nil && codes[status] != "" {
				w.WriteHeader(status)
				fmt.Fprintf(w, `{"error":{"code":%q,"message":"answered %d"}}`, codes[status], status)
				return
			}
		}
		t.Errorf("unexpected API request %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusTeapot)
	}))
	t.Cleanup(server.Close)
	return server.URL
}

func closedServerURL() string {
	server := httptest.NewServer(http.NotFoundHandler())
	server.Close()
	return server.URL
}

type exitCase struct {
	name string
	args []string
	// config is the saved CLI config; nil writes none.
	config *Config
	env    map[string]string
	ctx    func() context.Context
	want   int
	// text is a substring the error text must contain.
	text string
}

func exitCases(serverURL string) []exitCase {
	loggedIn := &Config{ServerURL: serverURL, Token: testToken, WorkspaceID: workspaceID}
	noWorkspace := &Config{ServerURL: serverURL, Token: testToken}
	runToken := "bat_run_" + strings.Repeat("c", 40)
	runEnv := map[string]string{"BATON_RUN_TOKEN": runToken, "BATON_API_URL": serverURL, "BATON_WORKSPACE_ID": workspaceID}
	canceled := func() context.Context {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		return ctx
	}
	issue := func(status int) []string { return []string{"issue", "get", fmt.Sprintf("status-%d", status)} }
	return []exitCase{
		{name: "version", args: []string{"version"}, want: ExitOK},
		{name: "root help", args: nil, want: ExitOK},
		{name: "group help", args: []string{"issue"}, want: ExitOK},
		{name: "agent group help", args: []string{"agent"}, want: ExitOK},
		{name: "runtime group help", args: []string{"runtime"}, want: ExitOK},
		{name: "config get", args: []string{"config", "get", "server_url"}, want: ExitOK},
		{name: "workspace list", args: []string{"workspace", "list"}, config: loggedIn, want: ExitOK},

		{name: "unknown command", args: []string{"bogus"}, want: ExitUsage, text: `unknown command "bogus" for "baton"`},
		{name: "unknown command suggestion", args: []string{"isue"}, want: ExitUsage, text: "Did you mean this?\n\tissue\n"},
		{name: "unknown flag", args: []string{"issue", "list", "--bogus"}, want: ExitUsage, text: "unknown flag: --bogus"},
		{name: "bad flag value", args: []string{"issue", "list", "--limit", "many"}, want: ExitUsage, text: `invalid argument "many"`},
		{name: "missing argument", args: []string{"issue", "get"}, want: ExitUsage, text: "accepts 1 arg(s), received 0"},
		{name: "extra argument", args: []string{"version", "extra"}, want: ExitUsage, text: `unknown command "extra" for "baton version"`},
		{name: "too few arguments", args: []string{"issue", "comment", "add"}, want: ExitUsage, text: "accepts between 1 and 2 arg(s), received 0"},
		{name: "required flag", args: []string{"issue", "create"}, want: ExitUsage, text: `required flag(s) "title" not set`},
		{name: "output format", args: []string{"issue", "--output", "yaml", "list"}, want: ExitUsage, text: "--output must be table or json"},
		{name: "limit range", args: []string{"issue", "list", "--limit", "0"}, want: ExitUsage, text: "--limit must be 1 to 200"},
		{name: "config key", args: []string{"config", "set", "color", "blue"}, want: ExitUsage, text: "unknown or read-only config key"},
		{name: "config URL", args: []string{"config", "set", "server_url", "ftp://example.test"}, want: ExitUsage, text: "expected an HTTP or HTTPS base URL"},
		{name: "private token", args: []string{"config", "get", "token"}, want: ExitUsage, text: "the token is private"},
		{name: "max concurrency", args: []string{"daemon", "start", "--max-concurrency", "0"}, want: ExitUsage, text: "--max-concurrency must be between 1 and 16"},
		{name: "empty comment body", args: []string{"issue", "comment", "add", "ALP-1"}, want: ExitUsage, text: "provide body with --body"},
		{name: "two comment sources", args: []string{"issue", "comment", "add", "ALP-1", "-", "--body", "x"}, want: ExitUsage, text: "choose one source for body"},
		{name: "assignee format", args: []string{"issue", "assign", "ALP-1", "someone"}, config: loggedIn, want: ExitUsage, text: "assignee must be me, none, member:<uuid>, agent:<uuid>, or squad:<uuid>"},
		{name: "invalid agent assignee", args: []string{"issue", "assign", "ALP-1", "agent:not-a-uuid"}, config: loggedIn, want: ExitUsage, text: "agent:<uuid>"},
		{name: "invalid squad assignee", args: []string{"issue", "list", "--assignee", "squad:not-a-uuid"}, config: loggedIn, want: ExitUsage, text: "squad:<uuid>"},
		{name: "no workspace selected", args: []string{"issue", "list"}, config: noWorkspace, want: ExitUsage, text: "no workspace selected. Run baton workspace use"},
		{name: "invalid BATON_API_URL", args: []string{"issue", "list"}, env: map[string]string{"BATON_RUN_TOKEN": runToken, "BATON_API_URL": "ftp://x", "BATON_WORKSPACE_ID": workspaceID}, want: ExitUsage, text: "invalid BATON_API_URL"},
		{name: "server validation", args: issue(http.StatusBadRequest), config: loggedIn, want: ExitUsage, text: "API returned HTTP 400 [validation]"},

		{name: "not logged in", args: []string{"whoami"}, want: ExitAuth, text: "you are not logged in. Run baton login"},
		{name: "invalid saved token", args: []string{"whoami"}, config: &Config{ServerURL: serverURL, Token: "nope"}, want: ExitAuth, text: "invalid token format. Run baton login"},
		{name: "invalid run token", args: []string{"issue", "list"}, env: map[string]string{"BATON_RUN_TOKEN": "bat_run_short"}, want: ExitAuth, text: "invalid BATON_RUN_TOKEN format"},
		{name: "run token without workspace", args: []string{"issue", "list"}, env: map[string]string{"BATON_RUN_TOKEN": runToken, "BATON_API_URL": serverURL}, want: ExitAuth, text: "BATON_WORKSPACE_ID is required with BATON_RUN_TOKEN"},
		{name: "personal login required", args: []string{"daemon", "start"}, env: runEnv, want: ExitAuth, text: "requires a personal access token"},
		{name: "config with run token", args: []string{"config", "get", "server_url"}, env: runEnv, want: ExitAuth, text: "requires a personal login"},
		{name: "saved login rejected", args: issue(http.StatusUnauthorized), config: loggedIn, want: ExitAuth, text: "saved login is no longer valid. Run baton login"},
		{name: "BATON_TOKEN rejected", args: issue(http.StatusUnauthorized), config: loggedIn, env: map[string]string{"BATON_TOKEN": otherToken}, want: ExitAuth, text: "the BATON_TOKEN value was rejected by the server"},
		{name: "BATON_RUN_TOKEN rejected", args: issue(http.StatusUnauthorized), env: runEnv, want: ExitAuth, text: "the BATON_RUN_TOKEN value was rejected by the server"},
		{name: "forbidden", args: issue(http.StatusForbidden), config: loggedIn, want: ExitAuth, text: "API returned HTTP 403 [forbidden]"},

		{name: "not found", args: issue(http.StatusNotFound), config: loggedIn, want: ExitNotFound, text: "API returned HTTP 404 [not_found]"},
		{name: "unknown workspace", args: []string{"workspace", "use", "gamma"}, config: loggedIn, want: ExitNotFound, text: "unknown workspace. Available slugs: alpha"},

		{name: "conflict", args: issue(http.StatusConflict), config: loggedIn, want: ExitGeneral, text: "API returned HTTP 409"},
		{name: "rate limited", args: issue(http.StatusTooManyRequests), config: loggedIn, want: ExitGeneral, text: "API returned HTTP 429"},
		{name: "server error", args: issue(http.StatusInternalServerError), config: loggedIn, want: ExitGeneral, text: "API returned HTTP 500"},
		{name: "network", args: []string{"issue", "get", "ALP-1"}, config: &Config{ServerURL: closedServerURL(), Token: testToken, WorkspaceID: workspaceID}, want: ExitGeneral, text: "send API request"},
		{name: "canceled", args: issue(http.StatusNotFound), config: loggedIn, ctx: canceled, want: ExitGeneral, text: "context canceled"},
	}
}

func setUpExitCase(t *testing.T, c exitCase) {
	t.Helper()
	configPath := testHome(t)
	t.Setenv("BATON_RUN_TOKEN", "")
	t.Setenv("BATON_API_URL", "")
	t.Setenv("BATON_WORKSPACE_ID", "")
	for key, value := range c.env {
		t.Setenv(key, value)
	}
	if c.config != nil {
		writeTestConfig(t, configPath, *c.config)
	}
}

func TestExitCodeClassifiesCommandErrors(t *testing.T) {
	serverURL := exitStatusServer(t)
	for _, c := range exitCases(serverURL) {
		t.Run(c.name, func(t *testing.T) {
			setUpExitCase(t, c)
			ctx := t.Context()
			if c.ctx != nil {
				ctx = c.ctx()
			}
			output, err := runCLI(ctx, Deps{}, "", c.args...)
			if got := ExitCode(err); got != c.want {
				t.Fatalf("ExitCode(%v) = %d, want %d (output %q)", err, got, c.want, output)
			}
			if c.want == ExitOK {
				return
			}
			if !strings.Contains(err.Error(), c.text) {
				t.Fatalf("error = %q, want it to contain %q", err, c.text)
			}
		})
	}
}

func TestExitCodeOfWrappedErrors(t *testing.T) {
	for _, c := range []struct {
		name string
		err  error
		want int
	}{
		{"nil", nil, ExitOK},
		{"plain", errors.New("boom"), ExitGeneral},
		{"usage", usageError("bad flag"), ExitUsage},
		{"auth", authError("no login"), ExitAuth},
		{"not found", notFoundErrorf("no %s", "thing"), ExitNotFound},
		{"wrapped usage", fmt.Errorf("context: %w", usageError("bad")), ExitUsage},
		{"wrapped API 404", fmt.Errorf("resolve parent issue: %w", &APIError{Status: 404}), ExitNotFound},
		{"API 400", &APIError{Status: 400}, ExitUsage},
		{"API validation code", &APIError{Status: 422, Code: "validation"}, ExitUsage},
		{"API 401", &APIError{Status: 401}, ExitAuth},
		{"API 403", &APIError{Status: 403}, ExitAuth},
		{"API not_found code", &APIError{Status: 410, Code: "not_found"}, ExitNotFound},
		{"API 409", &APIError{Status: 409, Code: "stale_generation"}, ExitGeneral},
		{"API 502", &APIError{Status: 502}, ExitGeneral},
		{"outermost class wins", UsageError{fmt.Errorf("x: %w", &APIError{Status: 404})}, ExitUsage},
		{"joined", errors.Join(errors.New("first"), authError("second")), ExitAuth},
		{"redacted keeps class", withExitClass(usageError("secret"), errors.New("[redacted]")), ExitUsage},
		{"context canceled", fmt.Errorf("send API request: %w", context.Canceled), ExitGeneral},
	} {
		if got := ExitCode(c.err); got != c.want {
			t.Errorf("%s: ExitCode(%v) = %d, want %d", c.name, c.err, got, c.want)
		}
	}
	if text := (UsageError{errors.New("same text")}).Error(); text != "same text" {
		t.Errorf("UsageError text = %q, want the wrapped error's", text)
	}
}

// TestBatonProcessExitStatus builds cmd/baton and checks the exit status and
// stderr the operating system sees for each class.
func TestBatonProcessExitStatus(t *testing.T) {
	if testing.Short() {
		t.Skip("builds cmd/baton")
	}
	goTool, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go tool not on PATH")
	}
	binary := filepath.Join(t.TempDir(), "baton")
	build := exec.Command(goTool, "build", "-o", binary, "./cmd/baton")
	build.Dir = filepath.Join("..", "..")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build cmd/baton: %v\n%s", err, output)
	}

	serverURL := exitStatusServer(t)
	wanted := map[string]bool{
		"version": true, "unknown command": true, "required flag": true, "no workspace selected": true,
		"not logged in": true, "forbidden": true, "not found": true, "unknown workspace": true, "conflict": true,
	}
	seen := map[int]bool{}
	for _, c := range exitCases(serverURL) {
		if !wanted[c.name] {
			continue
		}
		t.Run(c.name, func(t *testing.T) {
			home := t.TempDir()
			cmd := exec.Command(binary, c.args...)
			cmd.Env = append(os.Environ(), "BATON_HOME="+home, "BATON_TOKEN=", "BATON_RUN_TOKEN=", "BATON_API_URL=", "BATON_WORKSPACE_ID=")
			for key, value := range c.env {
				cmd.Env = append(cmd.Env, key+"="+value)
			}
			if c.config != nil {
				writeTestConfig(t, filepath.Join(home, "config.json"), *c.config)
			}
			var stderr strings.Builder
			cmd.Stderr = &stderr
			err := cmd.Run()
			status := 0
			var exitErr *exec.ExitError
			if errors.As(err, &exitErr) {
				status = exitErr.ExitCode()
			} else if err != nil {
				t.Fatalf("run baton: %v", err)
			}
			if status != c.want {
				t.Fatalf("baton %v exited %d, want %d (stderr %q)", c.args, status, c.want, stderr.String())
			}
			if c.want != ExitOK && !strings.Contains(stderr.String(), c.text) {
				t.Fatalf("stderr = %q, want it to contain %q", stderr.String(), c.text)
			}
			seen[status] = true
		})
	}
	for _, code := range []int{ExitOK, ExitGeneral, ExitUsage, ExitAuth, ExitNotFound} {
		if !seen[code] {
			t.Errorf("no process case exited %d", code)
		}
	}
}

func TestCommandGroupsRejectUnknownSubcommands(t *testing.T) {
	testHome(t)
	t.Setenv("BATON_RUN_TOKEN", "")
	t.Setenv("BATON_RUN_ENV_FILE", "")

	for _, args := range [][]string{
		{"run", "get", "00000000-0000-0000-0000-000000000001"},
		{"issue", "show", "QAE-3"},
		{"doc", "delete", "f46bc30c-ca76-496c-8c1b-ac3833955a44"},
		{"inbox", "delete", "00000000-0000-0000-0000-000000000001"},
		{"plugin", "data", "get", "e5f55cc6-0c06-4e47-8cfc-66c3f451253e", "sample"},
	} {
		_, err := runCLI(t.Context(), Deps{}, "", args...)
		if got := ExitCode(err); got != ExitUsage {
			t.Errorf("baton %s: ExitCode(%v) = %d, want %d", strings.Join(args, " "), err, got, ExitUsage)
		}
	}

	var groups [][]string
	var visitGroup func(prefix []string)
	visitGroup = func(prefix []string) {
		probe := NewRootCmd(Deps{})
		target := probe
		for _, seg := range prefix {
			var found bool
			for _, child := range target.Commands() {
				if child.Name() == seg {
					target = child
					found = true
					break
				}
			}
			if !found {
				t.Fatalf("command group %v not found", prefix)
			}
		}
		var visibleSubs []string
		existing := map[string]bool{}
		for _, child := range target.Commands() {
			if child.Hidden || child.Name() == "help" {
				continue
			}
			existing[child.Name()] = true
			for _, alias := range child.Aliases {
				existing[alias] = true
			}
			visibleSubs = append(visibleSubs, child.Name())
			if len(child.Commands()) > 0 {
				visitGroup(append(append([]string(nil), prefix...), child.Name()))
			}
		}
		if len(visibleSubs) == 0 {
			return
		}
		groups = append(groups, prefix)
		cmdPath := target.CommandPath()

		t.Run(strings.ReplaceAll(cmdPath, " ", "_"), func(t *testing.T) {
			helpOut, err := runCLI(t.Context(), Deps{}, "", prefix...)
			if got := ExitCode(err); got != ExitOK {
				t.Fatalf("%s with no args: ExitCode(%v) = %d, want %d", cmdPath, err, got, ExitOK)
			}
			if !strings.Contains(helpOut, "Usage:") {
				t.Fatalf("%s with no args did not print help: %q", cmdPath, helpOut)
			}

			unknownArgs := append(append([]string(nil), prefix...), "unknown-subcmd-xyz", "stray-arg")
			_, err = runCLI(t.Context(), Deps{}, "", unknownArgs...)
			if got := ExitCode(err); got != ExitUsage {
				t.Fatalf("%s unknown subcommand: ExitCode(%v) = %d, want %d", cmdPath, err, got, ExitUsage)
			}
			wantUnknown := fmt.Sprintf("unknown command %q for %q", "unknown-subcmd-xyz", cmdPath)
			if !strings.Contains(err.Error(), wantUnknown) {
				t.Errorf("%s unknown subcommand error = %q, want %q", cmdPath, err.Error(), wantUnknown)
			}
			wantUsage := fmt.Sprintf("usage: %s <command> [flags] (see '%s --help')", cmdPath, cmdPath)
			if !strings.Contains(err.Error(), wantUsage) {
				t.Errorf("%s unknown subcommand error = %q, want %q", cmdPath, err.Error(), wantUsage)
			}

			baseSub := visibleSubs[0]
			typo := baseSub + "z"
			for existing[typo] {
				typo += "z"
			}
			typoArgs := append(append([]string(nil), prefix...), typo, "stray")
			_, err = runCLI(t.Context(), Deps{}, "", typoArgs...)
			if got := ExitCode(err); got != ExitUsage {
				t.Fatalf("%s typo subcommand: ExitCode(%v) = %d, want %d", cmdPath, err, got, ExitUsage)
			}
			for _, sub := range []string{
				fmt.Sprintf("unknown command %q for %q", typo, cmdPath),
				"Did you mean this?",
				"\t" + baseSub,
			} {
				if !strings.Contains(err.Error(), sub) {
					t.Errorf("%s typo error = %q, missing %q", cmdPath, err.Error(), sub)
				}
			}
		})
	}
	visitGroup(nil)
	if len(groups) < 25 {
		t.Fatalf("walked only %d command groups, expected nested groups included", len(groups))
	}
}
