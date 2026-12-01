//go:build unix

package cliproc

import (
	"context"
	"os"
	"path/filepath"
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
