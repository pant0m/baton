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

type budgetResponse struct {
	Configured   bool       `json:"configured"`
	Period       string     `json:"period"`
	TokenLimit   *int64     `json:"token_limit"`
	CostUSDLimit *float64   `json:"cost_usd_limit"`
	UpdatedAt    *time.Time `json:"updated_at"`
	Current      struct {
		Scope            string   `json:"scope"`
		TotalTokens      int64    `json:"total_tokens"`
		CostUSD          *float64 `json:"cost_usd"`
		CostReportedRows int64    `json:"cost_reported_rows"`
		CostTotalRows    int64    `json:"cost_total_rows"`
	} `json:"current"`
}

func budgetRequest(t *testing.T, f projectFixture, method, input string) (*http.Response, string) {
	t.Helper()
	return workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, method, "/api/usage/budget", input)
}

func readBudget(t *testing.T, f projectFixture, method, input string) (budgetResponse, string) {
	t.Helper()
	resp, body := budgetRequest(t, f, method, input)
	var out budgetResponse
	if resp.StatusCode != http.StatusOK || json.Unmarshal([]byte(body), &out) != nil {
		t.Fatalf("%s usage budget = %d %s", method, resp.StatusCode, body)
	}
	return out, body
}

func TestUsageBudgetEndpoint(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	admin, _ := f.member(t, f.ws, "budget-admin@x.com", "admin")
	member, memberID := f.member(t, f.ws, "budget-member@x.com", "member")
	owner := ownerID(t, f)
	pool := f.server.Pool

	// An unconfigured workspace reports the default 30d period with no limits.
	got, body := readBudget(t, member, http.MethodGet, "")
	for _, want := range []string{`"configured":false`, `"period":"30d"`, `"token_limit":null`, `"cost_usd_limit":null`, `"updated_at":null`, `"cost_usd":null`, `"scope":"issue"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("empty budget missing %s: %s", want, body)
		}
	}
	if got.Current.TotalTokens != 0 || got.Current.CostTotalRows != 0 {
		t.Fatalf("empty budget current = %+v", got.Current)
	}

	now := f.server.Clock.Now()
	agent := testutil.InsertAgent(t, pool, f.ws, owner, uuid.Nil, "Budget agent", false)
	cost := func(v float64) *float64 { return &v }
	recent := testutil.InsertRun(t, pool, testutil.SeedRun{WorkspaceID: f.ws, AgentID: agent, CreatedAt: now})
	testutil.InsertRunUsage(t, pool, f.ws, recent, testutil.SeedUsage{Provider: "openai", Model: "gpt-5", Total: 40, CostUSD: cost(0.25)})
	older := testutil.InsertRun(t, pool, testutil.SeedRun{WorkspaceID: f.ws, AgentID: agent, CreatedAt: now.AddDate(0, 0, -10)})
	testutil.InsertRunUsage(t, pool, f.ws, older, testutil.SeedUsage{Provider: "openai", Model: "gpt-5", Total: 100})
	ancient := testutil.InsertRun(t, pool, testutil.SeedRun{WorkspaceID: f.ws, AgentID: agent, CreatedAt: now.AddDate(0, 0, -40)})
	testutil.InsertRunUsage(t, pool, f.ws, ancient, testutil.SeedUsage{Provider: "openai", Model: "gpt-5", Total: 5000, CostUSD: cost(50)})
	// Private chat runs, including one by the caller, must never count toward the workspace budget.
	for _, chatOwner := range []uuid.UUID{owner, memberID} {
		chat := testutil.InsertChat(t, pool, f.ws, chatOwner, agent)
		run := testutil.InsertRun(t, pool, testutil.SeedRun{WorkspaceID: f.ws, AgentID: agent, ChatID: chat, CreatedAt: now})
		testutil.InsertRunUsage(t, pool, f.ws, run, testutil.SeedUsage{Provider: "openai", Model: "gpt-5", Total: 9081726, CostUSD: cost(31337.5)})
	}
	assertIssueOnly := func(t *testing.T, got budgetResponse, body string, tokens int64, costUSD float64, rows int64) {
		t.Helper()
		if got.Current.Scope != "issue" || got.Current.TotalTokens != tokens || got.Current.CostUSD == nil ||
			*got.Current.CostUSD != costUSD || got.Current.CostReportedRows != 1 || got.Current.CostTotalRows != rows {
			t.Fatalf("current = %+v, want %d tokens / $%v: %s", got.Current, tokens, costUSD, body)
		}
		if strings.Contains(body, "9081726") || strings.Contains(body, "31337") || strings.Contains(body, "62675") {
			t.Fatalf("budget leaked private chat usage: %s", body)
		}
	}
	for _, client := range []projectFixture{f, member} {
		got, body := readBudget(t, client, http.MethodGet, "")
		if got.Configured || got.Period != "30d" {
			t.Fatalf("default budget = %s", body)
		}
		assertIssueOnly(t, got, body, 140, 0.25, 2)
	}

	resp, body := budgetRequest(t, member, http.MethodPut, `{"period":"7d","token_limit":1000}`)
	assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")

	got, body = readBudget(t, admin, http.MethodPut, `{"period":"7d","token_limit":1000}`)
	if !got.Configured || got.Period != "7d" || got.TokenLimit == nil || *got.TokenLimit != 1000 || got.CostUSDLimit != nil ||
		got.UpdatedAt == nil || !got.UpdatedAt.Equal(now) {
		t.Fatalf("saved 7d budget = %s", body)
	}
	assertIssueOnly(t, got, body, 40, 0.25, 1)
	got, body = readBudget(t, member, http.MethodGet, "")
	if !got.Configured || got.Period != "7d" || got.TokenLimit == nil || *got.TokenLimit != 1000 {
		t.Fatalf("member sees budget = %s", body)
	}
	assertIssueOnly(t, got, body, 40, 0.25, 1)

	got, body = readBudget(t, f, http.MethodPut, `{"period":"30d","cost_usd_limit":12.5}`)
	if !got.Configured || got.Period != "30d" || got.TokenLimit != nil || got.CostUSDLimit == nil || *got.CostUSDLimit != 12.5 {
		t.Fatalf("saved 30d budget = %s", body)
	}
	assertIssueOnly(t, got, body, 140, 0.25, 2)

	got, body = readBudget(t, f, http.MethodPut, `{"period":"7d","token_limit":null,"cost_usd_limit":null}`)
	if got.Configured || got.Period != "7d" || got.TokenLimit != nil || got.CostUSDLimit != nil || got.UpdatedAt == nil {
		t.Fatalf("cleared budget = %s", body)
	}
	if got, body = readBudget(t, member, http.MethodGet, ""); got.Configured || got.Period != "7d" {
		t.Fatalf("cleared budget read = %s", body)
	}

	// Another workspace's budget is independent.
	other := f
	other.ws = f.otherWorkspace(t)
	if got, body := readBudget(t, other, http.MethodGet, ""); got.Configured || got.Period != "30d" || got.Current.TotalTokens != 0 {
		t.Fatalf("other workspace budget = %s", body)
	}

	for _, tc := range []struct{ input, field string }{
		{`{"period":"1y"}`, "period"},
		{`{"period":"all","token_limit":5}`, "period"},
		{`{"token_limit":5}`, "period"},
		{`{"period":"30d","token_limit":0}`, "token_limit"},
		{`{"period":"30d","token_limit":-3}`, "token_limit"},
		{`{"period":"30d","token_limit":1000000000001}`, "token_limit"},
		{`{"period":"30d","token_limit":1e20}`, "token_limit"},
		{`{"period":"30d","token_limit":1.5}`, "token_limit"},
		{`{"period":"30d","cost_usd_limit":0}`, "cost_usd_limit"},
		{`{"period":"30d","cost_usd_limit":-0.01}`, "cost_usd_limit"},
		{`{"period":"30d","cost_usd_limit":1000000.01}`, "cost_usd_limit"},
		{`{"period":"30d","cost_usd_limit":"NaN"}`, "cost_usd_limit"},
		{`{"period":"30d","cost_usd_limit":1e400}`, "cost_usd_limit"},
		{`not json`, ""},
	} {
		resp, body := budgetRequest(t, f, http.MethodPut, tc.input)
		assertStatusError(t, resp, body, http.StatusBadRequest, "validation", tc.field)
	}
	if got, body := readBudget(t, f, http.MethodGet, ""); got.Configured || got.Period != "7d" {
		t.Fatalf("rejected updates changed the budget: %s", body)
	}

	// Boundaries are inclusive.
	got, body = readBudget(t, f, http.MethodPut, `{"period":"30d","token_limit":1000000000000,"cost_usd_limit":1000000}`)
	if got.TokenLimit == nil || *got.TokenLimit != 1_000_000_000_000 || got.CostUSDLimit == nil || *got.CostUSDLimit != 1_000_000 {
		t.Fatalf("boundary budget = %s", body)
	}
}
