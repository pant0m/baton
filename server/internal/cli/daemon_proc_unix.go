//go:build !windows

package cli

import (
	"errors"
	"io"
	"os/exec"
	"syscall"
)

const noFollowNonblockFlags = syscall.O_NOFOLLOW | syscall.O_NONBLOCK

func reexecProcess(exe string, args []string, env []string, _ io.Writer) error {
	return syscall.Exec(exe, args, env)
}

func daemonProcessAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

func configureDetachedProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}

func terminateDaemonProcess(pid int) error {
	if pid <= 0 {
		return nil
	}
	err := syscall.Kill(pid, syscall.SIGTERM)
	if errors.Is(err, syscall.ESRCH) {
		return nil
	}
	return err
}
