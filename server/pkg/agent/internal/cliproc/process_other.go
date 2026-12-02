//go:build !unix

package cliproc

import (
	"context"
	"os/exec"
)

func configureProcess(cmd *exec.Cmd) *processOwner { return &processOwner{cmd} }

func ProcessAlive(_ int) bool { return false }

func watchProcess(ctx context.Context, cmd *exec.Cmd, exited <-chan struct{}) {
	select {
	case <-exited:
	case <-ctx.Done():
		_ = cmd.Process.Kill()
	}
}
