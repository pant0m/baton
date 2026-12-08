//go:build unix

package claude

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"baton/server/pkg/agent"
	"baton/server/pkg/protocol"
)

// steerPreamble gives a fake CLI the stream-json input surface: it records every stdin line,
// reads the opening prompt, and offers helpers to replay a message or end a turn.
const steerPreamble = `
printf '%s\n' "$@" > args.txt
: > stdin.txt
next() { IFS= read -r line || return 1; printf '%s\n' "$line" >> stdin.txt; }
field() { printf '%s' "$line" | sed -n 's/.*"'"$1"'":"\([^"]*\)".*/\1/p'; }
replay() { printf '{"type":"user","uuid":"%s","isReplay":true,"session_id":"sess-1","message":{"role":"user","content":[{"type":"text","text":"replayed"}]}}\n' "$1"; }
answer() { printf '{"type":"control_response","response":{"subtype":"success","request_id":"%s","response":{"cancelled":%s}}}\n' "$1" "$2"; }
drain() { while next; do :; done; }
next
prompt_id=$(field uuid)
printf '%s\n' '{"type":"system","subtype":"init","session_id":"sess-1","model":"claude-test"}'
`

const (
	inputA = "0b9f5a1e-3c1d-4f7a-9a52-6f1e2d3c4b5a"
	inputB = "7d2c8e4f-1a6b-4c3d-8e9f-0a1b2c3d4e5f"
)

type steerRun struct {
	session agent.SteerableSession
	dir     string
	done    chan struct{}
	events  []agent.Event
	usage   []protocol.UsageSnapshot
	result  agent.Result
}

func startSteerRun(t *testing.T, script string, opts agent.RunOptions) *steerRun {
	t.Helper()
	run := &steerRun{dir: t.TempDir(), done: make(chan struct{})}
	opts.WorkDir, opts.Mode = run.dir, "rpc"
	if opts.Prompt == "" {
		opts.Prompt = "Fix the bug"
	}
	if opts.Timeout == 0 {
		opts.Timeout = 20 * time.Second
	}
	s, err := fakeClaude(t, steerPreamble+script).Start(t.Context(), opts)
	if err != nil {
		t.Fatal(err)
	}
	steerable, ok := s.(agent.SteerableSession)
	if !ok {
		s.Cancel()
		t.Fatalf("rpc mode session %T does not accept input during a run", s)
	}
	run.session = steerable
	go func() {
		defer close(run.done)
		run.events, run.usage, _, run.result = collect(s)
	}()
	t.Cleanup(func() {
		s.Cancel()
		<-run.done
	})
	return run
}

func (r *steerRun) ready(t *testing.T) {
	t.Helper()
	select {
	case <-r.session.Ready():
	case <-time.After(10 * time.Second):
		t.Fatal("session never became ready")
	}
}

func (r *steerRun) wait(t *testing.T) agent.Result {
	t.Helper()
	select {
	case <-r.done:
	case <-time.After(15 * time.Second):
		t.Fatal("session never finished")
	}
	return r.result
}

func (r *steerRun) steer(t *testing.T, timeout time.Duration, id, text string) (agent.SteerOutcome, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), timeout)
	defer cancel()
	return r.session.Steer(ctx, id, text)
}

type stdinLine struct {
	Type      string `json:"type"`
	UUID      string `json:"uuid"`
	RequestID string `json:"request_id"`
	Message   struct {
		Role    string `json:"role"`
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	} `json:"message"`
	Request struct {
		Subtype     string `json:"subtype"`
		MessageUUID string `json:"message_uuid"`
	} `json:"request"`
}

func (l stdinLine) text() string {
	var out strings.Builder
	for _, block := range l.Message.Content {
		out.WriteString(block.Text)
	}
	return out.String()
}

func (r *steerRun) stdin(t *testing.T) []stdinLine {
	t.Helper()
	var lines []stdinLine
	for raw := range strings.Lines(readFile(t, r.dir, "stdin.txt")) {
		var line stdinLine
		if err := json.Unmarshal([]byte(raw), &line); err != nil {
			t.Fatalf("stdin line %q: %v", raw, err)
		}
		lines = append(lines, line)
	}
	return lines
}

