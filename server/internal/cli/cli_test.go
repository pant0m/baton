package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	serverconfig "baton/server/internal/config"
	"baton/server/pkg/agent"
)

const (
	testToken        = "bat_0123456789abcdef0123456789abcdef01234567"
	otherToken       = "bat_76543210fedcba9876543210fedcba9876543210"
	workspaceID      = "12345678-1234-1234-1234-123456789abc"
	otherWorkspaceID = "abcdefab-abcd-abcd-abcd-abcdefabcdef"
)

var testNow = time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)

const singleWorkspaceProfile = `{"user":{"id":"user-1","name":"Ada","email":"ada@example.test"},"workspaces":[{"id":"` + workspaceID + `","name":"Alpha Team","slug":"alpha","issue_prefix":"ALP","role":"owner"}]}`
const multipleWorkspaceProfile = `{"user":{"id":"user-1","name":"Ada","email":"ada@example.test"},"workspaces":[{"id":"` + workspaceID + `","name":"Alpha Team","slug":"alpha"},{"id":"` + otherWorkspaceID + `","name":"Beta Team","slug":"beta"}]}`

func testHome(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("BATON_HOME", dir)
	t.Setenv("BATON_TOKEN", "")
	return filepath.Join(dir, "config.json")
}

func runCLI(ctx context.Context, deps Deps, input string, args ...string) (string, error) {
	var output bytes.Buffer
	deps.Out, deps.Err = &output, &output
	if deps.OpenBrowser == nil {
		deps.OpenBrowser = func(string) error {
			panic("unexpected browser launch")
		}
	}
	root := NewRootCmd(deps)
	root.SetIn(strings.NewReader(input))
	root.SetArgs(args)
	err := root.ExecuteContext(ctx)
	return output.String(), err
}

func writeTestConfig(t *testing.T, path string, cfg Config) {
	t.Helper()
	payload, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, payload, 0600); err != nil {
		t.Fatal(err)
	}
}

func readTestConfig(t *testing.T, path string) Config {
	t.Helper()
	payload, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var cfg Config
	if err := json.Unmarshal(payload, &cfg); err != nil {
		t.Fatal("config JSON did not decode")
	}
	return cfg
}

func profileServer(t *testing.T, token, profile string, renew http.HandlerFunc) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			t.Error("request carried the wrong bearer token")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/me":
			fmt.Fprint(w, profile)
		case r.Method == http.MethodPost && r.URL.Path == "/api/tokens/renew" && renew != nil:
			renew(w, r)
		default:
			t.Errorf("unexpected API request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	return server.URL
}

func TestWhoamiPrintsUserAndWorkspace(t *testing.T) {
	path := testHome(t)
	server := profileServer(t, testToken, singleWorkspaceProfile, nil)
	writeTestConfig(t, path, Config{ServerURL: server, Token: testToken, WorkspaceID: workspaceID})
	out, err := runCLI(t.Context(), Deps{}, "", "whoami")
	if err != nil || !strings.Contains(out, "Ada <ada@example.test>") || !strings.Contains(out, "Alpha Team") {
		t.Fatalf("whoami = %q, %v", out, err)
	}
}

func TestWhoamiWithoutLoginExplainsHowToLogIn(t *testing.T) {
	testHome(t)
	_, err := runCLI(t.Context(), Deps{}, "", "whoami")
	if err == nil || !strings.Contains(err.Error(), "baton login") {
		t.Fatalf("expected login instructions, got %v", err)
	}
}

func TestUnauthorizedSavedLoginExplainsHowToLogIn(t *testing.T) {
	path := testHome(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+testToken {
			t.Error("request carried the wrong bearer token")
		}
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprintf(w, `{"error":{"code":"unauthorized","message":"Rejected %s"}}`, testToken)
	}))
	defer server.Close()
	writeTestConfig(t, path, Config{ServerURL: server.URL, Token: testToken})

	out, err := runCLI(t.Context(), Deps{}, "", "whoami")
	if err == nil || !strings.Contains(err.Error(), "saved login is no longer valid") || !strings.Contains(err.Error(), "baton login") {
		t.Fatalf("expected saved-login recovery instructions, got %v", err)
	}
	if strings.Contains(err.Error(), testToken) || strings.Contains(out, testToken) {
		t.Fatal("unauthorized error exposed the saved token")
	}
}

