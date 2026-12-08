package cliproc

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"baton/server/pkg/agent"
	"baton/server/pkg/protocol"
)

// PersistentSpec configures a long-lived CLI process that stays open across
// multiple turns for warm session reuse.
type PersistentSpec struct {
	Context         context.Context
	Name            string
	Binary          string
	Args            []string
	Env             []string
	Dir             string
	InitialRedactor *agent.Redactor
	Cleanup         func()
	Container       *ContainerSpec
}

// PersistentProcess manages a child CLI process group whose stdin stays open
// across turns. Only cliproc spawns OS processes and signals process groups.
type PersistentProcess struct {
	owner   *processOwner
	name    string
	pid     int
	stdin   *StdinPipe
	cleanup func()

	procCancel context.CancelFunc
	exited     chan struct{}
	done       chan struct{}

	retryContainerStop func()
	containerMu        sync.Mutex
	closeOnce          sync.Once
	closed             atomic.Bool
	stdinBroken        atomic.Bool
	waitErr            error

	handlerMu sync.Mutex
	onLine    func([]byte)
	onBroken  func()

	stderr *tailBuffer
}

// StartPersistent launches spec in its own process group with an open JSONL
// stdin pipe and line-framed stdout reader.
func StartPersistent(spec PersistentSpec) (*PersistentProcess, error) {
	cleanup := spec.Cleanup
	if cleanup == nil {
		cleanup = func() {}
	}
	redactor := spec.InitialRedactor
	if redactor == nil {
		redactor = agent.NewRedactor()
	}
	for _, arg := range spec.Args {
		if redactor.RedactString(arg) != arg {
			cleanup()
			return nil, errors.New(spec.Name + " argument contains a credential")
		}
	}

	procCtx, procCancel := context.WithCancel(context.Background())
	p := &PersistentProcess{
		name:       spec.Name,
		cleanup:    cleanup,
		procCancel: procCancel,
		exited:     make(chan struct{}),
		done:       make(chan struct{}),
		stderr:     &tailBuffer{limit: maxDiagnosticBytes * 2},
	}

	stdin, err := NewStdinPipe(p.exited, p.handleBroken)
	if err != nil {
		procCancel()
		cleanup()
		return nil, errors.New(redactor.RedactString(err.Error()))
	}
	p.stdin = stdin

	execBin := spec.Binary
	execArgs := spec.Args
	execEnv := spec.Env
	if spec.Container != nil {
		envFilePath, envErr := writeContainerEnvFile(spec.Context, spec.Env)
		if envErr != nil {
			stdin.Close()
			procCancel()
			cleanup()
			return nil, errors.New(redactor.RedactString(envErr.Error()))
		}
		prevCleanup := cleanup
		p.retryContainerStop = func() { cleanupContainerRun(execBin, envFilePath) }
		p.cleanup = func() {
			p.retryContainerStop()
			prevCleanup()
		}
		execBin, execArgs = buildContainerInvocation(Spec{
			Name:      spec.Name,
			Binary:    spec.Binary,
			Args:      spec.Args,
			Dir:       spec.Dir,
			Container: spec.Container,
		}, envFilePath)
		execEnv = containerHostEnv()
		for _, arg := range execArgs {
			if redactor.RedactString(arg) != arg {
				stdin.Close()
				procCancel()
				p.cleanup()
				return nil, errors.New(spec.Name + " container argument contains a credential")
			}
		}
	}

	stdout := &lineWriter{emit: p.deliverLine}
	owner, err := startWithRetry(spec.Context, func() *processOwner {
		cmd := exec.Command(execBin, execArgs...)
		cmd.Env = execEnv
		cmd.Dir = spec.Dir
		cmd.Stdin = stdin.Reader()
		cmd.Stdout = stdout
		cmd.Stderr = p.stderr
		cmd.WaitDelay = 4 * time.Second
		return configureLaunch(spec.Context, cmd)
	})
	_ = stdin.Reader().Close()
	if err != nil {
		stdin.Close()
		procCancel()
		p.cleanup()
		return nil, errors.New(redactor.RedactString(err.Error()))
	}
	p.owner = owner
	p.pid = owner.cmd.Process.Pid

	go func() {
		defer close(p.done)
		defer procCancel()

		p.waitErr, _ = p.owner.wait(procCtx)
		stdout.flush()
		close(p.exited)
	}()

	return p, nil
}

// PID returns the OS process ID of the started child leader.
func (p *PersistentProcess) PID() int { return p.pid }

// Stdin returns the open JSONL pipe feeding the child's standard input.
func (p *PersistentProcess) Stdin() *StdinPipe { return p.stdin }

// Exited is closed once the child process has exited and flushed stdout.
func (p *PersistentProcess) Exited() <-chan struct{} { return p.exited }

// WaitErr returns the child's exit error after Exited has closed.
func (p *PersistentProcess) WaitErr() error {
	<-p.exited
	return p.waitErr
}

