package handler_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"baton/server/internal/testutil"
)

type usageResponse struct {
	Range  string `json:"range"`
	Scope  string `json:"scope"`
	Totals struct {
		RunCount         int64    `json:"run_count"`
		DurationMS       int64    `json:"duration_ms"`
		TotalTokens      int64    `json:"total_tokens"`
		CostUSD          *float64 `json:"cost_usd"`
		CostReportedRows int64    `json:"cost_reported_rows"`
		CostTotalRows    int64    `json:"cost_total_rows"`
	} `json:"totals"`
	Daily []struct {
		Date             string   `json:"date"`
		RunCount         int64    `json:"run_count"`
		DurationMS       int64    `json:"duration_ms"`
		InputTokens      int64    `json:"input_tokens"`
		OutputTokens     int64    `json:"output_tokens"`
		CacheReadTokens  int64    `json:"cache_read_tokens"`
		CacheWriteTokens int64    `json:"cache_write_tokens"`
		TotalTokens      int64    `json:"total_tokens"`
		CostUSD          *float64 `json:"cost_usd"`
	} `json:"daily"`
	ByModel []map[string]json.RawMessage `json:"by_model"`
	ByAgent []map[string]json.RawMessage `json:"by_agent"`
}

func usageRequest(t *testing.T, f projectFixture, query string) (*http.Response, string) {
	t.Helper()
	return workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodGet, "/api/usage/summary"+query, "")
}

func readUsage(t *testing.T, f projectFixture, query string) (usageResponse, string) {
	t.Helper()
	resp, body := usageRequest(t, f, query)
	var out usageResponse
	if resp.StatusCode != http.StatusOK || json.Unmarshal([]byte(body), &out) != nil {
		t.Fatalf("GET usage%s = %d %s", query, resp.StatusCode, body)
	}
	return out, body
}

func ownerID(t *testing.T, f projectFixture) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := f.server.Pool.QueryRow(t.Context(), "SELECT user_id FROM members WHERE workspace_id = $1 AND role = 'owner'", f.ws).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestUsageSummaryEndpointShapesAndPrivacy(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	bob, bobID := f.member(t, f.ws, "usage-bob@x.com", "member")
	alice := ownerID(t, f)
	pool := f.server.Pool

	// An empty workspace still serializes every list as [] and unknown cost as null.
	_, body := readUsage(t, f, "?range=all")
	for _, want := range []string{`"daily":[]`, `"by_model":[]`, `"by_agent":[]`, `"cost_usd":null`, `"range":"all"`, `"scope":"issue"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("empty usage missing %s: %s", want, body)
		}
	}

	now := f.server.Clock.Now()
	agent := testutil.InsertAgent(t, pool, f.ws, alice, uuid.Nil, "Usage agent", false)
	cost := func(v float64) *float64 { return &v }
	issueStart := now.Add(-3 * time.Second)
	issueFinish := now
	issueRun := testutil.InsertRun(t, pool, testutil.SeedRun{WorkspaceID: f.ws, AgentID: agent, CreatedAt: now, StartedAt: &issueStart, FinishedAt: &issueFinish})
	testutil.InsertRunUsage(t, pool, f.ws, issueRun, testutil.SeedUsage{Provider: "openai", Model: "gpt-5", InputTokens: 25, OutputTokens: 10, CacheReadTokens: 4, CacheWriteTokens: 1, Total: 40, CostUSD: cost(0.25)})
	testutil.InsertRun(t, pool, testutil.SeedRun{WorkspaceID: f.ws, AgentID: agent, Status: "running", CreatedAt: now})
	aliceChat := testutil.InsertChat(t, pool, f.ws, alice, agent)
	aliceRun := testutil.InsertRun(t, pool, testutil.SeedRun{WorkspaceID: f.ws, AgentID: agent, ChatID: aliceChat, CreatedAt: now})
	testutil.InsertRunUsage(t, pool, f.ws, aliceRun, testutil.SeedUsage{Provider: "openai", Model: "gpt-5", Total: 9081726})
	bobChat := testutil.InsertChat(t, pool, f.ws, bobID, agent)
	bobRun := testutil.InsertRun(t, pool, testutil.SeedRun{WorkspaceID: f.ws, AgentID: agent, ChatID: bobChat, CreatedAt: now})
	testutil.InsertRunUsage(t, pool, f.ws, bobRun, testutil.SeedUsage{Provider: "openai", Model: "gpt-5", Total: 8172635, CostUSD: cost(3)})

	for _, client := range []projectFixture{f, bob} {
		got, body := readUsage(t, client, "")
		if got.Range != "30d" || got.Scope != "issue" || got.Totals.RunCount != 2 || got.Totals.DurationMS != 3000 || got.Totals.TotalTokens != 40 ||
			got.Totals.CostUSD == nil || *got.Totals.CostUSD != 0.25 || len(got.Daily) != 30 || len(got.ByModel) != 1 || len(got.ByAgent) != 1 {
			t.Fatalf("issue usage = %s", body)
		}
		today := now.UTC().Format(time.DateOnly)
		if last := got.Daily[29]; last.Date != today || last.RunCount != 2 || last.DurationMS != 3000 ||
			last.InputTokens != 25 || last.OutputTokens != 10 || last.CacheReadTokens != 4 || last.CacheWriteTokens != 1 || last.TotalTokens != 40 {
			t.Fatalf("today bucket = %+v, want %s", last, today)
		}
		if strings.Contains(body, "9081726") || strings.Contains(body, "8172635") {
			t.Fatalf("issue scope leaked chat usage: %s", body)
		}
		week, _ := readUsage(t, client, "?range=7d")
		if len(week.Daily) != 7 || week.Daily[6].Date != today {
			t.Fatalf("7d daily = %+v", week.Daily)
		}
	}
	for _, tc := range []struct {
		client       projectFixture
		tokens       int64
		leak         string
		costReported bool
	}{
		{f, 9081726, "8172635", false}, {bob, 8172635, "9081726", true},
	} {
		got, body := readUsage(t, tc.client, "?scope=my_chats&range=all")
		if got.Scope != "my_chats" || got.Totals.RunCount != 1 || got.Totals.TotalTokens != tc.tokens ||
			(got.Totals.CostUSD != nil) != tc.costReported || len(got.Daily) != 1 || strings.Contains(body, tc.leak) {
			t.Fatalf("my_chats = %s", body)
		}
		assertWorkflowKeys(t, got.ByModel[0], "provider", "model", "run_count", "duration_ms", "input_tokens", "output_tokens",
			"cache_read_tokens", "cache_write_tokens", "total_tokens", "cost_usd", "cost_reported_rows", "cost_total_rows")
		assertWorkflowKeys(t, got.ByAgent[0], "agent_id", "run_count", "completed_runs", "failed_runs", "duration_ms",
			"total_tokens", "cost_usd", "cost_reported_rows", "cost_total_rows", "cost_missing_runs")
	}

	for _, tc := range []struct{ query, field string }{
		{"?range=1y", "range"}, {"?range=ALL", "range"}, {"?scope=chats", "scope"}, {"?scope=all&range=7d", "scope"},
	} {
		resp, body := usageRequest(t, f, tc.query)
		assertStatusError(t, resp, body, http.StatusBadRequest, "validation", tc.field)
	}
}
