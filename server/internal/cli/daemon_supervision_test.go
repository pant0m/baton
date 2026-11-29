package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"baton/server/pkg/agent"
	"baton/server/pkg/protocol"
	"github.com/google/uuid"
)

func TestMain(m *testing.M) {
	if os.Getenv("BATON_TEST_RUN_CLI_MAIN") == "1" {
		_ = os.Unsetenv("BATON_TEST_RUN_CLI_MAIN")
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		cmd := NewRootCmd(Deps{})
		if err := cmd.ExecuteContext(ctx); err != nil {
			cmd.PrintErrln(err)
			os.Exit(ExitCode(err))
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func runSplitCLI(ctx context.Context, deps Deps, input string, args ...string) (string, string, error) {
	var stdout, stderr bytes.Buffer
	deps.Out, deps.Err = &stdout, &stderr
	if deps.OpenBrowser == nil {
		deps.OpenBrowser = func(string) error {
			panic("unexpected browser launch")
		}
	}
	root := NewRootCmd(deps)
	root.SetIn(strings.NewReader(input))
	root.SetArgs(args)
	err := root.ExecuteContext(ctx)
	return stdout.String(), stderr.String(), err
}

func writeFakeEngineBinary(t *testing.T) (agent.EngineSpec, string) {
	t.Helper()
	engine := agent.Engines()[0]
	binPath := filepath.Join(t.TempDir(), "fake-cli")
	script := "#!/bin/sh\n[ \"$1\" = --version ] && printf '2.4.0\\n'\nexit 0\n"
	if err := os.WriteFile(binPath, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	return engine, binPath
}

type mockDaemonServer struct {
	URL           string
	registrations atomic.Int32
	mu            sync.Mutex
	lastMachine   string
	lastWorkspace string
}

func newMockDaemonServer(t *testing.T, allowedToken, profileBody string) *mockDaemonServer {
	t.Helper()
	m := &mockDaemonServer{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+allowedToken {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"code":"unauthorized","message":"unauthorized"}}`))
			return
		}
		switch r.URL.Path {
		case "/api/me":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(profileBody))
		case "/api/daemon/register":
			var req protocol.RegisterRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			m.mu.Lock()
			m.lastMachine = req.MachineName
			m.lastWorkspace = r.Header.Get("X-Workspace-ID")
			m.mu.Unlock()
			m.registrations.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(protocol.RegisterResponse{
				Runtimes: []protocol.RegisteredRuntime{{ID: uuid.New(), Generation: int64(m.registrations.Load())}},
			})
		case "/api/daemon/runs/claim":
			w.WriteHeader(http.StatusNoContent)
		case "/api/daemon/ws":
			w.WriteHeader(http.StatusServiceUnavailable)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	m.URL = srv.URL
	return m
}

func TestDaemonBackgroundLifecycleStatusStopAndLogs(t *testing.T) {
	cfgFile := testHome(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("BATON_TEST_RUN_CLI_MAIN", "1")

	engine, fakeBin := writeFakeEngineBinary(t)
	t.Setenv(engine.BinaryEnv, fakeBin)

	srv := newMockDaemonServer(t, testToken, singleWorkspaceProfile)
	writeTestConfig(t, cfgFile, Config{
		ServerURL:   srv.URL,
		Token:       testToken,
		WorkspaceID: workspaceID,
	})

	dataDir := filepath.Join(filepath.Dir(cfgFile), "daemon")
	browseRoot := t.TempDir()
	t.Cleanup(func() {
		_, _ = runCLI(context.Background(), Deps{}, "", "daemon", "stop", "--data-dir", dataDir)
	})

	// Background start.
	stdout, stderr, err := runSplitCLI(
		t.Context(),
		Deps{},
		"",
		"daemon", "start", "-d",
		"--machine-name=bg-worker",
		"--browse-root="+browseRoot,
	)
	if err != nil {
		t.Fatalf("daemon start -d failed: %v (stdout=%q stderr=%q)", err, stdout, stderr)
	}
	if !strings.Contains(stdout, "Started daemon (pid ") || !strings.Contains(stdout, "daemon.log") {
		t.Fatalf("unexpected start output: %q", stdout)
	}

	// Verify state file exists with 0600 permissions and live PID.
	stateFile := filepath.Join(dataDir, "daemon.json")
	info, err := os.Stat(stateFile)
	if err != nil {
		t.Fatalf("stat daemon.json: %v", err)
	}
	if info.Mode().Perm() != 0600 {
		t.Errorf("daemon.json perm = %o, want 0600", info.Mode().Perm())
	}
	state, err := readDaemonState(stateFile)
	if err != nil || state.PID <= 0 || !daemonProcessAlive(state.PID) {
		t.Fatalf("invalid daemon state: %+v, err=%v", state, err)
	}

	// Wait briefly for registration with mock server.
	deadline := time.Now().Add(3 * time.Second)
	for srv.registrations.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(25 * time.Millisecond)
	}
	if srv.registrations.Load() == 0 {
		t.Fatal("background daemon did not register with server")
	}

	// Duplicate start in both background and foreground modes must fail cleanly.
	for _, extraArgs := range [][]string{
		{"daemon", "start", "-d", "--browse-root=" + browseRoot},
		{"daemon", "start", "--browse-root=" + browseRoot},
	} {
		_, dupErr := runCLI(t.Context(), Deps{}, "", extraArgs...)
		if dupErr == nil || !strings.Contains(dupErr.Error(), "daemon is already running") {
			t.Fatalf("expected duplicate daemon error for %v, got %v", extraArgs, dupErr)
		}
	}

	// Status in table format.
	statusTable, statusStderr, err := runSplitCLI(t.Context(), Deps{
		Now: func() time.Time { return state.StartedAt.Add(65 * time.Second) },
	}, "", "daemon", "status")
	if err != nil || statusStderr != "" {
		t.Fatalf("daemon status table failed: %v (stderr=%q)", err, statusStderr)
	}
	for _, want := range []string{"STATUS", "PID", "UPTIME", "MACHINE", "WORKSPACE", "LOG", "running", "1m5s", "bg-worker", workspaceID} {
		if !strings.Contains(statusTable, want) {
			t.Errorf("daemon status table = %q, missing %q", statusTable, want)
		}
	}

	// Status in JSON format.
	statusJSONOut, _, err := runSplitCLI(t.Context(), Deps{
		Now: func() time.Time { return state.StartedAt.Add(12 * time.Second) },
	}, "", "daemon", "status", "--output", "json")
	if err != nil {
		t.Fatalf("daemon status json failed: %v", err)
	}
	var parsedStatus daemonStatusJSON
	if err := json.Unmarshal([]byte(statusJSONOut), &parsedStatus); err != nil {
		t.Fatalf("decode status json %q: %v", statusJSONOut, err)
	}
	if parsedStatus.Status != "running" || parsedStatus.PID != state.PID || parsedStatus.UptimeSeconds != 12 ||
		parsedStatus.MachineName != "bg-worker" || parsedStatus.WorkspaceID != workspaceID || parsedStatus.ServerURL != srv.URL {
		t.Fatalf("unexpected status json: %+v", parsedStatus)
	}

	// Logs tail (-n) and stderr header separation.
	logPath := filepath.Join(dataDir, "daemon.log")
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("alpha line\nbeta line\ngamma line\n")
	_ = f.Close()

	logsOut, logsErr, err := runSplitCLI(t.Context(), Deps{}, "", "daemon", "logs", "-n", "2")
	if err != nil {
		t.Fatalf("daemon logs -n 2 failed: %v", err)
	}
	if !strings.Contains(logsErr, "Reading "+logPath) {
		t.Errorf("expected Reading header on stderr, got %q", logsErr)
	}
	if logsOut != "beta line\ngamma line\n" {
		t.Errorf("daemon logs stdout = %q, want %q", logsOut, "beta line\ngamma line\n")
	}

	// Logs follow (-f) until context cancel.
	followCtx, cancelFollow := context.WithCancel(t.Context())
	defer cancelFollow()
	var followStdout, followStderr syncBuffer
	followDone := make(chan error, 1)
	go func() {
		cmd := NewRootCmd(Deps{Out: &followStdout, Err: &followStderr})
		cmd.SetArgs([]string{"daemon", "logs", "-f", "-n", "1"})
		followDone <- cmd.ExecuteContext(followCtx)
	}()

	waitUntil(t, 2*time.Second, func() bool {
		return strings.Contains(followStdout.String(), "gamma line\n")
	})

	f, err = os.OpenFile(logPath, os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("delta streamed line\n")
	_ = f.Close()

	waitUntil(t, 2*time.Second, func() bool {
		return strings.Contains(followStdout.String(), "delta streamed line\n")
	})
	cancelFollow()
	if err := <-followDone; err != nil {
		t.Fatalf("daemon logs -f returned error on context cancel: %v", err)
	}

	// Stop the running daemon.
	stopOut, _, err := runSplitCLI(t.Context(), Deps{}, "", "daemon", "stop")
	if err != nil || !strings.Contains(stopOut, "Stopped daemon (pid ") {
		t.Fatalf("daemon stop = %q, %v", stopOut, err)
	}
	if daemonProcessAlive(state.PID) {
		t.Fatalf("daemon process %d is still alive after stop", state.PID)
	}
	if _, err := os.Stat(stateFile); !os.IsNotExist(err) {
		t.Fatalf("daemon.json still exists after stop: %v", err)
	}

	// Status when stopped.
	stoppedTable, _, err := runSplitCLI(t.Context(), Deps{}, "", "daemon", "status")
	if err != nil || !strings.Contains(stoppedTable, "stopped") || !strings.Contains(stoppedTable, " - ") {
		t.Fatalf("stopped status table = %q, %v", stoppedTable, err)
	}
	stoppedJSONOut, _, err := runSplitCLI(t.Context(), Deps{}, "", "daemon", "status", "--output", "json")
	if err != nil || json.Unmarshal([]byte(stoppedJSONOut), &parsedStatus) != nil || parsedStatus.Status != "stopped" || parsedStatus.PID != 0 {
		t.Fatalf("stopped status json = %q, %v", stoppedJSONOut, err)
	}

	// Stop when already stopped cleans stale daemon.json and exits 0.
	if err := writeDaemonState(stateFile, daemonState{PID: 99999999, DataDir: dataDir}); err != nil {
		t.Fatal(err)
	}
	alreadyOut, _, err := runSplitCLI(t.Context(), Deps{}, "", "daemon", "stop")
	if err != nil || strings.TrimSpace(alreadyOut) != "Daemon is not running" {
		t.Fatalf("daemon stop when not running = %q, %v", alreadyOut, err)
	}
	if _, err := os.Stat(stateFile); !os.IsNotExist(err) {
		t.Fatalf("stale daemon.json was not removed: %v", err)
	}
}

func TestDaemonBackgroundEarlyExitAndValidationErrors(t *testing.T) {
	cfgFile := testHome(t)
	t.Setenv("HOME", t.TempDir())

	// Validation errors fail before spawning with proper exit codes.
	_, err := runCLI(t.Context(), Deps{}, "", "daemon", "start", "-d")
	if ExitCode(err) != ExitAuth {
		t.Fatalf("unauthenticated daemon start -d exit = %d (%v), want %d", ExitCode(err), err, ExitAuth)
	}

	writeTestConfig(t, cfgFile, Config{ServerURL: "http://127.0.0.1:8080", Token: testToken})
	_, err = runCLI(t.Context(), Deps{}, "", "daemon", "start", "-d")
	if ExitCode(err) != ExitUsage {
		t.Fatalf("no-workspace daemon start -d exit = %d (%v), want %d", ExitCode(err), err, ExitUsage)
	}

	writeTestConfig(t, cfgFile, Config{ServerURL: "http://127.0.0.1:8080", Token: testToken, WorkspaceID: workspaceID})
	_, err = runCLI(t.Context(), Deps{}, "", "daemon", "start", "-d", "--clis=unknown-engine")
	if ExitCode(err) != ExitUsage {
		t.Fatalf("invalid --clis exit = %d (%v), want %d", ExitCode(err), err, ExitUsage)
	}

	// Logs validation and missing file errors.
	_, err = runCLI(t.Context(), Deps{}, "", "daemon", "logs", "--lines", "0")
	if ExitCode(err) != ExitUsage {
		t.Fatalf("logs --lines 0 exit = %d (%v), want %d", ExitCode(err), err, ExitUsage)
	}
	_, err = runCLI(t.Context(), Deps{}, "", "daemon", "logs", "--data-dir", t.TempDir())
	if ExitCode(err) != ExitNotFound {
		t.Fatalf("missing daemon.log exit = %d (%v), want %d", ExitCode(err), err, ExitNotFound)
	}

	// Early child failure surfaces daemon.log lines.
	failingExe := filepath.Join(t.TempDir(), "fail-daemon")
	if err := os.WriteFile(failingExe, []byte("#!/bin/sh\nprintf 'probe failed: missing runtime binary\\n' >&2\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	_, err = runCLI(t.Context(), Deps{
		Executable: func() (string, error) { return failingExe, nil },
	}, "", "daemon", "start", "-d", "--browse-root="+t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "probe failed: missing runtime binary") {
		t.Fatalf("expected early exit log message, got %v", err)
	}
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func waitUntil(t *testing.T, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("timed out waiting for condition")
}