// Alive reports whether the child process is still running with an intact stdin pipe.
func (p *PersistentProcess) Alive() bool {
	if p.closed.Load() || p.stdinBroken.Load() {
		return false
	}
	select {
	case <-p.exited:
		return false
	default:
		return true
	}
}

// SetTurnHandlers attaches or detaches (when nil) the active turn's stdout line
// handler and broken-stdin callback. Once SetTurnHandlers(nil, nil) returns, no
// line callback is executing.
func (p *PersistentProcess) SetTurnHandlers(onLine func([]byte), onBroken func()) {
	p.handlerMu.Lock()
	p.onLine = onLine
	p.onBroken = onBroken
	p.handlerMu.Unlock()

}

// ResetStderr clears accumulated stderr diagnostics at the start of a new turn.
func (p *PersistentProcess) ResetStderr() {
	p.stderr.mu.Lock()
	p.stderr.buf = p.stderr.buf[:0]
	p.stderr.mu.Unlock()
}

// Stderr returns bounded, redacted stderr diagnostics captured so far.
func (p *PersistentProcess) Stderr(redactor *agent.Redactor) string {
	raw := p.stderr.String()
	if redactor != nil {
		raw = redactor.RedactString(raw)
	}
	raw = strings.ToValidUTF8(strings.TrimSpace(raw), "")
	return tailUTF8(raw, maxDiagnosticBytes)
}

// Close terminates the process group, waits for all I/O to drain, and runs cleanup.
// It is safe to call more than once.
func (p *PersistentProcess) Close() error {
	first := false
	p.closeOnce.Do(func() {
		first = true
		p.closed.Store(true)
		p.stdin.Close()
		p.procCancel()
		<-p.done
		p.cleanup()
	})
	if !first && p.retryContainerStop != nil {
		p.containerMu.Lock()
		p.retryContainerStop()
		p.containerMu.Unlock()
	}
	return nil
}

func (p *PersistentProcess) deliverLine(line []byte) {
	copied := append([]byte(nil), line...)
	p.handlerMu.Lock()
	fn := p.onLine
	if fn != nil {
		fn(copied)
	}
	p.handlerMu.Unlock()
}

func (p *PersistentProcess) handleBroken() {
	p.stdinBroken.Store(true)
	p.handlerMu.Lock()
	fn := p.onBroken
	p.handlerMu.Unlock()
	if fn != nil {
		fn()
	}
}

// Turn binds one agent.Session and Emitter to a single turn executed on a
// PersistentProcess.
type Turn struct {
	ctx     context.Context
	cancel  context.CancelFunc
	session *session
	emitter *Emitter
	finOnce sync.Once
}

// NewTurn constructs the session channels and Emitter for one turn. onCancel,
// when non-nil, runs before the turn context is cancelled on Session.Cancel().
func NewTurn(parent context.Context, timeout time.Duration, redactor *agent.Redactor, onCancel func()) *Turn {
	var ctx context.Context
	var cancel context.CancelFunc
	if timeout > 0 {
		ctx, cancel = context.WithTimeout(parent, timeout)
	} else {
		ctx, cancel = context.WithCancel(parent)
	}
	if redactor == nil {
		redactor = agent.NewRedactor()
	}
	cancelFn := cancel
	if onCancel != nil {
		cancelFn = func() {
			onCancel()
			cancel()
		}
	}
	s := &session{
		events: make(chan agent.Event, 32),
		usage:  make(chan protocol.UsageSnapshot, 8),
		ids:    make(chan string, 1),
		done:   make(chan struct{}),
		cancel: cancelFn,
	}
	return &Turn{
		ctx:     ctx,
		cancel:  cancel,
		session: s,
		emitter: &Emitter{ctx: ctx, session: s, redactor: redactor},
	}
}

// Session returns the agent.Session streams for this turn.
func (t *Turn) Session() agent.Session { return t.session }

// Emitter returns the redacted event emitter for this turn.
func (t *Turn) Emitter() *Emitter { return t.emitter }

// Context returns the turn context.
func (t *Turn) Context() context.Context { return t.ctx }

// Cancel cancels the turn context directly.
func (t *Turn) Cancel() { t.cancel() }

// Complete finalizes the turn result, emits an error event on failure, and
// closes all session streams so Wait() returns.
func (t *Turn) Complete(name string, parser Parser, waitErr, ctxErr error, cancelled bool, stderr string) agent.Result {
	t.finOnce.Do(func() {
		if finisher, ok := parser.(Finisher); ok {
			finisher.Finish(t.emitter)
		}
		t.session.result = t.emitter.Result(Spec{Name: name, Parser: parser}, waitErr, ctxErr, cancelled, stderr)
		if t.session.result.Outcome == "failed" {
			t.emitter.Event(protocol.EventKindError, protocol.ErrorEvent(t.session.result.FailureMessage))
		}
		t.cancel()
		close(t.session.events)
		close(t.session.usage)
		close(t.session.ids)
		close(t.session.done)
	})
	return t.session.result
}