func TestUnauthorizedEnvironmentTokenIdentifiesItsSource(t *testing.T) {
	path := testHome(t)
	t.Setenv("BATON_TOKEN", otherToken)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+otherToken {
			t.Error("request carried the wrong bearer token")
		}
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprintf(w, `{"error":{"code":"unauthorized","message":"Rejected %s"}}`, otherToken)
	}))
	defer server.Close()
	writeTestConfig(t, path, Config{ServerURL: server.URL, Token: testToken})

	out, err := runCLI(t.Context(), Deps{}, "", "whoami")
	if err == nil || !strings.Contains(err.Error(), "BATON_TOKEN value was rejected") {
		t.Fatalf("expected BATON_TOKEN rejection guidance, got %v", err)
	}
	if strings.Contains(err.Error(), "baton login") {
		t.Fatalf("environment-token error gives irrelevant login instructions: %v", err)
	}
	if strings.Contains(err.Error(), testToken) || strings.Contains(err.Error(), otherToken) || strings.Contains(out, otherToken) {
		t.Fatal("unauthorized error exposed a token")
	}
}

func TestEnvTokenOverridesFileAndIsNotPersisted(t *testing.T) {
	path := testHome(t)
	t.Setenv("BATON_TOKEN", otherToken)
	farther := testNow.Add(90 * 24 * time.Hour)
	server := profileServer(t, otherToken, singleWorkspaceProfile, func(w http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(w).Encode(map[string]time.Time{"expires_at": farther})
	})
	initial := testNow.Add(3 * 24 * time.Hour)
	writeTestConfig(t, path, Config{ServerURL: server, Token: testToken, TokenExpiresAt: &initial})
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	deps := Deps{Now: func() time.Time { return testNow }}
	for _, args := range [][]string{{"whoami"}, {"login", "--token"}} {
		out, err := runCLI(t.Context(), deps, "", args...)
		if err != nil || !strings.Contains(out, "ada@example.test") {
			t.Fatalf("%v did not use environment credentials: %v", args, err)
		}
		if strings.Contains(out, otherToken) || strings.Contains(out, testToken) {
			t.Fatal("command printed a token")
		}
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("environment credentials changed the config")
	}
}

func TestWorkspaceUseSavesIDBySlug(t *testing.T) {
	path := testHome(t)
	server := profileServer(t, testToken, multipleWorkspaceProfile, nil)
	writeTestConfig(t, path, Config{ServerURL: server, Token: testToken})
	out, err := runCLI(t.Context(), Deps{}, "", "workspace", "list")
	if err != nil || !strings.Contains(out, "Alpha Team") || !strings.Contains(out, "beta") {
		t.Fatalf("workspace list = %q, %v", out, err)
	}
	if _, err := runCLI(t.Context(), Deps{}, "", "workspace", "use", "beta"); err != nil {
		t.Fatal(err)
	}
	_, err = runCLI(t.Context(), Deps{}, "", "workspace", "use", "missing")
	if err == nil || !strings.Contains(err.Error(), "alpha") || !strings.Contains(err.Error(), "beta") {
		t.Fatalf("expected available slugs, got %v", err)
	}
	if cfg := readTestConfig(t, path); cfg.WorkspaceID != otherWorkspaceID {
		t.Fatal("the selected workspace ID was not saved")
	}
}

func TestWorkspaceUseSanitizesAvailableSlugsOnStderr(t *testing.T) {
	path := testHome(t)
	response := `{"workspaces":[{"id":"1","slug":"al\u001b[31m\u202epha"},{"id":"2","slug":"be\u2028\u2029ta"}]}`
	server := profileServer(t, testToken, response, nil)
	writeTestConfig(t, path, Config{ServerURL: server, Token: testToken})
	stdout, stderr, err := runIssueCLI(t, "", "workspace", "use", "missing")
	if err == nil || stdout != "" || stderr != "unknown workspace. Available slugs: alpha, be  ta\n" {
		t.Fatalf("workspace use = %q, %q, %v", stdout, stderr, err)
	}
}

