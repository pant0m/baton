//go:build !darwin && !linux

package cliproc

import (
	"context"
	"os/exec"
)

func recoverProcesses(string) { logLegacy(0) }

type processOwner struct{ cmd *exec.Cmd }

func (o *processOwner) wait(ctx context.Context) (processErr, ctxErr error) {
	exited := make(chan struct{})
	done := make(chan struct{})
	go func() { watchProcess(ctx, o.cmd, exited); close(done) }()
	err := o.cmd.Wait()
	ctxErr = ctx.Err()
	close(exited)
	<-done
	return err, ctxErr
}
