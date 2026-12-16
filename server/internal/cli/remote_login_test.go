package cli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestRemoteLoginPollsAndPersistsToken(t *testing.T) {
	cfgPath := testHome(t)

	expiry := testNow.Add(90 * 24 * time.Hour)
	var polls atomic.Int32
	var sawAuthOnAnon atomic.Bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/auth/cli-remote":
			if r.Header.Get("Authorization") != "" || r.Header.Get("X-Workspace-ID") != "" {
				sawAuthOnAnon.Store(true)
			}
			var body struct {
				DeviceName string `json:"device_name"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.DeviceName == "" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"code":"ABCD-EFGH-JKLM-NPQR","poll_secret":"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef","expires_at":"2026-06-01T00:10:00Z","expires_in":600}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/auth/cli-remote/exchange":
			if r.Header.Get("Authorization") != "" || r.Header.Get("X-Workspace-ID") != "" {
				sawAuthOnAnon.Store(true)
			}
			w.Header().Set("Content-Type", "application/json")
			if polls.Add(1) < 2 {
				w.WriteHeader(http.StatusAccepted)
				_, _ = w.Write([]byte(`{"status":"pending"}`))
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status":"approved","token":"` + testToken + `","expires_at":"` + expiry.Format(time.RFC3339) + `"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/me":
			if r.Header.Get("Authorization") != "Bearer "+testToken {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(singleWorkspaceProfile))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	staleToken := "bat_" + strings.Repeat("9", 40)
	writeTestConfig(t, cfgPath, Config{
		ServerURL:   srv.URL,
		AppURL:      "https://app.example.test",
		Token:       staleToken,
		WorkspaceID: "old-ws",
	})

	browserCalled := false
	out, err := runCLI(t.Context(), Deps{
		LoginTimeout:       3 * time.Second,
		RemotePollInterval: 10 * time.Millisecond,
		OpenBrowser: func(string) error {
			browserCalled = true
			return nil
		},
	}, "", "login", "--remote")
	if err != nil {
		t.Fatalf("remote login failed: %v (out=%q)", err, out)
	}
	if browserCalled {
		t.Fatal("remote login must not attempt to open a local browser")
	}
	if sawAuthOnAnon.Load() {
		t.Fatal("remote login create/exchange requests must not send stale Authorization or X-Workspace-ID headers")
	}
	if !strings.Contains(out, "https://app.example.test/cli-auth?remote=ABCD-EFGH-JKLM-NPQR") ||
		!strings.Contains(out, "ada@example.test") ||
		strings.Contains(out, testToken) {
		t.Fatalf("unexpected remote login output: %q", out)
	}
	saved := readTestConfig(t, cfgPath)
	if saved.Token != testToken || saved.TokenExpiresAt == nil || !saved.TokenExpiresAt.Equal(expiry) || saved.WorkspaceID != workspaceID {
		t.Fatalf("unexpected saved config: %+v", saved)
	}
}

func TestRemoteLoginFlagConflictsAndExitCodes(t *testing.T) {
	cfgPath := testHome(t)

	for _, args := range [][]string{
		{"login", "--remote", "--token"},
		{"setup", "--remote", "--token"},
		{"setup", "--remote", "--setup-token"},
	} {
		_, err := runCLI(t.Context(), Deps{}, "", args...)
		if got := ExitCode(err); got != ExitUsage {
			t.Errorf("%v exit code = %d, want %d (%v)", args, got, ExitUsage, err)
		}
	}

	t.Run("rejects_run_token_context", func(t *testing.T) {
		t.Setenv("BATON_RUN_TOKEN", "bat_run_"+strings.Repeat("a", 40))
		_, err := runCLI(t.Context(), Deps{}, "", "login", "--remote")
		if got := ExitCode(err); got != ExitAuth {
			t.Fatalf("login --remote under run token exit = %d, want %d (%v)", got, ExitAuth, err)
		}
	})

	for _, code := range []string{"remote_login_cancelled", "remote_login_inactive"} {
		t.Run(code, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if r.URL.Path == "/api/auth/cli-remote" {
					w.WriteHeader(http.StatusCreated)
					_, _ = w.Write([]byte(`{"code":"ABCD-EFGH-JKLM-NPQR","poll_secret":"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef","expires_at":"2026-06-01T00:10:00Z","expires_in":600}`))
					return
				}
				w.WriteHeader(http.StatusGone)
				_, _ = w.Write([]byte(`{"error":{"code":"` + code + `","message":"inactive"}}`))
			}))
			defer srv.Close()
			writeTestConfig(t, cfgPath, Config{ServerURL: srv.URL, AppURL: srv.URL})
			_, err := runCLI(t.Context(), Deps{
				LoginTimeout:       time.Second,
				RemotePollInterval: 5 * time.Millisecond,
			}, "", "login", "--remote")
			if got := ExitCode(err); got != ExitAuth {
				t.Fatalf("%s exit = %d, want %d (%v)", code, got, ExitAuth, err)
			}
		})
	}
}

func TestSetupRemoteDoesNotSilentlyReuseExistingTokens(t *testing.T) {
	cfgPath := testHome(t)

	oldToken := "bat_" + strings.Repeat("1", 40)
	newToken := testToken
	t.Setenv("BATON_TOKEN", oldToken)

	var remoteCreated atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/auth/cli-remote":
			remoteCreated.Store(true)
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"code":"WXYZ-2345-6789-ABCD","poll_secret":"fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210","expires_at":"2026-06-01T00:10:00Z","expires_in":600}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/auth/cli-remote/exchange":
			_, _ = w.Write([]byte(`{"status":"approved","token":"` + newToken + `"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/me":
			if r.Header.Get("Authorization") != "Bearer "+newToken {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(singleWorkspaceProfile))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	writeTestConfig(t, cfgPath, Config{
		ServerURL: srv.URL,
		AppURL:    srv.URL,
		Token:     oldToken,
	})

	_, err := runCLI(t.Context(), Deps{
		LoginTimeout:       2 * time.Second,
		RemotePollInterval: 5 * time.Millisecond,
	}, "", "setup", "--remote", "--no-start")
	if err != nil {
		t.Fatalf("setup --remote --no-start failed: %v", err)
	}
	if !remoteCreated.Load() {
		t.Fatal("setup --remote reused existing token instead of initiating remote pairing")
	}
	if got := readTestConfig(t, cfgPath).Token; got != newToken {
		t.Fatalf("saved token = %q, want newly paired token", got)
	}
}

func TestSetupRemoteBackgroundDaemonStripsStaleEnvTokens(t *testing.T) {
	cfgPath := testHome(t)
	dataDir := filepath.Join(t.TempDir(), "daemon-data")

	staleToken := "bat_" + strings.Repeat("1", 40)
	staleSetupToken := "bat_setup_" + strings.Repeat("2", 40)
	newToken := testToken
	t.Setenv("BATON_TOKEN", staleToken)
	t.Setenv("BATON_SETUP_TOKEN", staleSetupToken)

	// Compile a tiny cross-platform fake executable that records inherited env vars
	// and writes daemon.json so startDaemonBackground's health check completes cleanly.
	fakeSrcDir := t.TempDir()
	fakeSrc := filepath.Join(fakeSrcDir, "main.go")
	fakeBinName := "fake-baton"
	if runtime.GOOS == "windows" {
		fakeBinName += ".exe"
	}
	fakeBin := filepath.Join(fakeSrcDir, fakeBinName)
	fakeProgram := `package main
import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)
func main() {
	var dataDir string
	for i := 1; i+1 < len(os.Args); i++ {
		if os.Args[i] == "--data-dir" {
			dataDir = os.Args[i+1]
		}
	}
	if dataDir == "" {
		os.Exit(2)
	}
	_ = os.MkdirAll(dataDir, 0700)
	envToken := os.Getenv("BATON_TOKEN")
	envSetup := os.Getenv("BATON_SETUP_TOKEN")
	_ = os.WriteFile(filepath.Join(dataDir, "child_env.txt"), []byte(envToken+"|"+envSetup), 0600)
	resolved := envToken
	if resolved == "" {
		if raw, err := os.ReadFile(os.Getenv("TEST_AUTH_CONFIG_PATH")); err == nil {
			var cfg struct {
				Token string ` + "`json:\"token\"`" + `
			}
			if json.Unmarshal(raw, &cfg) == nil {
				resolved = cfg.Token
			}
		}
	}
	_ = os.WriteFile(filepath.Join(dataDir, "resolved_token.txt"), []byte(resolved), 0600)
	state := fmt.Sprintf("{\"pid\":%d}", os.Getpid())
	_ = os.WriteFile(filepath.Join(dataDir, "daemon.json"), []byte(state), 0600)
	time.Sleep(1500 * time.Millisecond)
}
`
	if err := os.WriteFile(fakeSrc, []byte(fakeProgram), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TEST_AUTH_CONFIG_PATH", cfgPath)
	buildCmd := exec.Command("go", "build", "-o", fakeBin, fakeSrc)
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("build fake daemon binary: %v\n%s", err, string(out))
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/auth/cli-remote":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"code":"WXYZ-2345-6789-ABCD","poll_secret":"fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210","expires_at":"2026-06-01T00:10:00Z","expires_in":600}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/auth/cli-remote/exchange":
			_, _ = w.Write([]byte(`{"status":"approved","token":"` + newToken + `"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/me":
			if r.Header.Get("Authorization") != "Bearer "+newToken {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(singleWorkspaceProfile))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	writeTestConfig(t, cfgPath, Config{
		ServerURL: srv.URL,
		AppURL:    srv.URL,
		Token:     staleToken,
	})

	_, err := runCLI(t.Context(), Deps{
		LoginTimeout:       3 * time.Second,
		RemotePollInterval: 5 * time.Millisecond,
		Executable:         func() (string, error) { return fakeBin, nil },
	}, "", "setup", "--remote", "--data-dir", dataDir, "--machine-name", "devbox")
	t.Cleanup(func() {
		_ = stopDaemonByDataDir(t.Context(), os.Stdout, dataDir, false)
	})
	if err != nil {
		t.Fatalf("setup --remote background start failed: %v", err)
	}
	childEnvBytes, err := os.ReadFile(filepath.Join(dataDir, "child_env.txt"))
	if err != nil {
		t.Fatalf("read child_env.txt: %v", err)
	}
	if string(childEnvBytes) != "|" {
		t.Fatalf("background daemon inherited stale env tokens: %q, want \"|\"", string(childEnvBytes))
	}
	resolvedBytes, err := os.ReadFile(filepath.Join(dataDir, "resolved_token.txt"))
	if err != nil {
		t.Fatalf("read resolved_token.txt: %v", err)
	}
	if string(resolvedBytes) != newToken {
		t.Fatalf("background daemon resolved token = %q, want newly persisted %q", string(resolvedBytes), newToken)
	}
	if got := readTestConfig(t, cfgPath).Token; got != newToken {
		t.Fatalf("saved token = %q, want %q", got, newToken)
	}
}
