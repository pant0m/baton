package service_test

import (
	"errors"
	"math"
	"testing"
	"time"

	"github.com/google/uuid"

	"baton/server/internal/service"
	"baton/server/internal/testutil"
	db "baton/server/pkg/db/generated"
)

func usageCost(v float64) *float64 { return &v }

func assertUsageCost(t *testing.T, label string, got *float64, want *float64) {
	t.Helper()
	switch {
	case want == nil && got != nil:
		t.Errorf("%s cost = %v, want null", label, *got)
	case want != nil && got == nil:
		t.Errorf("%s cost = null, want %v", label, *want)
	case want != nil && math.Abs(*got-*want) > 1e-9:
		t.Errorf("%s cost = %v, want %v", label, *got, *want)
	}
}

type usageFixture struct {
	usage              *service.UsageService
	ws                 uuid.UUID
	alice, bob         uuid.UUID
	agentA, agentB     uuid.UUID
	agentC             uuid.UUID
	today              time.Time
	edgeRun, oldRun    uuid.UUID
	aliceChat, bobChat uuid.UUID
}

func newUsageFixture(t *testing.T) usageFixture {
	t.Helper()
	pool := testutil.NewDB(t)
	q := db.New(pool)
	now := time.Date(2026, 11, 28, 15, 0, 0, 0, time.UTC)
	f := usageFixture{
		usage: service.NewUsageService(pool, q, func() time.Time { return now }),
		ws:    uuid.New(), alice: uuid.New(), bob: uuid.New(),
		agentA: uuid.MustParse("00000000-0000-0000-0000-00000000000a"),
		agentB: uuid.MustParse("00000000-0000-0000-0000-00000000000b"),
		agentC: uuid.MustParse("00000000-0000-0000-0000-00000000000c"),
		today:  time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC),
	}
	day := func(offset int, clock time.Duration) time.Time { return f.today.AddDate(0, 0, offset).Add(clock) }
	run := func(agent uuid.UUID, status string, at time.Time, dur time.Duration) uuid.UUID {
		seed := testutil.SeedRun{WorkspaceID: f.ws, AgentID: agent, Status: status, CreatedAt: at}
		if dur > 0 {
			started := at
			finished := at.Add(dur)
			seed.StartedAt = &started
			seed.FinishedAt = &finished
		}
		return testutil.InsertRun(t, pool, seed)
	}
	use := func(runID uuid.UUID, provider, model string, in, out, cr, cw int64, cost *float64) {
		testutil.InsertRunUsage(t, pool, f.ws, runID, testutil.SeedUsage{
			Provider: provider, Model: model, InputTokens: in, OutputTokens: out,
			CacheReadTokens: cr, CacheWriteTokens: cw, Total: in + out + cr + cw, CostUSD: cost,
		})
	}

	r1 := run(f.agentA, "completed", day(0, 10*time.Hour), 12500*time.Millisecond)
	use(r1, "openai", "gpt-5", 1000, 200, 500, 0, usageCost(0.01))
	use(r1, "anthropic", "claude", 100, 50, 0, 10, nil)
	r2 := run(f.agentA, "failed", day(-3, time.Hour), 5000*time.Millisecond)
	use(r2, "openai", "gpt-5", 2000, 300, 0, 0, usageCost(0.02))
	run(f.agentB, "cancelled", day(0, 0), 1500*time.Millisecond)  // no usage rows yet
	run(f.agentA, "queued", day(-6, 0), 0)                        // first instant of the 7d window
	f.edgeRun = run(f.agentB, "queued", day(-6, -time.Second), 0) // last instant before the 7d window
	r4 := run(f.agentB, "completed", day(-10, 0), 3000*time.Millisecond)
	use(r4, "openai", "gpt-5", 500, 0, 0, 0, nil)
	f.oldRun = run(f.agentC, "completed", day(-40, 0), 2000*time.Millisecond)
	use(f.oldRun, "openai", "gpt-5", 10, 0, 0, 0, usageCost(0.5))

	// Private chats: each must only be visible to its owner under my_chats.
	f.aliceChat = testutil.InsertChat(t, pool, f.ws, f.alice, f.agentA)
	f.bobChat = testutil.InsertChat(t, pool, f.ws, f.bob, f.agentA)
	aliceStart := day(0, time.Hour)
	aliceFinish := aliceStart.Add(4200 * time.Millisecond)
	aliceRun := testutil.InsertRun(t, pool, testutil.SeedRun{
		WorkspaceID: f.ws, AgentID: f.agentA, ChatID: f.aliceChat,
		CreatedAt: aliceStart, StartedAt: &aliceStart, FinishedAt: &aliceFinish,
	})
	use(aliceRun, "openai", "gpt-5", 999, 0, 0, 0, usageCost(1))
	bobRun := testutil.InsertRun(t, pool, testutil.SeedRun{WorkspaceID: f.ws, AgentID: f.agentB, ChatID: f.bobChat, CreatedAt: day(0, time.Hour)})
	use(bobRun, "openai", "gpt-5", 777777, 0, 0, 0, usageCost(5))

	// Another workspace's issue run must never leak in.
	other := testutil.InsertRun(t, pool, testutil.SeedRun{WorkspaceID: uuid.New(), AgentID: f.agentA, CreatedAt: day(0, 0)})
	testutil.InsertRunUsage(t, pool, f.ws, other, testutil.SeedUsage{Provider: "openai", Model: "gpt-5", Total: 123456, CostUSD: usageCost(9)})
	return f
}

