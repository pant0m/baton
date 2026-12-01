package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/spf13/cobra"

	"baton/server/pkg/agent/runenv"
)

const (
	staleRunToken   = "bat_run_1111111111111111111111111111111111111111"
	rotatedRunToken = "bat_run_2222222222222222222222222222222222222222"
	turnThreeToken  = "bat_run_3333333333333333333333333333333333333333"
	savedPAT        = "bat_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
)

func TestRunEnvOverlayOverridesStaleProcessEnvAndExplicitFlagsWin(t *testing.T) {
	envPath := filepath.Join(t.TempDir(), "run.env")
	t.Setenv("BATON_RUN_ENV_FILE", envPath)
	t.Setenv("BATON_RUN_TOKEN", staleRunToken)
	t.Setenv("BATON_RUN_ID", "run-stale")
	t.Setenv("BATON_API_URL", "http://127.0.0.1:9001")
	t.Setenv("BATON_SERVER_URL", "http://127.0.0.1:9001")
	t.Setenv("BATON_WORKSPACE_ID", "00000000-0000-0000-0000-000000000001")
	t.Setenv("BATON_ISSUE_ID", "issue-stale")
	t.Setenv("BATON_CHAT_ID", "chat-stale")

	if err := runenv.WriteAtomic(envPath, map[string]string{
		"BATON_RUN_TOKEN":    rotatedRunToken,
		"BATON_RUN_ID":       "run-fresh",
		"BATON_SERVER_URL":   "http://127.0.0.1:9002",
		"BATON_WORKSPACE_ID": "00000000-0000-0000-0000-000000000002",
		"BATON_ISSUE_ID":     "issue-fresh",
		"BATON_CHAT_ID":      "chat-fresh",
	}); err != nil {
		t.Fatal(err)
	}

	re := loadRunEnv()
	if !re.active || !re.fromFile || re.err != nil {
		t.Fatalf("loadRunEnv = %+v", re)
	}
	if got := re.RunToken(); got != rotatedRunToken {
		t.Fatalf("RunToken = %q, want %q", got, rotatedRunToken)
	}

	cmd := &cobra.Command{Use: "test"}
	cmd.Flags().String("run-id", "", "")
	cmd.Flags().String("server", "", "")
	cmd.Flags().String("workspace", "", "")
	cmd.Flags().String("issue", "", "")
	cmd.Flags().String("chat", "", "")

	// Without explicit CLI flags, BATON_RUN_ENV_FILE values override stale os.Getenv.
	if got := re.RunID(cmd); got != "run-fresh" {
		t.Fatalf("RunID = %q, want run-fresh", got)
	}
	if got := re.ServerURL(cmd); got != "http://127.0.0.1:9002" {
		t.Fatalf("ServerURL = %q, want http://127.0.0.1:9002", got)
	}
	if got := re.WorkspaceID(cmd); got != "00000000-0000-0000-0000-000000000002" {
		t.Fatalf("WorkspaceID = %q", got)
	}
	if got := re.IssueID(cmd); got != "issue-fresh" {
		t.Fatalf("IssueID = %q, want issue-fresh", got)
	}
	if got := re.ChatID(cmd); got != "chat-fresh" {
		t.Fatalf("ChatID = %q, want chat-fresh", got)
	}

	// With explicit CLI flags set, explicit flags beat both BATON_RUN_ENV_FILE and os.Getenv.
	if err := cmd.ParseFlags([]string{
		"--run-id", "run-flag",
		"--server", "http://127.0.0.1:9999",
		"--workspace", "00000000-0000-0000-0000-000000000099",
		"--issue", "issue-flag",
		"--chat", "chat-flag",
	}); err != nil {
		t.Fatal(err)
	}
	if got := re.RunID(cmd); got != "run-flag" {
		t.Fatalf("flag RunID = %q, want run-flag", got)
	}
	if got := re.ServerURL(cmd); got != "http://127.0.0.1:9999" {
		t.Fatalf("flag ServerURL = %q, want http://127.0.0.1:9999", got)
	}
	if got := re.WorkspaceID(cmd); got != "00000000-0000-0000-0000-000000000099" {
		t.Fatalf("flag WorkspaceID = %q", got)
	}
	if got := re.IssueID(cmd); got != "issue-flag" {
		t.Fatalf("flag IssueID = %q, want issue-flag", got)
	}
	if got := re.ChatID(cmd); got != "chat-flag" {
		t.Fatalf("flag ChatID = %q, want chat-flag", got)
	}
}

