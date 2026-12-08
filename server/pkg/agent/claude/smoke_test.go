//go:build real_agent_smoke && unix

package claude

import (
	"context"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"baton/server/pkg/agent"
	"baton/server/pkg/protocol"
)

// TestRealClaudeSteerAndResume spends two short model runs: one that takes input during a
// tool call, and one that resumes its session.
func TestRealClaudeSteerAndResume(t *testing.T) {
	t.Parallel()
	if os.Getenv("BATON_RUN_REAL_AGENT_SMOKE") != "1" {
		t.Skip("set BATON_RUN_REAL_AGENT_SMOKE=1 to run the installed Claude Code")
	}
	a := Adapter{BinaryPath: os.Getenv("BATON_CLAUDE_BINARY")}
	probe, err := a.Probe(t.Context())
	if err != nil || !probe.Available || !probe.MidRunInput {
		t.Fatalf("Claude Code probe = %+v, %v", probe, err)
	}
	dir := t.TempDir()
	run := func(prompt, sessionID string, during func(agent.SteerableSession, <-chan struct{})) agent.Result {
		t.Helper()
		s, err := a.Start(t.Context(), agent.RunOptions{
			WorkDir: dir, Prompt: prompt, SessionID: sessionID, Model: "haiku", Mode: "rpc", Timeout: 2 * time.Minute,
		})
		if err != nil {
			t.Fatal(err)
		}
		steerable, ok := s.(agent.SteerableSession)
		if !ok {
			s.Cancel()
			t.Fatalf("session %T does not accept input during a run", s)
		}
		toolStarted := make(chan struct{})
		drained := make(chan []protocol.UsageSnapshot, 1)
		go func() {
			var usage []protocol.UsageSnapshot
			seenTool := false
			for events, snapshots, ids := s.Events(), s.Usage(), s.SessionID(); events != nil || snapshots != nil || ids != nil; {
				select {
				case event, ok := <-events:
					if !ok {
						events = nil
					} else if event.Kind == "tool_start" && !seenTool {
						seenTool = true
						close(toolStarted)
					}
				case snapshot, ok := <-snapshots:
					if !ok {
						snapshots = nil
					} else {
						usage = append(usage, snapshot)
					}
				case _, ok := <-ids:
					if !ok {
						ids = nil
					}
				}
			}
			drained <- usage
		}()
		if during != nil {
			during(steerable, toolStarted)
		}
		result, _ := s.Wait()
		usage := <-drained
		for _, row := range usage {
			cost := "not provided"
			if row.CostUSD != nil {
				cost = strconv.FormatFloat(*row.CostUSD, 'f', -1, 64)
			}
			t.Logf("Claude Code %s: %s input=%d output=%d cache_read=%d cache_write=%d total=%d reported_cost_usd=%s",
				probe.Version, row.Model, row.InputTokens, row.OutputTokens, row.CacheReadTokens, row.CacheWriteTokens, row.TotalTokens, cost)
		}
		if result.Outcome != "completed" || result.SessionID == "" || len(usage) == 0 {
			t.Fatalf("outcome=%s failure=%q resume ID present=%t usage rows=%d", result.Outcome, result.FailureMessage, result.SessionID != "", len(usage))
		}
		return result
	}

	first := run("Use the Bash tool to run `sleep 5`, then reply with the single word DONE.", "", func(s agent.SteerableSession, toolStarted <-chan struct{}) {
		select {
		case <-s.Ready():
		case <-time.After(time.Minute):
			t.Fatal("Claude Code never replayed the prompt")
		}
		if !s.IsSteerable() {
			t.Fatal("Claude Code session is not steerable after the prompt replay")
		}
		select {
		case <-toolStarted:
		case <-time.After(time.Minute):
			t.Fatal("Claude Code never started the tool call")
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		sent := time.Now()
		outcome, err := s.Steer(ctx, uuid.NewString(), "End your final reply with the word EXTRA.")
		t.Logf("input sent during the tool call: %s after %s (err=%v)", outcome, time.Since(sent).Round(100*time.Millisecond), err)
		if outcome != agent.SteerDelivered {
			t.Fatalf("steer = %s, %v", outcome, err)
		}
	})
	if !strings.Contains(first.FinalText, "DONE") || !strings.Contains(first.FinalText, "EXTRA") {
		t.Fatalf("steered reply = %q", first.FinalText)
	}

	second := run("Reply with only the last word of your previous reply.", first.SessionID, nil)
	if second.SessionID != first.SessionID || !strings.Contains(second.FinalText, "EXTRA") {
		t.Fatalf("resumed reply = %q, session kept = %t", second.FinalText, second.SessionID == first.SessionID)
	}
}
