//go:build !unix

package daemon

import (
	"os"
	"os/exec"
	"time"
)

func configureEnvProcessGroup(_ *exec.Cmd) {}

func terminateEnvProcessGroup(proc *os.Process, grace time.Duration, done <-chan struct{}) {
	if proc == nil {
		return
	}
	_ = proc.Kill()
	timer := time.NewTimer(grace)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
	}
}
