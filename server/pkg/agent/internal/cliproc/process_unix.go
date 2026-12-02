//go:build unix

package cliproc

import (
	"context"
	"os/exec"
	"syscall"
	"time"
)

func configureProcess(cmd *exec.Cmd) {
	// A private session prevents unrelated host processes from joining the group.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}

// killGroup kills the command's whole process group.
func killGroup(cmd *exec.Cmd) error {
	return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
}

// ProcessAlive reports whether a host PID still exists in the OS process table.
func ProcessAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	return syscall.Kill(pid, 0) != syscall.ESRCH
}

func watchProcess(ctx context.Context, cmd *exec.Cmd, exited <-chan struct{}) {
	select {
	case <-exited:
	case <-ctx.Done():
	}

	group := -cmd.Process.Pid
	// The leader can exit while a descendant is still running.
	if syscall.Kill(group, 0) == syscall.ESRCH {
		return
	}
	_ = syscall.Kill(group, syscall.SIGTERM)
	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			if syscall.Kill(group, 0) == syscall.ESRCH {
				return
			}
		case <-timer.C:
			_ = syscall.Kill(group, syscall.SIGKILL)
			return
		}
	}
}
