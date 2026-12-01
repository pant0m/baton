//go:build unix

package daemon

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
	"time"
)

func configureEnvProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func terminateEnvProcessGroup(proc *os.Process, grace time.Duration, done <-chan struct{}) {
	if proc == nil || proc.Pid <= 0 {
		return
	}
	pid := proc.Pid
	if err := syscall.Kill(-pid, syscall.SIGTERM); err != nil && !errors.Is(err, syscall.ESRCH) {
		_ = proc.Signal(syscall.SIGTERM)
	}
	timer := time.NewTimer(grace)
	defer timer.Stop()
	select {
	case <-done:
		return
	case <-timer.C:
	}
	if err := syscall.Kill(-pid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
		_ = proc.Kill()
	}
	killWait := time.NewTimer(500 * time.Millisecond)
	defer killWait.Stop()
	select {
	case <-done:
	case <-killWait.C:
	}
}
