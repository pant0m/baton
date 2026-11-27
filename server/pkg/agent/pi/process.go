package pi

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"time"

	"baton/server/pkg/agent"
	"baton/server/pkg/protocol"
)

type session struct {
	events chan agent.Event
	usage  chan protocol.UsageSnapshot
	ids    chan string
	done   chan struct{}
	cancel context.CancelFunc
	result agent.Result
}

func (s *session) Events() <-chan agent.Event           { return s.events }
func (s *session) Usage() <-chan protocol.UsageSnapshot { return s.usage }
func (s *session) SessionID() <-chan string             { return s.ids }
func (s *session) Cancel()                              { s.cancel() }

func (s *session) Wait() (agent.Result, error) {
	<-s.done
	return s.result, nil
}

func startProcess(ctx context.Context, binary string, args, env []string, workDir, prompt string,
	timeout time.Duration, redactor *agent.Redactor, cleanup func(),
) (agent.Session, error) {
	var cancel context.CancelFunc
	if timeout > 0 {
		ctx, cancel = context.WithTimeout(ctx, timeout)
	} else {
		ctx, cancel = context.WithCancel(ctx)
	}
	s := &session{
		events: make(chan agent.Event, 32),
		usage:  make(chan protocol.UsageSnapshot, 8),
		ids:    make(chan string, 1),
		done:   make(chan struct{}),
		cancel: cancel,
	}
	stdout := stream{ctx: ctx, session: s, redactor: redactor}
	stderr := diagnostics{redactor: redactor.Stream()}
	cmd := exec.Command(binary, args...)
	cmd.Env, cmd.Dir = env, workDir
	cmd.Stdin, cmd.Stdout, cmd.Stderr = strings.NewReader(prompt), &stdout, &stderr
	cmd.WaitDelay = 4 * time.Second
	configureProcess(cmd)
	err := ctx.Err()
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		cancel()
		cleanup()
		return nil, errors.New(redactor.RedactString(err.Error()))
	}

	exited := make(chan struct{})
	terminated := make(chan struct{})
	go func() {
		defer close(terminated)
		watchProcess(ctx, cmd, exited)
	}()
	go func() {
		defer close(s.done)
		defer close(s.ids)
		defer close(s.usage)
		defer close(s.events)
		defer cleanup()
		defer cancel()

		waitErr := cmd.Wait()
		ctxErr := ctx.Err()
		close(exited)
		<-terminated

		stdout.flushDeltas()
		s.result = stdout.result(waitErr, ctxErr, stderr.finish())
		if s.result.Outcome == "failed" {
			stdout.emit("error", map[string]string{"message": s.result.FailureMessage})
		}
	}()
	return s, nil
}

type diagnostics struct {
	redactor *agent.StreamRedactor
	text     strings.Builder
}

func (d *diagnostics) Write(p []byte) (int, error) {
	d.append(d.redactor.Write(string(p)))
	return len(p), nil
}

func (d *diagnostics) append(s string) {
	const limit = 8192
	if remaining := limit - d.text.Len(); remaining > 0 {
		d.text.WriteString(s[:min(remaining, len(s))])
	}
}

func (d *diagnostics) finish() string {
	d.append(d.redactor.Flush())
	return strings.TrimSpace(d.text.String())
}