func TestConfigSetServerURLChangeClearsSavedLogin(t *testing.T) {
	path := testHome(t)
	expiry := testNow.Add(30 * 24 * time.Hour)
	writeTestConfig(t, path, Config{
		ServerURL:      "http://127.0.0.1:8080",
		AppURL:         "http://127.0.0.1:3000",
		Token:          testToken,
		TokenExpiresAt: &expiry,
		WorkspaceID:    workspaceID,
	})

	out, err := runCLI(t.Context(), Deps{}, "", "config", "set", "server_url", "https://new.example.test")
	if err != nil {
		t.Fatal(err)
	}
	if lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n"); len(lines) != 1 || !strings.Contains(strings.ToLower(lines[0]), "saved login") || !strings.Contains(lines[0], "cleared") || !strings.Contains(lines[0], "server") {
		t.Fatalf("expected one login-cleared notice, got %q", out)
	}
	if strings.Contains(out, testToken) {
		t.Fatal("server change notice exposed the token")
	}
	cfg := readTestConfig(t, path)
	if cfg.ServerURL != "https://new.example.test" || cfg.AppURL != "http://127.0.0.1:3000" {
		t.Fatalf("server change saved unexpected URLs: %+v", cfg)
	}
	if cfg.Token != "" || cfg.TokenExpiresAt != nil || cfg.WorkspaceID != "" {
		t.Fatalf("server change retained saved login: %+v", cfg)
	}
}

func TestConfigSetUnchangedServerURLKeepsSavedLogin(t *testing.T) {
	path := testHome(t)
	expiry := testNow.Add(30 * 24 * time.Hour)
	initial := Config{
		ServerURL:      "https://current.example.test/",
		AppURL:         "http://127.0.0.1:3000",
		Token:          testToken,
		TokenExpiresAt: &expiry,
		WorkspaceID:    workspaceID,
	}
	writeTestConfig(t, path, initial)

	out, err := runCLI(t.Context(), Deps{}, "", "config", "set", "server_url", "https://current.example.test")
	if err != nil {
		t.Fatal(err)
	}
	if out != "" {
		t.Fatalf("unchanged server printed an unexpected notice: %q", out)
	}
	cfg := readTestConfig(t, path)
	if cfg.Token != testToken || cfg.TokenExpiresAt == nil || !cfg.TokenExpiresAt.Equal(expiry) || cfg.WorkspaceID != workspaceID {
		t.Fatalf("unchanged server cleared saved login: %+v", cfg)
	}
}

func TestConfigSetAppURLKeepsSavedLogin(t *testing.T) {
	path := testHome(t)
	expiry := testNow.Add(30 * 24 * time.Hour)
	writeTestConfig(t, path, Config{
		ServerURL:      "https://current.example.test",
		AppURL:         "http://127.0.0.1:3000",
		Token:          testToken,
		TokenExpiresAt: &expiry,
		WorkspaceID:    workspaceID,
	})

	out, err := runCLI(t.Context(), Deps{}, "", "config", "set", "app_url", "https://app.example.test")
	if err != nil {
		t.Fatal(err)
	}
	if out != "" {
		t.Fatalf("app_url change printed an unexpected notice: %q", out)
	}
	cfg := readTestConfig(t, path)
	if cfg.Token != testToken || cfg.TokenExpiresAt == nil || !cfg.TokenExpiresAt.Equal(expiry) || cfg.WorkspaceID != workspaceID {
		t.Fatalf("app_url change cleared saved login: %+v", cfg)
	}
}

func TestAutoRenewWhenNearExpiry(t *testing.T) {
	expiry := testNow.Add(3 * 24 * time.Hour)
	newExpiry := testNow.Add(90 * 24 * time.Hour)
	for _, tc := range []struct {
		args []string
		req  expectedRequest
	}{
		{[]string{"whoami"}, expectedRequest{method: "GET", path: "/api/me", response: singleWorkspaceProfile}},
		{[]string{"issue", "get", "ALP-12"}, expectedRequest{method: "GET", path: "/api/issues/ALP-12", response: testIssue}},
	} {
		t.Run(tc.args[0], func(t *testing.T) {
			path := issueTestServer(t, expectedRequest{method: "POST", path: "/api/tokens/renew", response: fmt.Sprintf("{\"expires_at\":%q}", newExpiry.Format(time.RFC3339))}, tc.req)
			cfg := readTestConfig(t, path)
			cfg.TokenExpiresAt = &expiry
			writeTestConfig(t, path, cfg)
			if _, err := runCLI(t.Context(), Deps{Now: func() time.Time { return testNow }}, "", tc.args...); err != nil {
				t.Fatal(err)
			}
			cfg = readTestConfig(t, path)
			if cfg.TokenExpiresAt == nil || !cfg.TokenExpiresAt.Equal(newExpiry) {
				t.Fatalf("saved expiry = %v, want %v", cfg.TokenExpiresAt, newExpiry)
			}
		})
	}
}