func TestCLIIssueListUsesRotatedRunEnvFileAndExplicitFlagsOverride(t *testing.T) {
	var mu sync.Mutex
	var gotAuth, gotWS string
	freshSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gotAuth = r.Header.Get("Authorization")
		gotWS = r.Header.Get("X-Workspace-ID")
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"issues":[]}`))
	}))
	defer freshSrv.Close()

	explicitSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gotAuth = "explicit:" + r.Header.Get("Authorization")
		gotWS = r.Header.Get("X-Workspace-ID")
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"issues":[]}`))
	}))
	defer explicitSrv.Close()

	staleSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("CLI contacted stale server from os.Getenv instead of BATON_RUN_ENV_FILE")
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer staleSrv.Close()

	wsStale := "11111111-1111-1111-1111-111111111111"
	wsFresh := "22222222-2222-2222-2222-222222222222"
	wsExplicit := "33333333-3333-3333-3333-333333333333"

	envPath := filepath.Join(t.TempDir(), "run.env")
	if err := runenv.WriteAtomic(envPath, map[string]string{
		"BATON_RUN_TOKEN":    rotatedRunToken,
		"BATON_SERVER_URL":   freshSrv.URL,
		"BATON_WORKSPACE_ID": wsFresh,
	}); err != nil {
		t.Fatal(err)
	}

	t.Setenv("BATON_HOME", t.TempDir())
	t.Setenv("BATON_RUN_ENV_FILE", envPath)
	t.Setenv("BATON_RUN_TOKEN", staleRunToken)
	t.Setenv("BATON_API_URL", staleSrv.URL)
	t.Setenv("BATON_WORKSPACE_ID", wsStale)

	if _, err := runCLI(t.Context(), Deps{}, "", "issue", "list", "--output", "json"); err != nil {
		t.Fatalf("issue list with BATON_RUN_ENV_FILE failed: %v", err)
	}
	mu.Lock()
	if gotAuth != "Bearer "+rotatedRunToken || gotWS != wsFresh {
		t.Fatalf("got auth=%q ws=%q, want rotated token and %q", gotAuth, gotWS, wsFresh)
	}
	mu.Unlock()

	// Explicit --server and --workspace flags override BATON_RUN_ENV_FILE.
	if _, err := runCLI(t.Context(), Deps{}, "", "issue", "list", "--output", "json", "--server", explicitSrv.URL, "--workspace", wsExplicit); err != nil {
		t.Fatalf("issue list with explicit flags failed: %v", err)
	}
	mu.Lock()
	if gotAuth != "explicit:Bearer "+rotatedRunToken || gotWS != wsExplicit {
		t.Fatalf("got auth=%q ws=%q, want explicit server and workspace %q", gotAuth, gotWS, wsExplicit)
	}
	mu.Unlock()
}

