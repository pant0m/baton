package cli

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSetupConfigAuthAndWorkspaceSelectionNoStart(t *testing.T) {
	t.Run("stdin token single workspace auto-selects and persists", func(t *testing.T) {
		cfgPath := testHome(t)
		srv := profileServer(t, testToken, singleWorkspaceProfile, nil)

		out, err := runCLI(
			t.Context(),
			Deps{},
			testToken+"\n",
			"setup",
			"--server-url", srv,
			"--app-url", "https://app.baton.test",
			"--token",
			"--no-start",
		)
		if err != nil {
			t.Fatalf("setup --token --no-start: %v (out=%q)", err, out)
		}
		if !strings.Contains(out, "Logged in as Ada <ada@example.test>") ||
			!strings.Contains(out, "Configured workspace Alpha Team (alpha) on "+srv) {
			t.Fatalf("unexpected setup output: %q", out)
		}
		saved := readTestConfig(t, cfgPath)
		if saved.ServerURL != srv || saved.AppURL != "https://app.baton.test" ||
			saved.Token != testToken || saved.WorkspaceID != workspaceID {
			t.Fatalf("saved config = %+v", saved)
		}
	})

	t.Run("BATON_TOKEN is persisted to config and workspace selected by slug", func(t *testing.T) {
		cfgPath := testHome(t)
		t.Setenv("BATON_TOKEN", otherToken)
		srv := profileServer(t, otherToken, multipleWorkspaceProfile, nil)

		out, err := runCLI(
			t.Context(),
			Deps{},
			"",
			"setup",
			"--server-url", srv,
			"--workspace", "beta",
			"--no-start",
		)
		if err != nil {
			t.Fatalf("setup with BATON_TOKEN: %v", err)
		}
		if !strings.Contains(out, "Configured workspace Beta Team (beta)") {
			t.Fatalf("unexpected setup output: %q", out)
		}
		saved := readTestConfig(t, cfgPath)
		if saved.Token != otherToken || saved.WorkspaceID != otherWorkspaceID {
			t.Fatalf("expected BATON_TOKEN and beta workspace persisted, got %+v", saved)
		}
	})

	t.Run("multiple workspaces without --workspace fails with usage error", func(t *testing.T) {
		testHome(t)
		t.Setenv("BATON_TOKEN", testToken)
		srv := profileServer(t, testToken, multipleWorkspaceProfile, nil)

		_, err := runCLI(t.Context(), Deps{}, "", "setup", "--server-url", srv, "--no-start")
		if ExitCode(err) != ExitUsage || !strings.Contains(err.Error(), "pass --workspace <slug>") {
			t.Fatalf("expected ExitUsage asking for --workspace, got %d (%v)", ExitCode(err), err)
		}
	})

	t.Run("unknown workspace slug fails with not found error", func(t *testing.T) {
		testHome(t)
		t.Setenv("BATON_TOKEN", testToken)
		srv := profileServer(t, testToken, multipleWorkspaceProfile, nil)

		_, err := runCLI(t.Context(), Deps{}, "", "setup", "--server-url", srv, "--workspace", "missing", "--no-start")
		if ExitCode(err) != ExitNotFound || !strings.Contains(err.Error(), "alpha, beta") {
			t.Fatalf("expected ExitNotFound listing slugs, got %d (%v)", ExitCode(err), err)
		}
	})

	t.Run("reuses valid saved login without browser and falls back to browser on unauthorized", func(t *testing.T) {
		cfgPath := testHome(t)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/api/me" || r.Header.Get("Authorization") != "Bearer "+testToken {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":{"code":"unauthorized","message":"unauthorized"}}`))
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(singleWorkspaceProfile))
		}))
		defer srv.Close()

		writeTestConfig(t, cfgPath, Config{
			ServerURL: srv.URL,
			AppURL:    "http://127.0.0.1:3000",
			Token:     testToken,
		})

		// OpenBrowser in runCLI panics if invoked, proving saved login is reused.
		out, err := runCLI(t.Context(), Deps{}, "", "setup", "--no-start")
		if err != nil || !strings.Contains(out, "Configured workspace Alpha Team (alpha)") {
			t.Fatalf("reuse saved login failed: %q, %v", out, err)
		}

		// Stale saved token triggers browserLogin fallback.
		writeTestConfig(t, cfgPath, Config{
			ServerURL: srv.URL,
			AppURL:    "http://127.0.0.1:3000",
			Token:     otherToken,
		})
		out, err = runCLI(t.Context(), Deps{
			LoginTimeout: 3 * time.Second,
			OpenBrowser: func(loginURL string) error {
				checkCallback(t, http.MethodGet, callbackTarget(t, loginURL, testToken, ""), http.StatusOK)
				return nil
			},
		}, "", "setup", "--no-start")
		if err != nil || !strings.Contains(out, "Configured workspace Alpha Team (alpha)") {
			t.Fatalf("browser fallback failed: %q, %v", out, err)
		}
		if saved := readTestConfig(t, cfgPath); saved.Token != testToken {
			t.Fatalf("browser fallback did not persist new token: %+v", saved)
		}
	})
}

func TestSetupStartsAndRestartsBackgroundDaemon(t *testing.T) {
	cfgPath := testHome(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("BATON_TEST_RUN_CLI_MAIN", "1")

	engine, fakeBin := writeFakeEngineBinary(t)
	t.Setenv(engine.BinaryEnv, fakeBin)

	srv := newMockDaemonServer(t, testToken, multipleWorkspaceProfile)
	dataDir := filepath.Join(filepath.Dir(cfgPath), "daemon")
	browseRoot := t.TempDir()
	t.Cleanup(func() {
		_, _ = runCLI(context.Background(), Deps{}, "", "daemon", "stop", "--data-dir", dataDir)
	})

	// Initial setup starts background daemon for workspace alpha.
	out1, err := runCLI(
		t.Context(),
		Deps{},
		testToken+"\n",
		"setup",
		"--server-url", srv.URL,
		"--token",
		"--workspace", "alpha",
		"--machine-name", "setup-host-1",
		"--browse-root", browseRoot,
	)
	if err != nil || !strings.Contains(out1, "Started daemon (pid ") {
		t.Fatalf("initial setup failed: %q, %v", out1, err)
	}
	state1, err := readDaemonState(filepath.Join(dataDir, "daemon.json"))
	if err != nil || state1.PID <= 0 {
		t.Fatalf("read first daemon state: %+v, %v", state1, err)
	}
	waitUntil(t, 3*time.Second, func() bool {
		return srv.registrations.Load() >= 1
	})

	// Re-running setup with workspace beta stops the running daemon and starts a fresh one.
	out2, err := runCLI(
		t.Context(),
		Deps{},
		"",
		"setup",
		"--workspace", "beta",
		"--machine-name", "setup-host-2",
		"--browse-root", browseRoot,
	)
	if err != nil {
		t.Fatalf("second setup failed: %q, %v", out2, err)
	}
	if !strings.Contains(out2, "Stopped daemon (pid ") || !strings.Contains(out2, "Started daemon (pid ") {
		t.Fatalf("expected stop + start output on re-setup, got %q", out2)
	}
	state2, err := readDaemonState(filepath.Join(dataDir, "daemon.json"))
	if err != nil || state2.PID <= 0 || state2.PID == state1.PID {
		t.Fatalf("expected new daemon PID, got state1=%d state2=%+v err=%v", state1.PID, state2, err)
	}
	if state2.WorkspaceID != otherWorkspaceID {
		t.Fatalf("state2 workspace = %q, want %q", state2.WorkspaceID, otherWorkspaceID)
	}
	waitUntil(t, 3*time.Second, func() bool {
		srv.mu.Lock()
		defer srv.mu.Unlock()
		return srv.lastMachine == "setup-host-2" && srv.lastWorkspace == otherWorkspaceID
	})

	// Clean stop.
	if _, err := runCLI(t.Context(), Deps{}, "", "daemon", "stop"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "daemon.json")); !os.IsNotExist(err) {
		t.Fatalf("daemon.json still exists: %v", err)
	}
}