func TestNoRenewWhenFarFromExpiry(t *testing.T) {
	path := testHome(t)
	server := profileServer(t, testToken, singleWorkspaceProfile, nil)
	far := testNow.Add(60 * 24 * time.Hour)
	boundary := testNow.Add(7 * 24 * time.Hour)
	for _, expiry := range []*time.Time{&far, &boundary, nil} {
		writeTestConfig(t, path, Config{ServerURL: server, Token: testToken, TokenExpiresAt: expiry})
		if _, err := runCLI(t.Context(), Deps{Now: func() time.Time { return testNow }}, "", "whoami"); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRenewFailureDoesNotBlockCommand(t *testing.T) {
	path := testHome(t)
	var calls atomic.Int32
	server := profileServer(t, testToken, singleWorkspaceProfile, func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	})
	expiry := testNow.Add(3 * 24 * time.Hour)
	writeTestConfig(t, path, Config{ServerURL: server, Token: testToken, TokenExpiresAt: &expiry})
	out, err := runCLI(t.Context(), Deps{Now: func() time.Time { return testNow }}, "", "whoami")
	if err != nil || calls.Load() != 1 || !strings.Contains(out, "Ada <ada@example.test>") {
		t.Fatalf("whoami after failed renewal = %q, %v, renewal calls = %d", out, err, calls.Load())
	}
	cfg := readTestConfig(t, path)
	if cfg.TokenExpiresAt == nil || !cfg.TokenExpiresAt.Equal(expiry) {
		t.Fatal("failed renewal changed the expiry")
	}
}

func TestClientMapsErrorBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Workspace-ID") != workspaceID || r.Header.Get("Authorization") != "Bearer "+testToken {
			t.Error("request was missing workspace or authorization headers")
		}
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprint(w, `{"error":{"code":"forbidden","message":"Access denied","field":"workspace_id"}}`)
	}))
	defer server.Close()
	err := NewClient(Config{ServerURL: server.URL, Token: testToken, WorkspaceID: workspaceID}).Do(t.Context(), http.MethodGet, "/api/example", nil, nil)
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Status != 403 || apiErr.Code != "forbidden" || apiErr.Message != "Access denied" {
		t.Fatalf("expected structured API error, got %v", err)
	}
}

func TestClientHandlesNonJSONError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		fmt.Fprint(w, "<html>Upstream failed</html>")
	}))
	defer server.Close()
	err := NewClient(Config{ServerURL: server.URL}).Do(t.Context(), http.MethodGet, "/api/me", nil, nil)
	if err == nil || !strings.Contains(err.Error(), "502") {
		t.Fatalf("expected 502 error, got %v", err)
	}
}

func TestDefaultAppURLHostMatchesServer(t *testing.T) {
	testHome(t)
	t.Setenv("BATON_APP_URL", "")
	t.Setenv("BATON_ENV", "production")
	t.Setenv("BATON_DATABASE_URL", "postgres://127.0.0.1/baton")
	t.Setenv("BATON_JWT_SECRET", strings.Repeat("x", 32))
	t.Setenv("BATON_PORT", "")
	t.Setenv("BATON_ALLOW_SIGNUP", "")
	t.Setenv("BATON_AUTH_TOKEN_TTL", "")
	cli, err := loadConfig()
	if err != nil {
		t.Fatal(err)
	}
	app, err := parseBaseURL(cli.AppURL)
	if err != nil {
		t.Fatal(err)
	}
	server, err := serverconfig.Load()
	if err != nil {
		t.Fatal(err)
	}
	if app.Hostname() != server.AppURL.Hostname() || app.Hostname() != "127.0.0.1" {
		t.Errorf("CLI default app host = %q, server default app host = %q, want both to be 127.0.0.1", app.Hostname(), server.AppURL.Hostname())
	}
}

