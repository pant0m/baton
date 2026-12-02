//go:build darwin || linux

package cliproc

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"
)

type processOwner struct {
	cmd    *exec.Cmd
	marker []byte
	mu     sync.Mutex // Serialize warm-turn cleanup with reaping the session leader.
	reaped bool
}

func configureProcess(cmd *exec.Cmd) *processOwner {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	marker := "_CLIPROC_OWNER=" + rand.Text()
	cmd.Env = append(cmd.Environ(), marker)
	return &processOwner{cmd: cmd, marker: []byte(marker)}
}

func (o *processOwner) wait(ctx context.Context) (processErr, ctxErr error) {
	// Keep the leader waitable until cleanup ends, so its session ID cannot
	// be recycled. Pipes held by grandchildren must not delay this notification.
	exited := make(chan error, 1)
	go func() { exited <- waitLeader(o.cmd.Process.Pid) }()
	var waitErr error
	cancelled := false
	select {
	case waitErr = <-exited:
	case <-ctx.Done():
		cancelled = true
	}
	ctxErr = ctx.Err()
	o.mu.Lock()
	// The direct child also has an owned handle when table inspection is denied.
	o.stop(false)
	if cancelled {
		_ = o.cmd.Process.Signal(syscall.SIGTERM)
		select {
		case <-exited:
		case <-time.After(3 * time.Second):
			_ = o.cmd.Process.Kill()
		}
	}
	o.reaped = true
	o.mu.Unlock()
	return errors.Join(waitErr, o.cmd.Wait()), ctxErr
}

// Never signal a launch member while keeping the CLI warm.
// If an owned process has left the CLI tree, retire the entire session at turn end.
func (o *processOwner) needsRetirement() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.reaped {
		return false
	}
	known := make(ownedTargets)
	defer known.close()
	return o.signalOwned(true, 0, known)
}

func (o *processOwner) outsideTree(pid int) bool {
	seen := map[int]bool{}
	for pid > 1 && !seen[pid] {
		if pid == o.cmd.Process.Pid {
			return false
		}
		seen[pid] = true
		pid = processParent(pid)
	}
	return true
}

func (o *processOwner) eligible(pid int, keepLeader bool) bool {
	return pid > 1 && pid != os.Getpid() && pid != os.Getppid() && (!keepLeader || pid != o.cmd.Process.Pid)
}

func (o *processOwner) matchesEnvironment(data []byte) bool {
	for entry := range bytes.SplitSeq(data, []byte{0}) {
		if bytes.Equal(entry, o.marker) {
			return true
		}
	}
	return false
}

func (o *processOwner) stop(keepLeader bool) {
	known := make(ownedTargets)
	defer known.close()
	if !o.signalOwned(keepLeader, syscall.SIGTERM, known) {
		return
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		time.Sleep(25 * time.Millisecond)
		if !o.signalOwned(keepLeader, 0, known) {
			return
		}
	}
	// Rescan for children forked during shutdown and wait for their resources.
	deadline = time.Now().Add(time.Second)
	for o.signalOwned(keepLeader, syscall.SIGKILL, known) && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
}

func ProcessAlive(pid int) bool { return pid > 0 && syscall.Kill(pid, 0) != syscall.ESRCH }
