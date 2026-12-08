//go:build real_agent_smoke

package grok

import (
	"os"
	"strings"
	"testing"
	"time"

	"baton/server/pkg/agent"
)

func TestRealGrokSmoke(t *testing.T) {
	t.Parallel()
	if os.Getenv("BATON_RUN_REAL_AGENT_SMOKE") != "1" {
		t.Skip("set BATON_RUN_REAL_AGENT_SMOKE=1 to run the installed Grok")
	}
	a := Adapter{BinaryPath: os.Getenv("BATON_GROK_BINARY")}
	probe, err := a.Probe(t.Context())
	if err != nil || !probe.Available {
		t.Fatalf("Grok probe: %v", err)
	}
	run, err := a.Start(t.Context(), agent.RunOptions{
		WorkDir: t.TempDir(), Prompt: "Reply with exactly the word baton. Do not use tools.",
		ThinkingLevel: "high", Timeout: 45 * time.Second,
		CustomArgs: []string{"--max-turns", "1", "--disable-web-search", "--no-subagents"},
	})
	if err != nil {
		t.Fatal(err)
	}
	result, _, usage := collect(t, run)
	for _, row := range usage {
		t.Logf("Grok %s: %s/%s input=%d output=%d cached_read=%d cached_write=%d total=%d reported_cost=%v",
			probe.Version, row.Provider, row.Model, row.InputTokens, row.OutputTokens,
			row.CacheReadTokens, row.CacheWriteTokens, row.TotalTokens, costValue(row.CostUSD))
	}
	if result.Outcome == "failed" {
		t.Fatal(result.FailureMessage)
	}
	if result.Outcome != "completed" || strings.TrimSpace(result.FinalText) != "baton" || result.SessionID == "" || len(usage) == 0 {
		t.Fatalf("expected completed reply, resume ID, and usage. Outcome=%s, resume ID present=%t, usage rows=%d",
			result.Outcome, result.SessionID != "", len(usage))
	}
}

func costValue(cost *float64) any {
	if cost == nil {
		return "not provided"
	}
	return *cost
}