func TestRunEnvFileFailsClosedInsteadOfFallingBackToSavedPersonalConfig(t *testing.T) {
	home := t.TempDir()
	t.Setenv("BATON_HOME", home)
	t.Setenv("BATON_TOKEN", "")
	t.Setenv("BATON_RUN_TOKEN", "")

	personalHit := false
	personalSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		personalHit = true
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"issues":[]}`))
	}))
	defer personalSrv.Close()

	// Write a valid personal ~/.baton/config.json that MUST NEVER be used when BATON_RUN_ENV_FILE is set.
	cfgJSON, _ := json.Marshal(Config{
		ServerURL:   personalSrv.URL,
		Token:       savedPAT,
		WorkspaceID: "44444444-4444-4444-4444-444444444444",
	})
	if err := os.WriteFile(filepath.Join(home, "config.json"), cfgJSON, 0o600); err != nil {
		t.Fatal(err)
	}

	envPath := filepath.Join(t.TempDir(), "run.env")
	t.Setenv("BATON_RUN_ENV_FILE", envPath)

	// 1. Missing BATON_RUN_ENV_FILE fails closed with ExitAuth.
	if _, err := runCLI(t.Context(), Deps{}, "", "issue", "list"); ExitCode(err) != ExitAuth {
		t.Fatalf("missing BATON_RUN_ENV_FILE: exit=%d err=%v, want ExitAuth", ExitCode(err), err)
	}

	// 2. Parked/inactive BATON_RUN_ENV_FILE (empty BATON_RUN_TOKEN) fails closed even if stale BATON_RUN_TOKEN is in os.Getenv.
	t.Setenv("BATON_RUN_TOKEN", staleRunToken)
	if err := runenv.WriteAtomic(envPath, map[string]string{"BATON_RUN_TOKEN": ""}); err != nil {
		t.Fatal(err)
	}
	if _, err := runCLI(t.Context(), Deps{}, "", "issue", "list"); ExitCode(err) != ExitAuth {
		t.Fatalf("empty BATON_RUN_TOKEN in env file: exit=%d err=%v, want ExitAuth", ExitCode(err), err)
	}

	// 3. Personal-only command (`config get`) fails closed when BATON_RUN_ENV_FILE is set.
	if _, err := runCLI(t.Context(), Deps{}, "", "config", "get", "server_url"); ExitCode(err) != ExitAuth {
		t.Fatalf("config get with BATON_RUN_ENV_FILE: exit=%d err=%v, want ExitAuth", ExitCode(err), err)
	}
	if personalHit {
		t.Fatal("personal config.json server was contacted while BATON_RUN_ENV_FILE was set")
	}
}

func TestMCPServeRotatesCredentialsPerRequestViaRunEnvFileAndFailsClosedWhenIdle(t *testing.T) {
	var mu sync.Mutex
	var seenTokens []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seenTokens = append(seenTokens, r.Header.Get("Authorization"))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"issues":[]}`))
	}))
	defer srv.Close()

	home := t.TempDir()
	cfgJSON, _ := json.Marshal(Config{
		ServerURL:   srv.URL,
		Token:       savedPAT,
		WorkspaceID: "55555555-5555-5555-5555-555555555555",
	})
	if err := os.WriteFile(filepath.Join(home, "config.json"), cfgJSON, 0o600); err != nil {
		t.Fatal(err)
	}

	wsID := "66666666-6666-6666-6666-666666666666"
	envPath := filepath.Join(t.TempDir(), "run.env")
	if err := runenv.WriteAtomic(envPath, map[string]string{
		"BATON_RUN_TOKEN":    rotatedRunToken,
		"BATON_API_URL":      srv.URL,
		"BATON_WORKSPACE_ID": wsID,
	}); err != nil {
		t.Fatal(err)
	}

	t.Setenv("BATON_HOME", home)
	t.Setenv("BATON_RUN_ENV_FILE", envPath)
	t.Setenv("BATON_RUN_TOKEN", staleRunToken)
	t.Setenv("BATON_API_URL", srv.URL)
	t.Setenv("BATON_WORKSPACE_ID", wsID)

	inR, inW := io.Pipe()
	var outBuf bytes.Buffer
	done := make(chan error, 1)
	root := NewRootCmd(Deps{Out: &outBuf, Err: io.Discard})
	root.SetIn(inR)
	root.SetArgs([]string{"mcp", "serve"})
	go func() {
		done <- root.ExecuteContext(t.Context())
	}()

	callIssues := func(id int) {
		req := `{"jsonrpc":"2.0","id":` + string(rune('0'+id)) + `,"method":"tools/call","params":{"name":"baton_list_issues","arguments":{}}}` + "\n"
		if _, err := inW.Write([]byte(req)); err != nil {
			t.Fatal(err)
		}
	}

	// Turn 2 token in run.env
	callIssues(1)
	// Wait briefly until first request hits srv, then rotate to turn 3 token, then clear token (parked).
	for {
		mu.Lock()
		n := len(seenTokens)
		mu.Unlock()
		if n >= 1 {
			break
		}
	}

	if err := runenv.WriteAtomic(envPath, map[string]string{
		"BATON_RUN_TOKEN":    turnThreeToken,
		"BATON_API_URL":      srv.URL,
		"BATON_WORKSPACE_ID": wsID,
	}); err != nil {
		t.Fatal(err)
	}
	callIssues(2)
	for {
		mu.Lock()
		n := len(seenTokens)
		mu.Unlock()
		if n >= 2 {
			break
		}
	}

	// Clear token to simulate parked warm process; MCP tool call must fail closed without using savedPAT.
	if err := runenv.WriteAtomic(envPath, map[string]string{"BATON_RUN_TOKEN": ""}); err != nil {
		t.Fatal(err)
	}
	callIssues(3)
	_ = inW.Close()
	if err := <-done; err != nil {
		t.Fatalf("mcp serve exited with error: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(seenTokens) != 2 {
		t.Fatalf("seenTokens = %v, want exactly 2 authenticated calls (3rd failed closed)", seenTokens)
	}
	if seenTokens[0] != "Bearer "+rotatedRunToken || seenTokens[1] != "Bearer "+turnThreeToken {
		t.Fatalf("seenTokens = %v, want [%q, %q]", seenTokens, "Bearer "+rotatedRunToken, "Bearer "+turnThreeToken)
	}
	if !strings.Contains(outBuf.String(), `"isError":true`) {
		t.Fatalf("expected 3rd parked MCP call to return isError:true, got:\n%s", outBuf.String())
	}
}