func TestSquadListAndGetCLI(t *testing.T) {
	squadID := "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa"
	leaderID := "bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb"
	memberID := "cccccccc-cccc-cccc-cccc-cccccccccccc"
	squadJSON := `{"id":"` + squadID + `","name":"Core Squad","description":"Handles core","instructions":"Write tests","mode":"direct_handoff","leader_agent_id":"` + leaderID + `","archived_at":null,"members":[{"member_type":"agent","member_id":"` + leaderID + `","role":"Coordinator","position":0,"is_leader":true},{"member_type":"member","member_id":"` + memberID + `","role":"Reviewer","position":1,"is_leader":false}]}`
	archivedJSON := `{"id":"dddddddd-dddd-dddd-dddd-dddddddddddd","name":"Old Squad","mode":"leader_dispatch","leader_agent_id":"` + leaderID + `","archived_at":"2026-11-20T00:00:00Z"}`

	listResp := `{"squads":[` + squadJSON + `]}`
	listArchivedResp := `{"squads":[` + squadJSON + `,` + archivedJSON + `]}`
	getResp := `{"squad":` + squadJSON + `}`
	agentsResp := `{"agents":[{"id":"` + leaderID + `","name":"Core Lead"}]}`
	membersResp := `{"members":[{"user_id":"` + memberID + `","name":"Ada"}]}`

	issueTestServer(t,
		expectedRequest{method: "GET", path: "/api/squads", response: listResp},
		expectedRequest{method: "GET", path: "/api/agents?include_archived=true", response: agentsResp},
		expectedRequest{method: "GET", path: "/api/squads?include_archived=true", response: listArchivedResp},
		expectedRequest{method: "GET", path: "/api/agents?include_archived=true", response: `{"agents":[]}`},
		expectedRequest{method: "GET", path: "/api/squads", response: listResp},
		expectedRequest{method: "GET", path: "/api/squads/" + squadID, response: getResp},
		expectedRequest{method: "GET", path: "/api/agents?include_archived=true", response: agentsResp},
		expectedRequest{method: "GET", path: "/api/members", response: membersResp},
		expectedRequest{method: "GET", path: "/api/squads/" + squadID, response: getResp},
	)

	// Table list resolves leader agent name.
	stdout, stderr, err := runIssueCLI(t, "", "squad", "list")
	if err != nil || stderr != "" || !strings.Contains(stdout, "Core Squad") || !strings.Contains(stdout, "Core Lead") || !strings.Contains(stdout, "direct_handoff") || !strings.Contains(stdout, "active") {
		t.Fatalf("squad list table = %q, %q, %v", stdout, stderr, err)
	}

	// Table list with --include-archived falls back to leader_agent_id when unknown.
	stdout, stderr, err = runIssueCLI(t, "", "squad", "list", "--include-archived")
	if err != nil || stderr != "" || !strings.Contains(stdout, "Old Squad") || !strings.Contains(stdout, leaderID) || !strings.Contains(stdout, "archived") {
		t.Fatalf("squad list --include-archived = %q, %q, %v", stdout, stderr, err)
	}

	// JSON list.
	stdout, stderr, err = runIssueCLI(t, "", "squad", "--output", "json", "list")
	if err != nil || stderr != "" || strings.TrimSpace(stdout) != "["+squadJSON+"]" {
		t.Fatalf("squad list json = %q, %q, %v", stdout, stderr, err)
	}

	// Table get shows resolved leader name and member NAME column.
	stdout, stderr, err = runIssueCLI(t, "", "squad", "get", squadID)
	if err != nil || stderr != "" ||
		!strings.Contains(stdout, "Core Squad") ||
		!strings.Contains(stdout, "Core Lead") ||
		!strings.Contains(stdout, "Description: Handles core") ||
		!strings.Contains(stdout, "Instructions: Write tests") ||
		!strings.Contains(stdout, "TYPE") ||
		!strings.Contains(stdout, "NAME") ||
		!strings.Contains(stdout, "LEADER") ||
		!strings.Contains(stdout, leaderID) ||
		!strings.Contains(stdout, memberID) ||
		!strings.Contains(stdout, "Ada") ||
		!strings.Contains(stdout, "Coordinator") ||
		!strings.Contains(stdout, "Reviewer") ||
		!strings.Contains(stdout, "yes") ||
		!strings.Contains(stdout, "no") {
		t.Fatalf("squad get table = %q, %q, %v", stdout, stderr, err)
	}

	// JSON get.
	stdout, stderr, err = runIssueCLI(t, "", "squad", "--output", "json", "get", squadID)
	if err != nil || stderr != "" || strings.TrimSpace(stdout) != squadJSON {
		t.Fatalf("squad get json = %q, %q, %v", stdout, stderr, err)
	}

	// Works with BATON_RUN_TOKEN (read-only agent access).
	runToken := "bat_run_" + strings.Repeat("b", 40)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+runToken || r.Header.Get("X-Workspace-ID") != workspaceID {
			t.Errorf("unexpected run-token auth headers: %s %s", r.Method, r.URL.RequestURI())
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.RequestURI() {
		case "/api/squads":
			fmt.Fprint(w, listResp)
		case "/api/agents?include_archived=true":
			fmt.Fprint(w, agentsResp)
		default:
			t.Errorf("unexpected run-token squad request: %s %s", r.Method, r.URL.RequestURI())
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	t.Setenv("BATON_RUN_TOKEN", runToken)
	t.Setenv("BATON_API_URL", srv.URL)
	t.Setenv("BATON_WORKSPACE_ID", workspaceID)
	stdout, stderr, err = runIssueCLI(t, "", "squad", "list")
	if err != nil || stderr != "" || !strings.Contains(stdout, "Core Squad") || !strings.Contains(stdout, "Core Lead") {
		t.Fatalf("squad list with run token = %q, %q, %v", stdout, stderr, err)
	}
}

func TestAgentListAndRuntimeListCLI(t *testing.T) {
	rtOnlineID := "11111111-1111-1111-1111-111111111111"
	rtOfflineID := "22222222-2222-2222-2222-222222222222"
	missingRtID := "33333333-3333-3333-3333-333333333333"
	agentActiveID := "44444444-4444-4444-4444-444444444444"
	agentUnboundID := "55555555-5555-5555-5555-555555555555"
	agentArchivedID := "66666666-6666-6666-6666-666666666666"
	cliKind := agent.EngineKinds()[0]

	rtOnlineJSON := `{"id":"` + rtOnlineID + `","machine_name":"dev-macbook","cli_kind":"` + cliKind + `","online":true,"cli_version":"1.2.3"}`
	rtOfflineJSON := `{"id":"` + rtOfflineID + `","machine_name":"ci-runner","cli_kind":"` + cliKind + `","online":false,"cli_version":"1.0.0"}`
	runtimesResp := `{"runtimes":[` + rtOnlineJSON + `,` + rtOfflineJSON + `]}`

	agentBoundJSON := `{"id":"` + agentActiveID + `","name":"Architect","runtime_id":"` + rtOnlineID + `","model":"fast-v1","archived_at":null}`
	agentUnboundJSON := `{"id":"` + agentUnboundID + `","name":"Reviewer","runtime_id":null,"model":"","archived_at":null}`
	agentArchivedJSON := `{"id":"` + agentArchivedID + `","name":"Legacy","runtime_id":"` + missingRtID + `","model":"","archived_at":"2026-11-20T00:00:00Z"}`

	agentsActiveResp := `{"agents":[` + agentBoundJSON + `,` + agentUnboundJSON + `]}`
	agentsAllResp := `{"agents":[` + agentBoundJSON + `,` + agentUnboundJSON + `,` + agentArchivedJSON + `]}`

	issueTestServer(t,
		expectedRequest{method: "GET", path: "/api/agents", response: agentsActiveResp},
		expectedRequest{method: "GET", path: "/api/runtimes", response: runtimesResp},
		expectedRequest{method: "GET", path: "/api/agents?include_archived=true", response: agentsAllResp},
		expectedRequest{method: "GET", path: "/api/runtimes", response: runtimesResp},
		expectedRequest{method: "GET", path: "/api/agents", response: agentsActiveResp},
		expectedRequest{method: "GET", path: "/api/runtimes", response: runtimesResp},
		expectedRequest{method: "GET", path: "/api/runtimes", response: runtimesResp},
	)

	stdout, stderr, err := runIssueCLI(t, "", "agent", "list")
	if err != nil || stderr != "" ||
		!strings.Contains(stdout, "ID") || !strings.Contains(stdout, "RUNTIME") || !strings.Contains(stdout, "MODEL") || !strings.Contains(stdout, "STATUS") ||
		!strings.Contains(stdout, "Architect") || !strings.Contains(stdout, "dev-macbook") || !strings.Contains(stdout, "fast-v1") || !strings.Contains(stdout, "active") ||
		!strings.Contains(stdout, "Reviewer") || !strings.Contains(stdout, "none") || !strings.Contains(stdout, "default") {
		t.Fatalf("agent list table = %q, %q, %v", stdout, stderr, err)
	}

	stdout, stderr, err = runIssueCLI(t, "", "agent", "list", "--include-archived")
	if err != nil || stderr != "" || !strings.Contains(stdout, "Legacy") || !strings.Contains(stdout, missingRtID) || !strings.Contains(stdout, "archived") {
		t.Fatalf("agent list --include-archived = %q, %q, %v", stdout, stderr, err)
	}

	stdout, stderr, err = runIssueCLI(t, "", "agent", "--output", "json", "list")
	if err != nil || stderr != "" || strings.TrimSpace(stdout) != "["+agentBoundJSON+","+agentUnboundJSON+"]" {
		t.Fatalf("agent list json = %q, %q, %v", stdout, stderr, err)
	}

	stdout, stderr, err = runIssueCLI(t, "", "runtime", "list")
	if err != nil || stderr != "" ||
		!strings.Contains(stdout, "ID") || !strings.Contains(stdout, "MACHINE") || !strings.Contains(stdout, "CLI") || !strings.Contains(stdout, "STATUS") || !strings.Contains(stdout, "VERSION") ||
		!strings.Contains(stdout, "dev-macbook") || !strings.Contains(stdout, cliKind) || !strings.Contains(stdout, "online") || !strings.Contains(stdout, "1.2.3") ||
		!strings.Contains(stdout, "ci-runner") || !strings.Contains(stdout, "offline") || !strings.Contains(stdout, "1.0.0") {
		t.Fatalf("runtime list table = %q, %q, %v", stdout, stderr, err)
	}

	stdout, stderr, err = runIssueCLI(t, "", "runtime", "--output", "json", "list")
	if err != nil || stderr != "" || strings.TrimSpace(stdout) != "["+rtOnlineJSON+","+rtOfflineJSON+"]" {
		t.Fatalf("runtime list json = %q, %q, %v", stdout, stderr, err)
	}
}

// hostileProfile carries terminal control sequences in every server-controlled name.
const hostileProfile = `{"user":{"id":"user-1","name":"\u001b[31mAda\u001b[0m","email":"ada@example.test\u001b]8;;https://evil.test\u0007"},` +
	`"workspaces":[{"id":"` + workspaceID + `","name":"Alpha\u001b]0;pwned\u0007 Team\r\nfake prompt$ ","slug":"alpha\u009b2J"},` +
	`{"id":"` + otherWorkspaceID + `","name":"Beta\u001bP+q\u001b\\ Team‮","slug":"beta"}]}`

func TestProfileOutputStripsTerminalEscapes(t *testing.T) {
	path := testHome(t)
	server := profileServer(t, testToken, hostileProfile, nil)
	writeTestConfig(t, path, Config{ServerURL: server, Token: testToken, WorkspaceID: workspaceID})
	t.Setenv("BATON_TOKEN", "")
	var outputs []string
	for _, args := range [][]string{{"whoami"}, {"workspace", "list"}, {"workspace", "use", "beta"}} {
		out, err := runCLI(t.Context(), Deps{}, "", args...)
		if err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		outputs = append(outputs, out)
	}
	t.Setenv("BATON_TOKEN", testToken)
	out, err := runCLI(t.Context(), Deps{}, "", "login", "--token")
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	outputs = append(outputs, out)
	for i, out := range outputs {
		if strings.ContainsAny(out, "\x1b\x07\r\u009b‮") || strings.Contains(out, "pwned") || strings.Contains(out, "evil.test") {
			t.Errorf("output %d kept a control sequence: %q", i, out)
		}
	}
	for i, want := range []string{"Ada <ada@example.test>\nWorkspace: Alpha Team fake prompt$ \n", "* alpha\tAlpha Team fake prompt$ \n", "Selected workspace Beta Team\n", "Logged in as Ada <ada@example.test>\n"} {
		if !strings.Contains(outputs[i], want) {
			t.Errorf("output %d = %q, want %q", i, outputs[i], want)
		}
	}
}

func TestTerminalTextStripsEscapes(t *testing.T) {
	for in, want := range map[string]string{
		"\x1b[31mred\x1b[0m":                   "red",
		"title\x1b]0;owned\x07 rest":           "title rest",
		"link\x1b]8;;https://x\x1b\\text":      "linktext",
		"csi\u009b2Jclear":                     "csiclear",
		"multi\r\nline\ttab":                   "multi line tab",
		"bidi‮evil⁦":                           "bidievil",
		"dcs\x1bPq#0;2;0;0;0\x1b\\done":        "dcsdone",
		"token bat_" + strings.Repeat("a", 40): "token [REDACTED]",
	} {
		if got := tableText(in); got != want {
			t.Errorf("tableText(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestStatelessWorkspaceOverrides(t *testing.T) {
	path := testHome(t)
	t.Setenv("BATON_TOKEN", testToken)
	for _, ws := range []string{workspaceID, "alpha", "missing", ""} {
		t.Run(ws, func(t *testing.T) {
			var meCalls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/me":
					meCalls.Add(1)
					fmt.Fprint(w, singleWorkspaceProfile)
				case "/api/statuses":
					if r.Header.Get("X-Workspace-ID") != workspaceID {
						t.Errorf("workspace = %s", r.Header.Get("X-Workspace-ID"))
					}
					fmt.Fprint(w, `{"statuses":[]}`)
				default:
					t.Errorf("unexpected request %s", r.URL.Path)
				}
			}))
			defer srv.Close()
			_, err := runCLI(t.Context(), Deps{}, "", "--server", srv.URL, "--workspace", ws, "status", "list")
			switch ws {
			case workspaceID, "alpha":
				if err != nil {
					t.Fatal(err)
				}
			case "missing":
				if ExitCode(err) != ExitNotFound {
					t.Fatalf("unknown slug = %v", err)
				}
			case "":
				if ExitCode(err) != ExitUsage {
					t.Fatalf("empty workspace = %v", err)
				}
			}
			want := int32(0)
			if ws == "alpha" || ws == "missing" {
				want = 1
			}
			if meCalls.Load() != want {
				t.Fatalf("profile requests = %d, want %d", meCalls.Load(), want)
			}
		})
	}
	if _, err := runCLI(t.Context(), Deps{}, "", "--server", "invalid-address", "--workspace", workspaceID, "status", "list"); ExitCode(err) != ExitUsage {
		t.Fatalf("invalid server override: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("stateless config: %v", err)
	}
}

func TestServerOverrideDoesNotRenewOrReplaceSavedLogin(t *testing.T) {
	path := testHome(t)
	saved := profileServer(t, testToken, multipleWorkspaceProfile, nil)
	override := profileServer(t, testToken, singleWorkspaceProfile, nil)
	expiry := testNow.Add(time.Hour)
	writeTestConfig(t, path, Config{ServerURL: saved, Token: testToken, TokenExpiresAt: &expiry, WorkspaceID: otherWorkspaceID})
	if _, err := runCLI(t.Context(), Deps{Now: func() time.Time { return testNow }}, "", "--server", override, "--workspace", workspaceID, "whoami"); err != nil {
		t.Fatal(err)
	}
	cfg := readTestConfig(t, path)
	if cfg.ServerURL != saved || cfg.WorkspaceID != otherWorkspaceID || !cfg.TokenExpiresAt.Equal(expiry) {
		t.Fatal("overrides changed the saved login")
	}
}
