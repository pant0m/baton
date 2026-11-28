//go:build !unix

package cliproc

import (
	"context"
	"os/exec"
)

func configureProcess(_ *exec.Cmd) {}

func watchProcess(ctx context.Context, cmd *exec.Cmd, exited <-chan struct{}) {
	select {
	case <-exited:
	case <-ctx.Done():
		_ = cmd.Process.Kill()
	}
}
