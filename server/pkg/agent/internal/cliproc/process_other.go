//go:build !unix

package cliproc

import (
	"context"
	"os/exec"
)

func configureProcess(_ *exec.Cmd) {}

func killGroup(cmd *exec.Cmd) error { return cmd.Process.Kill() }

func ProcessAlive(_ int) bool { return false }

func watchProcess(ctx context.Context, cmd *exec.Cmd, exited <-chan struct{}) {
	select {
	case <-exited:
	case <-ctx.Done():
		_ = cmd.Process.Kill()
	}
}