func TestSteerIsDeliveredWhenTheCLIReplaysTheInput(t *testing.T) {
	t.Parallel()
	run := startSteerRun(t, `
replay "$prompt_id"
printf '%s\n' '{"type":"assistant","session_id":"sess-1","message":{"content":[{"type":"text","text":"working"}]}}'
next
replay "$(field uuid)"
printf '%s\n' '{"type":"result","subtype":"success","is_error":false,"result":"steered done","session_id":"sess-1","total_cost_usd":0.5,"modelUsage":{"claude-test":{"inputTokens":7,"outputTokens":2,"costUSD":0.5}}}'
drain
`, agent.RunOptions{SessionID: "prev-session", BatonEnv: agent.BatonRunEnv{RunToken: runToken}})
	run.ready(t)
	if !run.session.IsSteerable() {
		t.Fatal("session is not steerable after the CLI replayed the prompt")
	}
	outcome, err := run.steer(t, 5*time.Second, inputA, "/also update the changelog")
	if outcome != agent.SteerDelivered || err != nil {
		t.Fatalf("steer = %s, %v", outcome, err)
	}
	result := run.wait(t)
	if result.Outcome != "completed" || result.FinalText != "steered done" || result.SessionID != "sess-1" {
		t.Fatalf("result = %+v", result)
	}
	select {
	case <-run.session.Settled():
	default:
		t.Fatal("session did not report settling")
	}
	if run.session.IsSteerable() {
		t.Fatal("finished session still claims to be steerable")
	}
	if outcome, err := run.steer(t, time.Second, inputB, "too late"); outcome != agent.SteerFailed || err == nil {
		t.Fatalf("late steer = %s, %v", outcome, err)
	}

	lines := run.stdin(t)
	if len(lines) != 2 {
		t.Fatalf("stdin lines = %+v", lines)
	}
	if lines[0].Type != "user" || lines[0].UUID == "" || lines[0].Message.Role != "user" || lines[0].text() != "Fix the bug" {
		t.Fatalf("prompt line = %+v", lines[0])
	}
	input := lines[1]
	if input.Type != "user" || input.UUID != inputA || !strings.HasSuffix(input.text(), "/also update the changelog") ||
		strings.HasPrefix(input.text(), "/") {
		t.Fatalf("input line = %+v", input)
	}
	args := strings.Split(strings.TrimSpace(readFile(t, run.dir, "args.txt")), "\n")
	for _, want := range [][]string{
		{"-p", "--output-format", "stream-json", "--verbose"}, {"--input-format", "stream-json"},
		{"--replay-user-messages"}, {"--resume", "prev-session"},
	} {
		if !containsRun(args, want) {
			t.Errorf("args %q missing %q", args, want)
		}
	}
	if got := kinds(run.events); !slices.Equal(got, []string{"message", "status"}) {
		t.Errorf("event kinds = %v", got)
	}
	if len(run.usage) != 1 || run.usage[0].InputTokens != 7 || run.usage[0].CostUSD == nil || *run.usage[0].CostUSD != 0.5 {
		t.Errorf("usage = %+v", run.usage)
	}
}

func TestSteerNotTakenUpInTimeIsWithdrawn(t *testing.T) {
	t.Parallel()
	run := startSteerRun(t, `
replay "$prompt_id"
next
next
answer "$(field request_id)" true
printf '%s\n' '{"type":"result","subtype":"success","is_error":false,"result":"done without the input","session_id":"sess-1"}'
drain
`, agent.RunOptions{})
	run.ready(t)
	outcome, err := run.steer(t, 150*time.Millisecond, inputA, "never taken up")
	if outcome != agent.SteerFailed || err == nil || !strings.Contains(err.Error(), "withdrawn") {
		t.Fatalf("steer = %s, %v", outcome, err)
	}
	if result := run.wait(t); result.Outcome != "completed" || result.FinalText != "done without the input" {
		t.Fatalf("result = %+v", result)
	}
	lines := run.stdin(t)
	if len(lines) != 3 || lines[1].UUID != inputA || lines[2].Type != "control_request" ||
		lines[2].Request.Subtype != "cancel_async_message" || lines[2].Request.MessageUUID != inputA || lines[2].RequestID == "" {
		t.Fatalf("stdin lines = %+v", lines)
	}
}

