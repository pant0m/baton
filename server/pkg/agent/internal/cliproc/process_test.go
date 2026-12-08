//go:build unix

package cliproc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"baton/server/pkg/agent"
	"baton/server/pkg/protocol"
)

// lines records every stdout record and reports them as the final text.
type lines struct {
	mu       sync.Mutex
	records  []string
	finished int
	verdict  Verdict
}

func (l *lines) Line(e *Emitter, line []byte) {
	l.mu.Lock()
	l.records = append(l.records, string(line))
	l.mu.Unlock()
	e.Event(protocol.EventKindMessage, protocol.Block(string(line)))
}

func (l *lines) Finish(*Emitter) { l.finished++ }

func (l *lines) Verdict(_ *Emitter, waitErr error, stderr string) Verdict {
	if failure := ExitFailure(waitErr, stderr); failure != "" {
		return Verdict{Failure: failure}
	}
	verdict := l.verdict
	if verdict.FinalText == "" {
		verdict.FinalText = strings.Join(l.records, "|")
	}
	return verdict
}

func script(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "cli")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	return path
}

func start(t *testing.T, spec Spec) (agent.Session, *lines) {
	t.Helper()
	parser, _ := spec.Parser.(*lines)
	if parser == nil {
		parser = &lines{}
		spec.Parser = parser
	}
	if spec.Name == "" {
		spec.Name = "Test"
	}
	if spec.Redactor == nil {
		spec.Redactor = agent.NewRedactor("run-secret-value")
	}
	if spec.Dir == "" {
		spec.Dir = t.TempDir()
	}
	s, err := Start(t.Context(), spec)
	if err != nil {
		t.Fatal(err)
	}
	return s, parser
}

func TestLineWriterDiscardsOversizedRecordsAndRecovers(t *testing.T) {
	t.Parallel()
	var got []string
	w := &lineWriter{emit: func(line []byte) { got = append(got, string(line)) }}
	oversized := bytes.Repeat([]byte("x"), MaxLineBytes+1)
	stream := slices.Concat([]byte("first\n"), oversized, []byte("\nsecond\r\n"), bytes.Repeat([]byte("y"), MaxLineBytes), []byte("\nlast"))
	// Deliver the stream in uneven chunks, as a pipe does.
	for len(stream) != 0 {
		n := min(len(stream), 64<<10+7)
		if _, err := w.Write(stream[:n]); err != nil {
			t.Fatal(err)
		}
		stream = stream[n:]
	}
	w.flush()
	if len(got) != 4 || got[0] != "first" || got[1] != "second" || len(got[2]) != MaxLineBytes || got[3] != "last" {
		t.Fatalf("records = %d %q", len(got), got[:min(2, len(got))])
	}

	got = nil
	_, _ = w.Write(oversized)
	w.flush()
	_, _ = w.Write([]byte("after\n"))
	if !slices.Equal(got, []string{"after"}) {
		t.Fatalf("an unterminated oversized record leaked into the next record: %q", got)
	}
}

func TestStartDeliversFinalRecordWithoutNewline(t *testing.T) {
	t.Parallel()
	s, parser := start(t, Spec{Binary: script(t, `printf 'one\ntwo'`), Timeout: 5 * time.Second})
	result, err := Drain(s)
	if err != nil || result.Outcome != "completed" || result.FinalText != "one|two" {
		t.Fatalf("result = %+v, %v", result, err)
	}
	if parser.finished != 1 {
		t.Fatalf("Finish ran %d times", parser.finished)
	}
}

func TestStartRedactsEventsAndFailures(t *testing.T) {
	t.Parallel()
	s, _ := start(t, Spec{Binary: script(t, `printf 'saw run-secret-value\n'; printf 'leaked run-secret-value' >&2; exit 3`), Timeout: 5 * time.Second})
	var events []agent.Event
	done := make(chan struct{})
	go func() {
		defer close(done)
		for event := range s.Events() {
			events = append(events, event)
		}
	}()
	for range s.Usage() {
	}
	for range s.SessionID() {
	}
	<-done
	result, _ := s.Wait()
	if result.Outcome != "failed" || strings.Contains(result.FailureMessage, "run-secret-value") ||
		!strings.Contains(result.FailureMessage, "leaked [REDACTED]") {
		t.Fatalf("result = %+v", result)
	}
	if len(events) != 2 || string(events[0].Payload) != `{"type":"block","text":"saw [REDACTED]"}` ||
		events[1].Kind != protocol.EventKindError || !json.Valid(events[1].Payload) ||
		strings.Contains(string(events[1].Payload), "run-secret-value") {
		t.Fatalf("events = %+v", events)
	}
}

