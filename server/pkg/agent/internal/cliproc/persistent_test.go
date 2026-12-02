//go:build unix

package cliproc

import (
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"baton/server/pkg/agent"
)

func TestPersistentProcessMultiTurnAndGroupTermination(t *testing.T) {
	dir := t.TempDir()
	scriptPath := filepath.Join(dir, "worker.sh")
	cleanedFile := filepath.Join(dir, "cleaned")
	childReady := filepath.Join(dir, "child-ready")
	childHeartbeat := filepath.Join(dir, "child-hb")

	script := `#!/bin/sh
set -eu
(
  trap 'exit 0' TERM
  printf ready > "` + childReady + `"
  while :; do
    printf '.' >> "` + childHeartbeat + `"
    /bin/sleep 0.02
  done
) </dev/null >/dev/null 2>&1 &
while [ ! -f "` + childReady + `" ]; do /bin/sleep 0.01; done
while IFS= read -r line; do
  printf 'echo:%s\n' "$line"
done
wait
`
	if err := os.WriteFile(scriptPath, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}

	cleaned := false
	proc, err := StartPersistent(PersistentSpec{
		Name:            "TestWorker",
		Binary:          scriptPath,
		Dir:             dir,
		InitialRedactor: agent.NewRedactor("secret-123"),
		Cleanup: func() {
			cleaned = true
			_ = os.WriteFile(cleanedFile, []byte("ok"), 0o600)
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer proc.Close()

	if proc.PID() <= 0 || !proc.Alive() {
		t.Fatalf("PID=%d Alive=%v", proc.PID(), proc.Alive())
	}

	for turn := 1; turn <= 2; turn++ {
		got := make(chan string, 1)
		proc.SetTurnHandlers(func(line []byte) {
			got <- string(line)
		}, nil)
		if _, err := proc.Stdin().WriteJSON(context.Background(), map[string]int{"turn": turn}); err != nil {
			t.Fatalf("turn %d write: %v", turn, err)
		}
		select {
		case reply := <-got:
			if !strings.HasPrefix(reply, "echo:") {
				t.Fatalf("turn %d reply = %q", turn, reply)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("turn %d timed out waiting for stdout", turn)
		}
		proc.SetTurnHandlers(nil, nil)
	}

	if err := proc.Close(); err != nil {
		t.Fatal(err)
	}
	if proc.Alive() {
		t.Fatal("process still reports Alive after Close")
	}
	if !cleaned {
		t.Fatal("cleanup did not run on Close")
	}
	if syscall.Kill(proc.PID(), 0) != syscall.ESRCH {
		t.Fatalf("leader PID %d still alive after Close", proc.PID())
	}
	time.Sleep(40 * time.Millisecond)
	before, _ := os.ReadFile(childHeartbeat)
	time.Sleep(80 * time.Millisecond)
	after, _ := os.ReadFile(childHeartbeat)
	if len(after) != len(before) {
		t.Fatalf("background child in process group survived Close (%d -> %d)", len(before), len(after))
	}
}

func TestVerificationReleasesBackgroundServerPort(t *testing.T) {
	testBackgroundServerPort(t, false)
}

func TestAgentExitReleasesBackgroundServerPort(t *testing.T) {
	testBackgroundServerPort(t, true)
}

func testBackgroundServerPort(t *testing.T, cli bool) {
	t.Helper()
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("Node is required for the background server fixture")
	}
	dir := t.TempDir()
	script := `const fs = require('node:fs');
require('node:net').createServer().listen(0, '127.0.0.1', function() {
  fs.writeFileSync('port', String(this.address().port));
});`
	if err := os.WriteFile(filepath.Join(dir, "server.js"), []byte(script), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := "node server.js </dev/null >/dev/null 2>&1 & echo $! > child; while [ ! -s port ]; do sleep 0.01; done"
	if cli {
		session, _ := start(t, Spec{Binary: "/bin/sh", Args: []string{"-c", cmd}, Dir: dir, Timeout: 5 * time.Second})
		result, err := Drain(session)
		if err != nil || result.Outcome != "completed" {
			t.Fatalf("mock CLI: %+v %v", result, err)
		}
	} else {
		result, err := Exec(t.Context(), agent.CommandSpec{Dir: dir, Command: cmd, Timeout: 5 * time.Second})
		if err != nil || result.ExitCode != 0 {
			t.Fatalf("command: %+v %v", result, err)
		}
	}
	pidText, err := os.ReadFile(filepath.Join(dir, "child"))
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(pidText)))
	if err != nil {
		t.Fatal(err)
	}
	port, err := os.ReadFile(filepath.Join(dir, "port"))
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:"+string(port))
	if err != nil {
		_ = syscall.Kill(pid, syscall.SIGKILL)
		t.Fatalf("background server still owns port: %v", err)
	}
	listener.Close()
}
