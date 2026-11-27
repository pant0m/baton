//go:build unix

package pi

import (
	"context"
	"os/exec"
	"syscall"
	"time"
)

func configureProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func watchProcess(ctx context.Context, cmd *exec.Cmd, exited <-chan struct{}) {
	select {
	case <-exited:
		if ctx.Err() == nil {
			return
		}
	case <-ctx.Done():
	}

	group := -cmd.Process.Pid
	_ = syscall.Kill(group, syscall.SIGTERM)
	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-exited:
		// The leader can exit while a descendant continues to run.
		if syscall.Kill(group, 0) == syscall.ESRCH {
			return
		}
		<-timer.C
	}
	_ = syscall.Kill(group, syscall.SIGKILL)
}
