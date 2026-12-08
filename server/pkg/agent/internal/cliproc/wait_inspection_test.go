//go:build linux || darwin

package cliproc

import (
	"context"
	"os/exec"
	"syscall"
	"testing"
	"time"
)

func TestDeniedWaitInspectionPreservesLiveCLI(t *testing.T) {
	t.Parallel()
	cmd := exec.Command("/bin/sh", "-c", "read line")
	pipe, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	o := configureProcess(cmd)
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { err, _ := o.waitWith(ctx, func(int) error { return syscall.EPERM }); done <- err }()
	select {
	case err := <-done:
		t.Fatalf("healthy CLI terminated: %v", err)
	case <-time.After(150 * time.Millisecond):
	}
	if _, err = pipe.Write([]byte("finish\n")); err != nil {
		t.Fatal(err)
	}
	pipe.Close()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("CLI did not exit")
	}
}
