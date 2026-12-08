package cliproc

import (
	"context"
	"time"
)

// startWithRetry launches a freshly built command, briefly retrying on Unix
// ETXTBSY ("text file busy"). On Linux, writing an executable in one goroutine
// while another goroutine forks a child can leave the write FD inherited across
// fork until execve closes it (golang/go#22315).
func startWithRetry(ctx context.Context, build func() *processOwner) (*processOwner, error) {
	return startWithRetryFunc(ctx, build, func(o *processOwner) error {
		return o.cmd.Start()
	})
}

func startWithRetryFunc(
	ctx context.Context,
	build func() *processOwner,
	start func(*processOwner) error,
) (*processOwner, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	delay := 2 * time.Millisecond
	const maxAttempts = 10
	for attempt := range maxAttempts {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		owner := build()
		err := start(owner)
		if err == nil {
			return owner, nil
		}
		if !isTextFileBusy(err) || attempt == maxAttempts-1 {
			return nil, err
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
		delay = min(delay*2, 50*time.Millisecond)
	}
	return nil, ctx.Err()
}

func runWithRetry(ctx context.Context, build func() *processOwner) (processErr, ctxErr error) {
	if err := ctx.Err(); err != nil {
		return err, err
	}
	owner, err := startWithRetry(ctx, build)
	if err != nil {
		return err, ctx.Err()
	}
	return owner.wait(ctx)
}