func (f usageFixture) summary(t *testing.T, caller uuid.UUID, rangeKey, scope string) service.UsageSummary {
	t.Helper()
	out, err := f.usage.Summary(t.Context(), f.ws, caller, rangeKey, scope)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestUsageSummarySevenDayIssueScope(t *testing.T) {
	t.Parallel()
	f := newUsageFixture(t)
	got := f.summary(t, f.alice, "7d", "issue")
	if got.Range != "7d" || got.Scope != "issue" {
		t.Fatalf("range/scope = %q/%q", got.Range, got.Scope)
	}
	tot := got.Totals
	if tot.RunCount != 4 || tot.CompletedRuns != 1 || tot.FailedRuns != 1 || tot.CancelledRuns != 1 ||
		tot.DurationMS != 19000 ||
		tot.InputTokens != 3100 || tot.OutputTokens != 550 || tot.CacheReadTokens != 500 || tot.CacheWriteTokens != 10 ||
		tot.TotalTokens != 4160 || tot.CostReportedRows != 2 || tot.CostTotalRows != 3 {
		t.Fatalf("totals = %+v", tot)
	}
	assertUsageCost(t, "totals", tot.CostUSD, usageCost(0.03))

	if len(got.Daily) != 7 || got.Daily[0].Date != "2026-11-22" || got.Daily[6].Date != "2026-11-28" {
		t.Fatalf("daily = %+v", got.Daily)
	}
	for i, d := range got.Daily {
		want := f.today.AddDate(0, 0, i-6).Format("2006-01-02")
		if d.Date != want {
			t.Fatalf("daily[%d] = %s, want %s", i, d.Date, want)
		}
		switch d.Date {
		case "2026-11-28":
			if d.RunCount != 2 || d.DurationMS != 14000 ||
				d.InputTokens != 1100 || d.OutputTokens != 250 || d.CacheReadTokens != 500 || d.CacheWriteTokens != 10 ||
				d.TotalTokens != 1860 {
				t.Errorf("today = %+v", d)
			}
			assertUsageCost(t, d.Date, d.CostUSD, usageCost(0.01))
		case "2026-11-25":
			if d.RunCount != 1 || d.DurationMS != 5000 ||
				d.InputTokens != 2000 || d.OutputTokens != 300 || d.CacheReadTokens != 0 || d.CacheWriteTokens != 0 ||
				d.TotalTokens != 2300 {
				t.Errorf("day -3 = %+v", d)
			}
			assertUsageCost(t, d.Date, d.CostUSD, usageCost(0.02))
		case "2026-11-22":
			if d.RunCount != 1 || d.DurationMS != 0 ||
				d.InputTokens != 0 || d.OutputTokens != 0 || d.CacheReadTokens != 0 || d.CacheWriteTokens != 0 ||
				d.TotalTokens != 0 {
				t.Errorf("window start = %+v", d)
			}
			assertUsageCost(t, d.Date, d.CostUSD, nil)
		default:
			if d.RunCount != 0 || d.DurationMS != 0 ||
				d.InputTokens != 0 || d.OutputTokens != 0 || d.CacheReadTokens != 0 || d.CacheWriteTokens != 0 ||
				d.TotalTokens != 0 {
				t.Errorf("zero-filled day = %+v", d)
			}
			assertUsageCost(t, d.Date, d.CostUSD, nil)
		}
	}

	if len(got.ByModel) != 2 {
		t.Fatalf("by_model = %+v", got.ByModel)
	}
	m0, m1 := got.ByModel[0], got.ByModel[1]
	if m0.Provider != "openai" || m0.Model != "gpt-5" || m0.RunCount != 2 || m0.DurationMS != 17500 || m0.InputTokens != 3000 || m0.OutputTokens != 500 ||
		m0.CacheReadTokens != 500 || m0.TotalTokens != 4000 || m0.CostReportedRows != 2 || m0.CostTotalRows != 2 {
		t.Errorf("by_model[0] = %+v", m0)
	}
	assertUsageCost(t, "gpt-5", m0.CostUSD, usageCost(0.03))
	if m1.Provider != "anthropic" || m1.DurationMS != 12500 || m1.TotalTokens != 160 || m1.CacheWriteTokens != 10 || m1.CostReportedRows != 0 || m1.CostTotalRows != 1 {
		t.Errorf("by_model[1] = %+v", m1)
	}
	assertUsageCost(t, "claude", m1.CostUSD, nil)

	if len(got.ByAgent) != 2 {
		t.Fatalf("by_agent = %+v", got.ByAgent)
	}
	a, b := got.ByAgent[0], got.ByAgent[1]
	if a.AgentID != f.agentA || a.RunCount != 3 || a.CompletedRuns != 1 || a.FailedRuns != 1 || a.DurationMS != 17500 || a.TotalTokens != 4160 ||
		a.CostReportedRows != 2 || a.CostTotalRows != 3 || a.CostMissingRuns != 1 {
		t.Errorf("by_agent[0] = %+v", a)
	}
	assertUsageCost(t, "agent A", a.CostUSD, usageCost(0.03))
	// Agents with runs but no usage rows still appear, with zero tokens and unknown cost.
	if b.AgentID != f.agentB || b.RunCount != 1 || b.DurationMS != 1500 || b.TotalTokens != 0 || b.CostTotalRows != 0 || b.CostMissingRuns != 1 {
		t.Errorf("by_agent[1] = %+v", b)
	}
	assertUsageCost(t, "agent B", b.CostUSD, nil)
}

func TestUsageSummaryThirtyDayAndAllRanges(t *testing.T) {
	t.Parallel()
	f := newUsageFixture(t)
	for _, rangeKey := range []string{"", "30d"} {
		got := f.summary(t, f.alice, rangeKey, "")
		if got.Range != "30d" || got.Scope != "issue" || got.Totals.RunCount != 6 || got.Totals.DurationMS != 22000 || got.Totals.TotalTokens != 4660 ||
			got.Totals.CostTotalRows != 4 || got.Totals.CostReportedRows != 2 {
			t.Fatalf("30d totals = %+v (%s/%s)", got.Totals, got.Range, got.Scope)
		}
		if len(got.Daily) != 30 || got.Daily[0].Date != "2026-10-30" || got.Daily[29].Date != "2026-11-28" {
			t.Fatalf("30d daily has %d entries: first %+v", len(got.Daily), got.Daily[0])
		}
		if len(got.ByAgent) != 2 || got.ByAgent[1].AgentID != f.agentB || got.ByAgent[1].RunCount != 3 || got.ByAgent[1].DurationMS != 4500 || got.ByAgent[1].TotalTokens != 500 || got.ByAgent[1].CostMissingRuns != 3 {
			t.Fatalf("30d by_agent = %+v", got.ByAgent)
		}
		assertUsageCost(t, "30d agent B", got.ByAgent[1].CostUSD, nil)
	}

	all := f.summary(t, f.alice, "all", "issue")
	if all.Totals.RunCount != 7 || all.Totals.DurationMS != 24000 || all.Totals.TotalTokens != 4670 {
		t.Fatalf("all totals = %+v", all.Totals)
	}
	assertUsageCost(t, "all", all.Totals.CostUSD, usageCost(0.53))
	wantDays := []string{"2026-10-19", "2026-11-18", "2026-11-21", "2026-11-22", "2026-11-25", "2026-11-28"}
	if len(all.Daily) != len(wantDays) {
		t.Fatalf("all daily = %+v", all.Daily)
	}
	for i, d := range all.Daily {
		if d.Date != wantDays[i] || d.RunCount == 0 {
			t.Errorf("all daily[%d] = %+v, want %s", i, d, wantDays[i])
		}
	}
	if len(all.ByAgent) != 3 || all.ByAgent[2].AgentID != f.agentC || all.ByAgent[2].DurationMS != 2000 || all.ByAgent[2].TotalTokens != 10 || all.ByAgent[2].CostMissingRuns != 0 {
		t.Fatalf("all by_agent = %+v", all.ByAgent)
	}
}

func TestUsageSummaryChatScopeIsCallerOnly(t *testing.T) {
	t.Parallel()
	f := newUsageFixture(t)
	for _, tc := range []struct {
		caller     uuid.UUID
		agent      uuid.UUID
		tokens     int64
		durationMS int64
		cost       float64
	}{
		{f.alice, f.agentA, 999, 4200, 1}, {f.bob, f.agentB, 777777, 0, 5},
	} {
		got := f.summary(t, tc.caller, "30d", "my_chats")
		if got.Scope != "my_chats" || got.Totals.RunCount != 1 || got.Totals.DurationMS != tc.durationMS || got.Totals.TotalTokens != tc.tokens ||
			len(got.ByAgent) != 1 || got.ByAgent[0].AgentID != tc.agent || got.ByAgent[0].DurationMS != tc.durationMS || got.ByAgent[0].CostMissingRuns != 0 || len(got.ByModel) != 1 {
			t.Fatalf("my_chats for %s = %+v", tc.caller, got)
		}
		assertUsageCost(t, "my_chats", got.Totals.CostUSD, usageCost(tc.cost))
	}
	stranger := f.summary(t, uuid.New(), "all", "my_chats")
	if stranger.Totals.RunCount != 0 || stranger.Totals.DurationMS != 0 || stranger.Totals.TotalTokens != 0 || len(stranger.Daily) != 0 ||
		stranger.Daily == nil || stranger.ByModel == nil || len(stranger.ByModel) != 0 || stranger.ByAgent == nil || len(stranger.ByAgent) != 0 {
		t.Fatalf("stranger my_chats = %+v", stranger)
	}
	assertUsageCost(t, "stranger", stranger.Totals.CostUSD, nil)
	// Issue scope never counts private chat usage, for any caller.
	for _, caller := range []uuid.UUID{f.alice, f.bob} {
		issue := f.summary(t, caller, "all", "issue")
		if issue.Totals.RunCount != 7 || issue.Totals.DurationMS != 24000 || issue.Totals.TotalTokens != 4670 {
			t.Fatalf("issue scope totals for %s = %+v", caller, issue.Totals)
		}
	}
}

func TestUsageSummaryDurationNoDoubleCountAndEdgeCases(t *testing.T) {
	t.Parallel()
	pool := testutil.NewDB(t)
	q := db.New(pool)
	now := time.Date(2026, 11, 28, 15, 0, 0, 0, time.UTC)
	usage := service.NewUsageService(pool, q, func() time.Time { return now })
	ws, caller, agent := uuid.New(), uuid.New(), uuid.New()

	// Single run touching 3 distinct models must count its 10s duration only once in totals, daily, and by_agent.
	t0 := now.Add(-time.Hour)
	t1 := t0.Add(10 * time.Second)
	multiModelRun := testutil.InsertRun(t, pool, testutil.SeedRun{
		WorkspaceID: ws, AgentID: agent, Status: "completed",
		CreatedAt: t0, StartedAt: &t0, FinishedAt: &t1,
	})
	testutil.InsertRunUsage(t, pool, ws, multiModelRun, testutil.SeedUsage{Provider: "openai", Model: "gpt-5", InputTokens: 100, OutputTokens: 20, CacheReadTokens: 30, CacheWriteTokens: 5, Total: 155, CostUSD: usageCost(0.05)})
	testutil.InsertRunUsage(t, pool, ws, multiModelRun, testutil.SeedUsage{Provider: "anthropic", Model: "claude-sonnet", InputTokens: 200, OutputTokens: 40, CacheReadTokens: 60, CacheWriteTokens: 10, Total: 310, CostUSD: nil})
	testutil.InsertRunUsage(t, pool, ws, multiModelRun, testutil.SeedUsage{Provider: "google", Model: "gemini", InputTokens: 50, OutputTokens: 10, CacheReadTokens: 0, CacheWriteTokens: 0, Total: 60, CostUSD: nil})

	// Still-running run (started_at set, finished_at NULL) contributes 0 duration and +1 cost_missing_runs.
	testutil.InsertRun(t, pool, testutil.SeedRun{
		WorkspaceID: ws, AgentID: agent, Status: "running",
		CreatedAt: now, StartedAt: &now, FinishedAt: nil,
	})

	// Run with clock skew (finished_at < started_at) must clamp to 0 rather than subtracting duration.
	skewStart := now
	skewEnd := now.Add(-5 * time.Second)
	skewRun := testutil.InsertRun(t, pool, testutil.SeedRun{
		WorkspaceID: ws, AgentID: agent, Status: "completed",
		CreatedAt: now, StartedAt: &skewStart, FinishedAt: &skewEnd,
	})
	testutil.InsertRunUsage(t, pool, ws, skewRun, testutil.SeedUsage{Provider: "openai", Model: "gpt-5-mini", InputTokens: 10, OutputTokens: 5, Total: 15, CostUSD: nil})

	got, err := usage.Summary(t.Context(), ws, caller, "all", "issue")
	if err != nil {
		t.Fatal(err)
	}
	if got.Totals.RunCount != 3 || got.Totals.DurationMS != 10000 ||
		got.Totals.InputTokens != 360 || got.Totals.OutputTokens != 75 ||
		got.Totals.CacheReadTokens != 90 || got.Totals.CacheWriteTokens != 15 ||
		got.Totals.TotalTokens != 540 {
		t.Fatalf("totals = %+v", got.Totals)
	}
	if len(got.Daily) != 1 {
		t.Fatalf("daily = %+v", got.Daily)
	}
	d := got.Daily[0]
	if d.RunCount != 3 || d.DurationMS != 10000 ||
		d.InputTokens != 360 || d.OutputTokens != 75 ||
		d.CacheReadTokens != 90 || d.CacheWriteTokens != 15 ||
		d.TotalTokens != 540 {
		t.Fatalf("daily[0] = %+v", d)
	}
	if len(got.ByAgent) != 1 {
		t.Fatalf("by_agent = %+v", got.ByAgent)
	}
	ag := got.ByAgent[0]
	if ag.RunCount != 3 || ag.DurationMS != 10000 || ag.CostMissingRuns != 2 || ag.CostReportedRows != 1 || ag.CostTotalRows != 4 {
		t.Fatalf("by_agent[0] = %+v", ag)
	}
	if len(got.ByModel) != 4 {
		t.Fatalf("by_model len = %d, want 4: %+v", len(got.ByModel), got.ByModel)
	}
	for _, m := range got.ByModel {
		wantDur := int64(10000)
		if m.Model == "gpt-5-mini" {
			wantDur = 0
		}
		if m.DurationMS != wantDur {
			t.Errorf("model %s/%s duration_ms = %d, want %d", m.Provider, m.Model, m.DurationMS, wantDur)
		}
	}
}

func TestUsageSummaryRejectsUnknownParameters(t *testing.T) {
	t.Parallel()
	f := newUsageFixture(t)
	for _, tc := range []struct{ rangeKey, scope, field string }{
		{"1y", "issue", "range"}, {"7D", "", "range"}, {"30d", "chats", "scope"}, {"", "all", "scope"},
	} {
		_, err := f.usage.Summary(t.Context(), f.ws, f.alice, tc.rangeKey, tc.scope)
		var validation service.ErrValidation
		if !errors.As(err, &validation) || validation.Field != tc.field {
			t.Errorf("Summary(%q, %q) = %v, want validation on %s", tc.rangeKey, tc.scope, err, tc.field)
		}
	}
}
