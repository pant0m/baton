//go:build darwin || linux

package cliproc

import (
	"bytes"
	"context"
	"crypto/rand"
	"log/slog"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"
)

type processOwner struct {
	cmd               *exec.Cmd
	marker            []byte
	installation      []byte
	inspectionWarning sync.Once
}

func configureProcess(cmd *exec.Cmd) *processOwner {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	marker := "_CLIPROC_OWNER=" + rand.Text()
	cmd.Env = append(cmd.Environ(), marker)
	return &processOwner{cmd: cmd, marker: []byte(marker)}
}

func (o *processOwner) wait(ctx context.Context) (processErr, ctxErr error) {
	return o.waitWith(ctx, waitLeader)
}

func (o *processOwner) waitWith(ctx context.Context, observe func(int) error) (processErr, ctxErr error) {
	// Keep the leader waitable until cleanup ends, so its session ID cannot
	// be recycled. Pipes held by grandchildren must not delay this notification.
	exited := make(chan error, 1)
	go func() { exited <- observe(o.cmd.Process.Pid) }()
	var waitErr error
	cancelled := false
	select {
	case waitErr = <-exited:
	case <-ctx.Done():
		cancelled = true
	}
	if waitErr != nil {
		o.warnInspection(waitErr)
		done := make(chan error, 1)
		go func() { done <- o.cmd.Wait() }()
		select {
		case err := <-done:
			return err, ctx.Err()
		case <-ctx.Done():
			_ = o.cmd.Process.Kill()
			return <-done, ctx.Err()
		}
	}
	ctxErr = ctx.Err()
	// The direct child also has an owned handle when table inspection is denied.
	o.stop()
	if cancelled {
		_ = o.cmd.Process.Signal(syscall.SIGTERM)
		select {
		case err := <-exited:
			if err != nil {
				_ = o.cmd.Process.Kill()
			}
		case <-time.After(3 * time.Second):
			_ = o.cmd.Process.Kill()
		}
	}
	return o.cmd.Wait(), ctxErr
}

func (o *processOwner) leader() int {
	if o.cmd == nil {
		return -1
	}
	return o.cmd.Process.Pid
}

func eligible(pid int) bool { return pid > 1 && pid != os.Getpid() && pid != os.Getppid() }

func (o *processOwner) matchesEnvironment(data []byte) bool {
	marker, install := false, len(o.installation) == 0
	for entry := range bytes.SplitSeq(data, []byte{0}) {
		marker = marker || bytes.Equal(entry, o.marker)
		install = install || bytes.Equal(entry, o.installation)
	}
	return marker && install
}

func (o *processOwner) stop() {
	known := make(ownedTargets)
	defer known.close()
	if !o.signalOwned(syscall.SIGTERM, known) {
		return
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		time.Sleep(25 * time.Millisecond)
		if !o.signalOwned(0, known) {
			return
		}
	}
	// Rescan for children forked during shutdown and wait for their resources.
	deadline = time.Now().Add(time.Second)
	for o.signalOwned(syscall.SIGKILL, known) && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
}

func recoverProcesses(id string) {
	var legacy int
	launches := map[string]bool{}
	visitEnvironments(func(env []byte) {
		var launch, install string
		for v := range bytes.SplitSeq(env, []byte{0}) {
			if bytes.HasPrefix(v, []byte("_CLIPROC_OWNER=")) {
				launch = string(v)
			}
			if val, ok := bytes.CutPrefix(v, []byte("_CLIPROC_INSTALLATION=")); ok {
				install = string(val)
			}
		}
		if launch != "" {
			if install == "" {
				legacy++
			} else if install == id {
				launches[launch] = true
			}
		}
	})
	logLegacy(legacy)
	for launch := range launches {
		o := processOwner{marker: []byte(launch), installation: []byte("_CLIPROC_INSTALLATION=" + id)}
		o.stop()
	}
}

func ProcessAlive(pid int) bool { return pid > 0 && syscall.Kill(pid, 0) != syscall.ESRCH }

func (o *processOwner) warnInspection(err error) {
	o.inspectionWarning.Do(func() {
		slog.Warn("CLI process inspection unavailable; descendant cleanup may be incomplete", "error", err)
	})
}