func TestSteerWithdrawalOutcomes(t *testing.T) {
	// Mutates package-level withdrawWait; must not run in parallel with other tests in this package.
	previous := withdrawWait
	withdrawWait = 300 * time.Millisecond
	t.Cleanup(func() { withdrawWait = previous })
	tests := []struct {
		name, script string
		want         agent.SteerOutcome
	}{
		{"already taken up", `id=$(field uuid); next; answer "$(field request_id)" false; replay "$id"`, agent.SteerDelivered},
		{"refused", `next; printf '{"type":"control_response","response":{"subtype":"error","request_id":"%s","error":"unsupported"}}\n' "$(field request_id)"`, agent.SteerUncertain},
		{"taken up but never replayed", `next; answer "$(field request_id)" false`, agent.SteerUncertain},
		{"unanswered", `next`, agent.SteerUncertain},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			run := startSteerRun(t, `
replay "$prompt_id"
next
`+tt.script+`
while [ ! -e finish ]; do sleep 0.05; done
printf '%s\n' '{"type":"result","subtype":"success","is_error":false,"result":"done","session_id":"sess-1"}'
drain
`, agent.RunOptions{})
			run.ready(t)
			outcome, err := run.steer(t, 150*time.Millisecond, inputA, "late input")
			if outcome != tt.want || (err == nil) != (tt.want == agent.SteerDelivered) {
				t.Fatalf("steer = %s, %v, want %s", outcome, err, tt.want)
			}
			if err := os.WriteFile(filepath.Join(run.dir, "finish"), nil, 0600); err != nil {
				t.Fatal(err)
			}
			if result := run.wait(t); result.Outcome != "completed" {
				t.Fatalf("result = %+v", result)
			}
		})
	}
}

func TestSteerIsUncertainWhenTheCLIExitsBeforeReplaying(t *testing.T) {
	t.Parallel()
	run := startSteerRun(t, `
replay "$prompt_id"
next
exit 3
`, agent.RunOptions{})
	run.ready(t)
	outcome, err := run.steer(t, 5*time.Second, inputA, "lost input")
	if outcome != agent.SteerUncertain || err == nil {
		t.Fatalf("steer = %s, %v", outcome, err)
	}
	if result := run.wait(t); result.Outcome != "failed" {
		t.Fatalf("result = %+v", result)
	}
}