func TestStartRejectsCredentialsInArguments(t *testing.T) {
	t.Parallel()
	cleaned := false
	for _, args := range [][]string{
		{"--key", "run-secret-value"},
		{"--token=prefix-run-secret-value"},
		{"bat_run_" + strings.Repeat("a", 40)},
	} {
		_, err := Start(t.Context(), Spec{
			Name: "Test", Binary: "/bin/echo", Args: args, Redactor: agent.NewRedactor("run-secret-value"),
			Parser: &lines{}, Cleanup: func() { cleaned = true },
		})
		if err == nil || err.Error() != "Test argument contains a credential" || strings.Contains(err.Error(), "secret") {
			t.Fatalf("args %q: err = %v", args, err)
		}
		if !cleaned {
			t.Fatal("rejected start did not run cleanup")
		}
		cleaned = false
	}
}

func groupScript(dir string) string {
	return `
(
  trap '' TERM
  printf ready > ` + dir + `/child-ready
  while :; do
    printf '.' >> ` + dir + `/child-heartbeat
    /bin/sleep 0.02
  done
) </dev/null >/dev/null 2>&1 &
while [ ! -f ` + dir + `/child-ready ]; do /bin/sleep 0.01; done
printf 'started\n'
wait`
}

func waitFor(t *testing.T, path string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		if _, err := os.Stat(path); err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s never appeared", path)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func assertStopped(t *testing.T, heartbeat string) {
	t.Helper()
	read := func() int {
		data, _ := os.ReadFile(heartbeat)
		return len(data)
	}
	time.Sleep(50 * time.Millisecond)
	before := read()
	time.Sleep(150 * time.Millisecond)
	if after := read(); after != before {
		t.Fatalf("a grandchild that ignores SIGTERM kept running: %d -> %d", before, after)
	}
}

func TestStartKillsTheProcessGroup(t *testing.T) {
	t.Parallel()
	t.Run("cancel", func(t *testing.T) {
		dir := t.TempDir()
		s, _ := start(t, Spec{Binary: script(t, groupScript(dir)), Dir: dir, Timeout: 20 * time.Second})
		waitFor(t, filepath.Join(dir, "child-ready"))
		s.Cancel()
		result, err := Drain(s)
		if err != nil || result.Outcome != "cancelled" {
			t.Fatalf("result = %+v, %v", result, err)
		}
		assertStopped(t, filepath.Join(dir, "child-heartbeat"))
	})
	t.Run("timeout", func(t *testing.T) {
		dir := t.TempDir()
		s, _ := start(t, Spec{Name: "Slow", Binary: script(t, groupScript(dir)), Dir: dir, Timeout: 500 * time.Millisecond})
		result, err := Drain(s)
		if err != nil || result.Outcome != "failed" || result.FailureMessage != "Slow run timed out" {
			t.Fatalf("result = %+v, %v", result, err)
		}
		assertStopped(t, filepath.Join(dir, "child-heartbeat"))
	})
}

func TestStartHooks(t *testing.T) {
	t.Parallel()
	var order []string
	var mu sync.Mutex
	record := func(step string) {
		mu.Lock()
		order = append(order, step)
		mu.Unlock()
	}
	s, _ := start(t, Spec{
		Binary: script(t, `printf 'line\n'`), Timeout: 5 * time.Second,
		IsCancelled: func() bool { record("exited"); return true },
		OnStdoutEOF: func() { record("eof") },
		Cleanup:     func() { record("cleanup") },
	})
	result, _ := Drain(s)
	if result.Outcome != "cancelled" || !slices.Equal(order, []string{"exited", "eof", "cleanup"}) {
		t.Fatalf("result = %+v, hook order = %v", result, order)
	}

	s, _ = start(t, Spec{Binary: script(t, `printf 'line\n'`), Timeout: 5 * time.Second,
		Parser: &lines{verdict: Verdict{Cancelled: true, FinalText: "partial"}}})
	if result, _ := Drain(s); result.Outcome != "cancelled" || result.FinalText != "partial" {
		t.Fatalf("parser-confirmed cancel = %+v", result)
	}
}

