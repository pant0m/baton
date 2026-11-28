//go:build unix

package cliproc

import (
	"context"
	"os/exec"
	"syscall"
	"time"
)

func configureProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// killGroup kills the command's whole process group.
func killGroup(cmd *exec.Cmd) error {
	return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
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