func TestSteerIsRefusedUntilTheCLIReplaysThePrompt(t *testing.T) {
	t.Parallel()
	run := startSteerRun(t, `
while [ ! -e go ]; do sleep 0.05; done
replay "$prompt_id"
next
replay "$(field uuid)"
printf '%s\n' '{"type":"result","subtype":"success","is_error":false,"result":"done","session_id":"sess-1"}'
drain
`, agent.RunOptions{})
	if run.session.IsSteerable() {
		t.Fatal("session is steerable before the CLI acknowledged the prompt")
	}
	if outcome, err := run.steer(t, time.Second, inputA, "too early"); outcome != agent.SteerFailed || err == nil {
		t.Fatalf("early steer = %s, %v", outcome, err)
	}
	if err := os.WriteFile(filepath.Join(run.dir, "go"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	run.ready(t)
	if outcome, err := run.steer(t, 5*time.Second, inputB, "now"); outcome != agent.SteerDelivered || err != nil {
		t.Fatalf("steer = %s, %v", outcome, err)
	}
	if outcome, err := run.steer(t, time.Second, inputB, "again"); outcome != agent.SteerFailed || err == nil {
		t.Fatalf("repeated steer = %s, %v", outcome, err)
	}
	if result := run.wait(t); result.Outcome != "completed" {
		t.Fatalf("result = %+v", result)
	}
	if lines := run.stdin(t); len(lines) != 2 || lines[1].UUID != inputB {
		t.Fatalf("stdin lines = %+v", lines)
	}
}

func TestSessionWithoutPromptReplayStaysSingleTurn(t *testing.T) {
	t.Parallel()
	run := startSteerRun(t, `
printf '%s\n' '{"type":"result","subtype":"success","is_error":false,"result":"plain done","session_id":"sess-1"}'
drain
`, agent.RunOptions{})
	run.ready(t)
	if run.session.IsSteerable() {
		t.Fatal("session without a prompt replay claims to be steerable")
	}
	if outcome, err := run.steer(t, time.Second, inputA, "ignored"); outcome != agent.SteerFailed || err == nil {
		t.Fatalf("steer = %s, %v", outcome, err)
	}
	if result := run.wait(t); result.Outcome != "completed" || result.FinalText != "plain done" {
		t.Fatalf("result = %+v", result)
	}
	if lines := run.stdin(t); len(lines) != 1 {
		t.Fatalf("stdin lines = %+v", lines)
	}
}

func TestQueuedInputKeepsTheSessionOpenForItsOwnTurn(t *testing.T) {
	t.Parallel()
	run := startSteerRun(t, `
replay "$prompt_id"
next
first=$(field uuid)
printf '%s\n' '{"type":"result","subtype":"success","is_error":false,"result":"turn one","session_id":"sess-1","total_cost_usd":0.1,"usage":{"input_tokens":3,"output_tokens":1}}'
replay "$first"
next
replay "$(field uuid)"
printf '%s\n' '{"type":"result","subtype":"success","is_error":false,"result":"turn two","session_id":"sess-1","total_cost_usd":0.3,"usage":{"input_tokens":9,"output_tokens":1}}'
drain
`, agent.RunOptions{})
	run.ready(t)
	if outcome, err := run.steer(t, 5*time.Second, inputA, "queued behind the first turn"); outcome != agent.SteerDelivered || err != nil {
		t.Fatalf("first steer = %s, %v", outcome, err)
	}
	if outcome, err := run.steer(t, 5*time.Second, inputB, "folded into the second turn"); outcome != agent.SteerDelivered || err != nil {
		t.Fatalf("second steer = %s, %v", outcome, err)
	}
	if result := run.wait(t); result.Outcome != "completed" || result.FinalText != "turn two" {
		t.Fatalf("result = %+v", result)
	}
	if len(run.usage) != 2 {
		t.Fatalf("usage = %+v", run.usage)
	}
	last := run.usage[1]
	if last.InputTokens != 12 || last.OutputTokens != 2 || last.CostUSD == nil || *last.CostUSD != 0.3 || last.ObservationSeq != 2 {
		t.Fatalf("cumulative usage = %+v", last)
	}
}

func TestCancelReleasesAnInputInFlight(t *testing.T) {
	t.Parallel()
	run := startSteerRun(t, `
replay "$prompt_id"
drain
`, agent.RunOptions{})
	run.ready(t)
	steered := make(chan agent.SteerOutcome, 1)
	go func() {
		outcome, _ := run.session.Steer(context.Background(), inputA, "never replayed")
		steered <- outcome
	}()
	for len(run.stdinRaw()) < 2 {
		time.Sleep(10 * time.Millisecond)
	}
	run.session.Cancel()
	select {
	case outcome := <-steered:
		if outcome == agent.SteerDelivered {
			t.Fatalf("cancelled steer = %s", outcome)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("steer did not return after cancel")
	}
	if result := run.wait(t); result.Outcome != "cancelled" {
		t.Fatalf("result = %+v", result)
	}
}

func (r *steerRun) stdinRaw() []string {
	data, _ := os.ReadFile(filepath.Join(r.dir, "stdin.txt"))
	return strings.Split(strings.TrimSpace(string(data)), "\n")
}

func TestJSONModeStaysSingleShot(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s, err := fakeClaude(t, `printf '%s\n' "$@" > args.txt
/bin/cat > prompt.txt
printf '%s\n' '{"type":"result","subtype":"success","is_error":false,"result":"done","session_id":"s1"}'
`).Start(t.Context(), agent.RunOptions{WorkDir: dir, Prompt: "Fix the bug", Mode: "json", Timeout: 10 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s.(agent.SteerableSession); ok {
		t.Fatal("json mode session accepts input during a run")
	}
	if _, _, _, result := collect(s); result.Outcome != "completed" {
		t.Fatalf("result = %+v", result)
	}
	if args := readFile(t, dir, "args.txt"); strings.Contains(args, "--input-format") || strings.Contains(args, "--replay-user-messages") {
		t.Fatalf("args = %q", args)
	}
	if prompt := readFile(t, dir, "prompt.txt"); prompt != "Fix the bug" {
		t.Fatalf("prompt = %q", prompt)
	}
}