func TestStdinPipeWrites(t *testing.T) {
	stopped := make(chan struct{})
	broken := 0
	pipe, err := NewStdinPipe(stopped, func() { broken++ })
	if err != nil {
		t.Fatal(err)
	}
	defer pipe.Reader().Close()
	frames := make(chan string, 1)
	go func() {
		data := make([]byte, 64)
		n, _ := pipe.Reader().Read(data)
		frames <- string(data[:n])
	}()
	if n, err := pipe.WriteJSON(t.Context(), map[string]string{"type": "prompt"}); err != nil || n != len(`{"type":"prompt"}`)+1 {
		t.Fatalf("write = %d, %v", n, err)
	}
	if got := <-frames; got != `{"type":"prompt"}`+"\n" {
		t.Fatalf("frame = %q", got)
	}

	// Nobody reads the pipe, so a frame larger than its buffer blocks until
	// the context interrupts it.
	if err := pipe.Lock(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !pipe.Busy() {
		t.Fatal("locked pipe is not busy")
	}
	blocked := make(chan error, 1)
	go func() {
		waitCtx, stop := context.WithTimeout(t.Context(), 30*time.Millisecond)
		defer stop()
		blocked <- pipe.Lock(waitCtx)
	}()
	if err := <-blocked; !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("second writer = %v, want it to wait for the slot", err)
	}
	// Start the write deadline after the lock-contention check finishes so CI
	// scheduling delay cannot expire the context before WriteFrame begins.
	writeCtx, cancel := context.WithTimeout(t.Context(), 150*time.Millisecond)
	defer cancel()
	n, interrupted, err := pipe.WriteFrame(writeCtx, bytes.Repeat([]byte("x"), 4<<20))
	pipe.Unlock()
	if !interrupted || !errors.Is(err, context.DeadlineExceeded) || n == 0 || n >= 4<<20 || broken != 1 {
		t.Fatalf("blocked write = %d, %t, %v, broken %d", n, interrupted, err, broken)
	}

	close(stopped)
	if err := pipe.Lock(context.Background()); !errors.Is(err, ErrStdinDone) {
		// The slot may be free, so a done pipe can still be locked; it must
		// not block forever either way.
		if err != nil {
			t.Fatalf("lock after done = %v", err)
		}
		pipe.Unlock()
	}
	pipe.Close()
	pipe.Close()
	if !pipe.Closed() {
		t.Fatal("pipe is not closed")
	}
	if _, err := pipe.WriteJSON(context.Background(), "late"); err == nil {
		t.Fatal("write after close succeeded")
	}
}

func TestRun(t *testing.T) {
	t.Parallel()
	stdout, stderr, err := Run(t.Context(), Command{
		Binary: script(t, `/bin/cat; printf 'err' >&2; exit 2`), Stdin: "input", StdoutLimit: 3, StderrLimit: 64, Timeout: 5 * time.Second,
	})
	if string(stdout) != "inp" || string(stderr) != "err" || !ExitedNonZero(err) {
		t.Fatalf("run = %q, %q, %v", stdout, stderr, err)
	}
	if _, _, err := Run(t.Context(), Command{Binary: filepath.Join(t.TempDir(), "missing")}); err == nil || ExitedNonZero(err) {
		t.Fatalf("missing binary err = %v", err)
	}
	dir := t.TempDir()
	_, _, err = Run(t.Context(), Command{Binary: script(t, groupScript(dir)), Dir: dir, Timeout: 300 * time.Millisecond})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("timeout err = %v", err)
	}
	assertStopped(t, filepath.Join(dir, "child-heartbeat"))
}

func TestEnvReservesBatonVariables(t *testing.T) {
	t.Setenv("BATON_TOKEN", "parent-secret")
	t.Setenv("EXAMPLE_API_KEY", "host-key-secret")
	env, secrets, err := Env(map[string]string{"AGENT": "agent-value"}, &agent.BatonRunEnv{RunToken: "run-token", Scope: "chat"})
	if err != nil {
		t.Fatal(err)
	}
	joined := "\n" + strings.Join(env, "\n") + "\n"
	for _, want := range []string{"\nBATON_RUN_SCOPE=chat\n", "\nBATON_RUN_TOKEN=run-token\n", "\nAGENT=agent-value\n"} {
		if !strings.Contains(joined, want) {
			t.Errorf("env lacks %q", strings.TrimSpace(want))
		}
	}
	if strings.Contains(joined, "BATON_TOKEN=") || strings.Contains(joined, "\nBATON_SCOPE=") {
		t.Errorf("env = %s", joined)
	}
	for _, want := range []string{"host-key-secret", "agent-value", "run-token"} {
		if !slices.Contains(secrets, want) {
			t.Errorf("secrets lack %q", want)
		}
	}
	for _, key := range []string{"BATON_X", "LD_PRELOAD", "DYLD_INSERT_LIBRARIES", "A=B", ""} {
		if _, _, err := Env(map[string]string{key: "v"}, nil); err == nil {
			t.Errorf("override %q accepted", key)
		}
	}

	leaderEnv, _, err := Env(nil, &agent.BatonRunEnv{RunToken: "run-token", Scope: "issue", IsSquadLeader: true})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(leaderEnv, "BATON_IS_SQUAD_LEADER=1") {
		t.Errorf("squad leader env lacks BATON_IS_SQUAD_LEADER=1: %v", leaderEnv)
	}
}
