package cliproc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"strings"
	"time"

	"baton/server/pkg/agent"
	"baton/server/pkg/protocol"
)

// MaxLineBytes bounds one NDJSON record; longer records are discarded whole.
const MaxLineBytes = 4 << 20

const maxDiagnosticBytes = 8192

// Parser consumes one complete stdout record at a time and reports the run
// verdict once the process has exited.
type Parser interface {
	Line(e *Emitter, line []byte)
	Verdict(e *Emitter, waitErr error, stderr string) Verdict
}

// Verdict is a parser's conclusion. A non-empty Failure fails the run.
type Verdict struct {
	FinalText string
	Failure   string
}

type Spec struct {
	Name     string // Human name used in timeout messages, such as "Claude".
	Binary   string
	Args     []string
	Env      []string
	Dir      string
	Stdin    string
	Timeout  time.Duration
	Redactor *agent.Redactor
	Cleanup  func()
	Parser   Parser

	// StdinFile, when set, replaces Stdin with the read end of a pipe whose write end
	// the caller keeps. Start closes it in this process once the child holds it.
	StdinFile *os.File
}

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

// Start launches the CLI in its own process group. All three streams close
// and cleanup runs before Wait returns.
func Start(ctx context.Context, spec Spec) (agent.Session, error) {
	cleanup := spec.Cleanup
	if cleanup == nil {
		cleanup = func() {}
	}
	var cancel context.CancelFunc
	if spec.Timeout > 0 {
		ctx, cancel = context.WithTimeout(ctx, spec.Timeout)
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
	emitter := &Emitter{ctx: ctx, session: s, redactor: spec.Redactor}
	stdout := &lineWriter{emit: func(line []byte) { spec.Parser.Line(emitter, line) }}
	stderr := &diagnostics{redactor: spec.Redactor.Stream()}
	cmd := exec.Command(spec.Binary, spec.Args...)
	cmd.Env, cmd.Dir = spec.Env, spec.Dir
	cmd.Stdin, cmd.Stdout, cmd.Stderr = strings.NewReader(spec.Stdin), stdout, stderr
	if spec.StdinFile != nil {
		cmd.Stdin = spec.StdinFile
	}
	cmd.WaitDelay = 4 * time.Second
	configureProcess(cmd)
	err := ctx.Err()
	if err == nil {
		err = cmd.Start()
	}
	if spec.StdinFile != nil {
		_ = spec.StdinFile.Close()
	}
	if err != nil {
		cancel()
		cleanup()
		return nil, errors.New(spec.Redactor.RedactString(err.Error()))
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

		stdout.flush()
		s.result = emitter.result(spec, waitErr, ctxErr, stderr.finish())
		if s.result.Outcome == "failed" {
			emitter.Event("error", map[string]string{"message": s.result.FailureMessage})
		}
	}()
	return s, nil
}

func (e *Emitter) result(spec Spec, waitErr, ctxErr error, stderr string) agent.Result {
	result := agent.Result{SessionID: e.id}
	var failure string
	switch {
	case errors.Is(ctxErr, context.DeadlineExceeded):
		failure = spec.Name + " run timed out"
	case errors.Is(ctxErr, context.Canceled):
		result.Outcome = "cancelled"
		return result
	default:
		verdict := spec.Parser.Verdict(e, waitErr, stderr)
		if verdict.Failure == "" {
			result.Outcome = "completed"
			result.FinalText = e.Redact(verdict.FinalText)
			return result
		}
		failure = verdict.Failure
	}
	result.Outcome = "failed"
	result.FailureKind = agent.ClassifyFailure(failure)
	result.FailureMessage = e.Redact(failure)
	return result
}

// ExitFailure describes a non-zero exit with its redacted diagnostics.
func ExitFailure(waitErr error, stderr string) string {
	if waitErr == nil {
		return ""
	}
	message := waitErr.Error()
	if stderr != "" {
		message += ": " + stderr
	}
	return message
}

// lineWriter frames arbitrary pipe chunks on LF. An oversized record is
// dropped through its terminating LF and parsing resumes afterwards.
type lineWriter struct {
	emit    func([]byte)
	line    []byte
	discard bool
}

func (w *lineWriter) Write(p []byte) (int, error) {
	length := len(p)
	for len(p) != 0 {
		line, rest, complete := bytes.Cut(p, []byte{'\n'})
		if !w.discard {
			if len(w.line)+len(line) > MaxLineBytes {
				w.discard = true
				w.line = w.line[:0]
			} else {
				w.line = append(w.line, line...)
			}
		}
		if !complete {
			break
		}
		w.deliver()
		p = rest
	}
	return length, nil
}

func (w *lineWriter) deliver() {
	if !w.discard {
		if line := bytes.TrimSpace(w.line); len(line) != 0 {
			w.emit(line)
		}
	}
	w.line, w.discard = w.line[:0], false
}

// flush delivers a final record that lacked a trailing LF.
func (w *lineWriter) flush() {
	if len(w.line) != 0 || w.discard {
		w.deliver()
	}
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
	if remaining := maxDiagnosticBytes - d.text.Len(); remaining > 0 {
		d.text.WriteString(s[:min(remaining, len(s))])
	}
}

func (d *diagnostics) finish() string {
	d.append(d.redactor.Flush())
	return strings.ToValidUTF8(strings.TrimSpace(d.text.String()), "�")
}

// Emitter publishes redacted session output.
type Emitter struct {
	ctx      context.Context
	session  *session
	redactor *agent.Redactor
	id       string
	seq      int64
}

func send[T any](ctx context.Context, ch chan<- T, item T) {
	select {
	case ch <- item:
	case <-ctx.Done():
	}
}

func (e *Emitter) Redact(text string) string {
	return e.redactor.RedactString(strings.ReplaceAll(text, "\x00", ""))
}

// Event emits a payload after redacting every string key and value.
func (e *Emitter) Event(kind string, payload any) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value any
	if decoder.Decode(&value) != nil {
		return
	}
	raw, err = json.Marshal(e.redactValue(value))
	if err == nil {
		send(e.ctx, e.session.events, agent.Event{Kind: kind, Payload: raw, CreatedAt: time.Now().UTC()})
	}
}

func (e *Emitter) redactValue(value any) any {
	switch value := value.(type) {
	case string:
		return e.Redact(value)
	case json.Number:
		if redacted := e.redactor.RedactString(string(value)); redacted != string(value) {
			return redacted
		}
	case []any:
		for i, item := range value {
			value[i] = e.redactValue(item)
		}
	case map[string]any:
		result := make(map[string]any, len(value))
		for key, item := range value {
			result[e.Redact(key)] = e.redactValue(item)
		}
		return result
	}
	return value
}

// SessionID publishes a new, non-empty redacted session identifier.
func (e *Emitter) SessionID(raw string) {
	id := e.Redact(strings.TrimSpace(raw))
	if id != "" && id != e.id {
		e.id = id
		send(e.ctx, e.session.ids, id)
	}
}

// CurrentSessionID returns the last published session identifier.
func (e *Emitter) CurrentSessionID() string { return e.id }

// Usage publishes a cumulative snapshot with the next observation sequence.
func (e *Emitter) Usage(snapshot protocol.UsageSnapshot) {
	e.seq++
	snapshot.Provider = e.Redact(snapshot.Provider)
	snapshot.Model = e.Redact(snapshot.Model)
	snapshot.ObservationSeq = e.seq
	send(e.ctx, e.session.usage, snapshot)
}
