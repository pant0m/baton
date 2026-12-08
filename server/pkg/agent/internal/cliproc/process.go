package cliproc

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"log/slog"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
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

// Finisher is implemented by parsers that hold back output, such as text
// kept by a stream redactor. Finish runs once stdout has ended, whatever the
// outcome, before OnStdoutEOF and Verdict.
type Finisher interface {
	Finish(e *Emitter)
}

// Verdict is a parser's conclusion. A non-empty Failure fails the run and
// Cancelled reports that the engine itself confirmed a cancellation.
type Verdict struct {
	FinalText string
	Failure   string
	Cancelled bool
}

type MountSpec = agent.MountSpec

type ContainerSpec = agent.ContainerSpec

type Spec struct {
	Name      string // Human name used in timeout messages, such as "Claude".
	Binary    string
	Args      []string
	Env       []string
	Dir       string
	Stdin     string
	Timeout   time.Duration
	Redactor  *agent.Redactor
	Cleanup   func()
	Parser    Parser
	Container *ContainerSpec

	// PreserveLines keeps indentation and blank lines for plain-text CLIs.
	PreserveLines bool

	// StdinFile, when set, replaces Stdin with the read end of a pipe whose write end
	// the caller keeps. Start closes it in this process once the child holds it.
	// StdinPipe.Reader provides one.
	StdinFile *os.File

	// IsCancelled, when set, is called once the process has exited. A true
	// result reports the run cancelled even though its context was not, such
	// as after a graceful stop the child honoured by exiting.
	IsCancelled func() bool
	// OnStdoutEOF, when set, runs after the last stdout record was parsed and
	// before Verdict, so a parser can settle state other goroutines own.
	OnStdoutEOF func()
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
	for _, arg := range spec.Args {
		if spec.Redactor.RedactString(arg) != arg {
			cancel()
			cleanup()
			if spec.StdinFile != nil {
				_ = spec.StdinFile.Close()
			}
			return nil, errors.New(spec.Name + " argument contains a credential")
		}
	}
	emitter := &Emitter{ctx: ctx, session: s, redactor: spec.Redactor}
	stdout := &lineWriter{preserveLines: spec.PreserveLines, emit: func(line []byte) { spec.Parser.Line(emitter, line) }}
	stderr := &diagnostics{redactor: spec.Redactor.Stream()}

	execBin := spec.Binary
	execArgs := spec.Args
	execEnv := spec.Env
	if spec.Container != nil {
		envFilePath, envErr := writeContainerEnvFile(ctx, spec.Env)
		if envErr != nil {
			cancel()
			cleanup()
			if spec.StdinFile != nil {
				_ = spec.StdinFile.Close()
			}
			return nil, errors.New(spec.Redactor.RedactString(envErr.Error()))
		}
		prevCleanup := cleanup
		cleanup = func() {
			cleanupContainerRun(execBin, envFilePath)
			prevCleanup()
		}
		execBin, execArgs = buildContainerInvocation(spec, envFilePath)
		execEnv = containerHostEnv()
		for _, arg := range execArgs {
			if spec.Redactor.RedactString(arg) != arg {
				cancel()
				cleanup()
				if spec.StdinFile != nil {
					_ = spec.StdinFile.Close()
				}
				return nil, errors.New(spec.Name + " container argument contains a credential")
			}
		}
	}

	owner, err := startWithRetry(ctx, func() *processOwner {
		cmd := exec.Command(execBin, execArgs...)
		cmd.Env, cmd.Dir = execEnv, spec.Dir
		cmd.Stdin, cmd.Stdout, cmd.Stderr = strings.NewReader(spec.Stdin), stdout, stderr
		if spec.StdinFile != nil {
			cmd.Stdin = spec.StdinFile
		}
		cmd.WaitDelay = 4 * time.Second
		return configureLaunch(ctx, cmd)
	})
	if spec.StdinFile != nil {
		_ = spec.StdinFile.Close()
	}
	if err != nil {
		cancel()
		cleanup()
		return nil, errors.New(spec.Redactor.RedactString(err.Error()))
	}

	go func() {
		defer close(s.done)
		defer close(s.ids)
		defer close(s.usage)
		defer close(s.events)
		defer cancel()
		defer cleanup()

		waitErr, ctxErr := owner.wait(ctx)
		cancelled := spec.IsCancelled != nil && spec.IsCancelled()

		stdout.flush()
		if finisher, ok := spec.Parser.(Finisher); ok {
			finisher.Finish(emitter)
		}
		if spec.OnStdoutEOF != nil {
			spec.OnStdoutEOF()
		}
		s.result = emitter.Result(spec, waitErr, ctxErr, cancelled, stderr.finish())
		if s.result.Outcome == "failed" {
			emitter.Event(protocol.EventKindError, protocol.ErrorEvent(s.result.FailureMessage))
		}
	}()
	return s, nil
}

