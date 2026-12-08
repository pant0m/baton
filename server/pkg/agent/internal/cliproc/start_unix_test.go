//go:build unix

package cliproc

import (
	"context"
	"errors"
	"os/exec"
	"syscall"
	"testing"
)

func TestStartWithRetryRecoversFromETXTBSY(t *testing.T) {
	t.Parallel()

	var built []*processOwner
	var attempts int
	owner, err := startWithRetryFunc(t.Context(), func() *processOwner {
		o := &processOwner{cmd: exec.Command("true")}
		built = append(built, o)
		return o
	}, func(o *processOwner) error {
		attempts++
		if attempts < 3 {
			return &exec.Error{Name: "fake-cli", Err: syscall.ETXTBSY}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("startWithRetryFunc error = %v, want nil", err)
	}
	if attempts != 3 || len(built) != 3 {
		t.Fatalf("attempts=%d built=%d, want 3 fresh commands", attempts, len(built))
	}
	if owner != built[2] {
		t.Fatalf("returned owner is not the final fresh processOwner")
	}
}

func TestStartWithRetryDoesNotRetryOtherErrors(t *testing.T) {
	t.Parallel()

	sentinel := errors.New("permission denied")
	var attempts int
	_, err := startWithRetryFunc(t.Context(), func() *processOwner {
		return &processOwner{cmd: exec.Command("true")}
	}, func(*processOwner) error {
		attempts++
		return sentinel
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("err = %v, want %v", err, sentinel)
	}
	if attempts != 1 {
		t.Fatalf("attempts = %d, want 1", attempts)
	}
}

func TestStartWithRetryRespectsContextCancel(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(t.Context())
	var attempts int
	_, err := startWithRetryFunc(ctx, func() *processOwner {
		return &processOwner{cmd: exec.Command("true")}
	}, func(*processOwner) error {
		attempts++
		cancel()
		return syscall.ETXTBSY
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if attempts != 1 {
		t.Fatalf("attempts = %d, want 1", attempts)
	}
}