// Result concludes a run from the process exit, the run context, and the
// parser's verdict. Start calls it; parser tests may call it directly.
func (e *Emitter) Result(spec Spec, waitErr, ctxErr error, cancelled bool, stderr string) agent.Result {
	result := agent.Result{SessionID: e.id}
	var failure string
	switch {
	case errors.Is(ctxErr, context.DeadlineExceeded):
		failure = spec.Name + " run timed out"
	case errors.Is(ctxErr, context.Canceled) || cancelled:
		result.Outcome = "cancelled"
		return result
	default:
		verdict := spec.Parser.Verdict(e, waitErr, stderr)
		result.FinalText = e.Redact(verdict.FinalText)
		switch {
		case verdict.Cancelled:
			result.Outcome = "cancelled"
			return result
		case verdict.Failure == "":
			result.Outcome = "completed"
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
	preserveLines bool
	emit          func([]byte)
	line          []byte
	discard       bool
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
		if w.preserveLines {
			w.emit(bytes.TrimSuffix(w.line, []byte{'\r'}))
		} else if line := bytes.TrimSpace(w.line); len(line) != 0 {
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

// Recording is what a Recorder's parser emitted.
type Recording struct {
	Events     []agent.Event
	Usage      []protocol.UsageSnapshot
	SessionIDs []string
}

// Recorder drives a parser without a process, for parser tests. Writes are
// framed exactly as a child's stdout is.
type Recorder struct {
	Emitter *Emitter
	parser  Parser
	lines   *lineWriter
	session *session
}

// NewRecorder buffers up to size items per stream.
func NewRecorder(ctx context.Context, redactor *agent.Redactor, parser Parser, size int) *Recorder {
	s := &session{
		events: make(chan agent.Event, size), usage: make(chan protocol.UsageSnapshot, size),
		ids: make(chan string, size), done: make(chan struct{}),
	}
	r := &Recorder{Emitter: &Emitter{ctx: ctx, session: s, redactor: redactor}, parser: parser, session: s}
	r.lines = &lineWriter{emit: func(line []byte) { parser.Line(r.Emitter, line) }}
	return r
}

func (r *Recorder) Write(p []byte) (int, error) { return r.lines.Write(p) }

// Close ends stdout as a process exit would and returns everything emitted.
func (r *Recorder) Close() Recording {
	r.lines.flush()
	if finisher, ok := r.parser.(Finisher); ok {
		finisher.Finish(r.Emitter)
	}
	close(r.session.events)
	close(r.session.usage)
	close(r.session.ids)
	var out Recording
	for event := range r.session.events {
		out.Events = append(out.Events, event)
	}
	for snapshot := range r.session.usage {
		out.Usage = append(out.Usage, snapshot)
	}
	for id := range r.session.ids {
		out.SessionIDs = append(out.SessionIDs, id)
	}
	return out
}

// Result concludes the recorded run as if the process exited with waitErr.
func (r *Recorder) Result(name string, waitErr error, stderr string) agent.Result {
	return r.Emitter.Result(Spec{Name: name, Parser: r.parser}, waitErr, nil, false, stderr)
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

// Event emits a payload after redacting it with agent.Redactor.RedactEvent.
func (e *Emitter) Event(kind string, payload any) {
	raw, err := e.redactor.RedactEvent(payload)
	if err == nil {
		send(e.ctx, e.session.events, agent.Event{Kind: kind, Payload: raw, CreatedAt: time.Now().UTC()})
	}
}

// Redactor returns the run redactor, for parsers that stream text through
// agent.StreamRedactor before emitting it.
func (e *Emitter) Redactor() *agent.Redactor { return e.redactor }

// Done is closed when the run context ends.
func (e *Emitter) Done() <-chan struct{} { return e.ctx.Done() }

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

func rewriteContainerAPIURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return raw
	}
	host := u.Hostname()
	if host != "127.0.0.1" && host != "::1" && !strings.EqualFold(host, "localhost") {
		return raw
	}
	if port := u.Port(); port != "" {
		u.Host = net.JoinHostPort("host.docker.internal", port)
	} else {
		u.Host = "host.docker.internal"
	}
	return u.String()
}

func writeContainerEnvFile(ctx context.Context, env []string) (string, error) {
	dir, err := os.MkdirTemp(launchInstallation(ctx).containers, "baton-docker-*")
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, "env")
	var buf strings.Builder
	for _, entry := range env {
		key, val, ok := strings.Cut(entry, "=")
		if !ok || key == "" || strings.ContainsAny(key, "\r\n\x00") {
			continue
		}
		val = strings.NewReplacer("\r", "", "\n", "", "\x00", "").Replace(val)
		if key == "BATON_API_URL" {
			val = rewriteContainerAPIURL(val)
		}
		buf.WriteString(key)
		buf.WriteByte('=')
		buf.WriteString(val)
		buf.WriteByte('\n')
	}
	if err := os.WriteFile(path, []byte(buf.String()), 0600); err != nil {
		_ = os.RemoveAll(dir)
		return "", err
	}
	return path, nil
}

func buildContainerInvocation(spec Spec, envFilePath string) (string, []string) {
	c := spec.Container
	dockerBin := strings.TrimSpace(c.DockerBinary)
	if dockerBin == "" {
		dockerBin = "docker"
	}
	image := strings.TrimSpace(c.Image)
	if image == "" {
		image = "ubuntu:24.04"
	}
	hostWorkDir := c.HostWorkDir
	if hostWorkDir == "" {
		hostWorkDir = spec.Dir
	}
	containerWorkDir := c.ContainerWorkDir
	if containerWorkDir == "" {
		containerWorkDir = hostWorkDir
	}

	args := []string{
		"run", "--rm", "-i", "--init",
		"--security-opt", "no-new-privileges",
		"--cap-drop", "ALL",
		"--add-host=host.docker.internal:host-gateway",
	}
	if network := strings.TrimSpace(c.Network); network != "" {
		args = append(args, "--network", network)
	}
	args = append(args, "--env-file", envFilePath, "--cidfile", filepath.Join(filepath.Dir(envFilePath), "cid"))
	if containerWorkDir != "" {
		args = append(args, "-w", containerWorkDir)
	}
	if hostWorkDir != "" && containerWorkDir != "" {
		args = append(args, "-v", hostWorkDir+":"+containerWorkDir)
	}
	for _, m := range c.Mounts {
		if m.HostPath == "" || m.ContainerPath == "" {
			continue
		}
		vol := m.HostPath + ":" + m.ContainerPath
		if m.ReadOnly {
			vol += ":ro"
		}
		args = append(args, "-v", vol)
	}
	args = append(args, image, spec.Binary)
	args = append(args, spec.Args...)
	return dockerBin, args
}

// Killing an attached Docker client does not stop its container. Docker writes
// the full ID before starting PID 1, in a directory private to this invocation.
func cleanupContainerRun(docker, envFile string) {
	dir := filepath.Dir(envFile)
	defer os.Remove(envFile)
	data, err := os.ReadFile(filepath.Join(dir, "cid"))
	id := strings.TrimSpace(string(data))
	if err != nil || len(id) != 64 {
		_ = os.RemoveAll(dir)
		return
	}
	if _, err = hex.DecodeString(id); err != nil {
		_ = os.RemoveAll(dir)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, docker, "stop", "--time", "3", id)
	cmd.Env = containerHostEnv()
	cmd.WaitDelay = time.Second
	if out, err := cmd.CombinedOutput(); err != nil && !strings.Contains(strings.ToLower(string(out)), "no such container") {
		slog.Warn("could not stop recorded CLI container", "error", err)
		return
	}
	_ = os.RemoveAll(dir)
}

func containerHostEnv() []string {
	var out []string
	for _, entry := range os.Environ() {
		key, _, ok := strings.Cut(entry, "=")
		if !ok || key == "" {
			continue
		}
		upper := strings.ToUpper(key)
		switch {
		case upper == "PATH" || upper == "HOME" || upper == "USER" || upper == "TMPDIR" ||
			upper == "LANG" || upper == "LC_ALL" || upper == "TERM" ||
			strings.HasPrefix(upper, "DOCKER_") || strings.HasPrefix(upper, "XDG_"):
			out = append(out, entry)
		}
	}
	return out
}
