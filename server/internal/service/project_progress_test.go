package service_test

import (
	"testing"
	"time"

	"baton/server/internal/service"
	"baton/server/internal/testutil"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

func TestProjectProgressTrendAndForecast(t *testing.T) {
	t.Parallel()
	// Start on Monday 2026-06-01 UTC and advance across multiple weeks.
	clock := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
	nowFn := func() time.Time { return clock }

	pool := testutil.NewDB(t)
	q := db.New(pool)
	owner := createWorkspaceUser(t, q, "progress-owner@example.com")
	ws, err := service.NewWorkspaceService(pool, q, nowFn).Create(t.Context(), owner, service.CreateWorkspaceInput{
		Name: "Progress WS",
		Slug: "progress-ws",
	})
	if err != nil {
		t.Fatal(err)
	}
	statuses := service.NewStatusService(pool, q, nowFn, service.StatusUsage{})
	projects := service.NewProjectService(pool, q, nowFn, nil)
	issues := service.NewIssueService(pool, q, nowFn, statuses, nil)

	ctx := service.WithViewer(t.Context(), owner, service.RoleOwner)
	ctx = service.WithMemberActor(ctx, owner)
	actor := service.Actor{Type: service.ActorMember, ID: owner}

	proj, err := projects.Create(ctx, ws.ID, owner, service.ProjectInput{Name: new("Progress Trend")})
	if err != nil {
		t.Fatal(err)
	}
	projUUID := pgconv.UUID(proj.ID)

	createIssue := func(title string) string {
		t.Helper()
		issue, err := issues.Create(ctx, ws.ID, actor, service.IssueInput{
			Title:     new(title),
			ProjectID: &projUUID,
		})
		if err != nil {
			t.Fatalf("create issue %q: %v", title, err)
		}
		return issue.ID.String()
	}
	moveIssue := func(ref, status string) {
		t.Helper()
		if _, err := issues.Move(ctx, ws.ID, ref, service.IssueMoveInput{StatusKey: status}); err != nil {
			t.Fatalf("move issue %s to %s: %v", ref, status, err)
		}
	}

	i1 := createIssue("Issue 1")
	i2 := createIssue("Issue 2")
	i3 := createIssue("Issue 3")
	i4 := createIssue("Issue 4")

	// Still on day 0: completing 1 issue immediately should NOT produce a forecast (not enough history).
	moveIssue(i1, "done")
	trend, err := projects.Progress(ctx, ws.ID, proj.ID)
	if err != nil {
		t.Fatalf("progress on day 0: %v", err)
	}
	if len(trend.Points) != 26 {
		t.Fatalf("len(points) = %d, want 26", len(trend.Points))
	}
	last := trend.Points[25]
	if last.WeekStart != "2026-06-01" || last.Scope != 4 || last.Completed != 1 {
		t.Fatalf("day 0 current week = %+v, want week=2026-06-01 scope=4 completed=1", last)
	}
	if trend.ForecastCompletionDate != nil || trend.WeeklyCompletionRate != nil {
		t.Fatalf("expected nil forecast on day 0, got date=%v rate=%v", trend.ForecastCompletionDate, trend.WeeklyCompletionRate)
	}

	// Advance 1 week (2026-06-08): cancel i4, add i5, complete i2.
	clock = time.Date(2026, 6, 8, 12, 0, 0, 0, time.UTC)
	moveIssue(i4, "cancelled")
	i5 := createIssue("Issue 5")
	moveIssue(i2, "done")

	// Advance another week (2026-06-15): add i6, leave i3, i5, i6 open.
	clock = time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	i6 := createIssue("Issue 6")

	trend, err = projects.Progress(ctx, ws.ID, proj.ID)
	if err != nil {
		t.Fatalf("progress on week 3: %v", err)
	}
	if len(trend.Points) != 26 {
		t.Fatalf("len(points) = %d, want 26", len(trend.Points))
	}
	// Week 23 = 2026-06-01 (end of week: 4 issues, 1 done, none cancelled yet)
	w1 := trend.Points[23]
	if w1.WeekStart != "2026-06-01" || w1.Scope != 4 || w1.Completed != 1 {
		t.Fatalf("week 2026-06-01 = %+v, want scope=4 completed=1", w1)
	}
	// Week 24 = 2026-06-08 (end of week: i4 cancelled, i5 added -> scope=4, completed=2)
	w2 := trend.Points[24]
	if w2.WeekStart != "2026-06-08" || w2.Scope != 4 || w2.Completed != 2 {
		t.Fatalf("week 2026-06-08 = %+v, want scope=4 completed=2", w2)
	}
	// Week 25 = 2026-06-15 (current: i6 added -> scope=5, completed=2)
	w3 := trend.Points[25]
	if w3.WeekStart != "2026-06-15" || w3.Scope != 5 || w3.Completed != 2 {
		t.Fatalf("week 2026-06-15 = %+v, want scope=5 completed=2", w3)
	}
	// 14 days elapsed since 2026-06-01, 2 completions total -> 1.0/week, 3 remaining -> 21 days -> 2026-07-06.
	if trend.ForecastCompletionDate == nil || *trend.ForecastCompletionDate != "2026-07-06" {
		t.Fatalf("forecast_completion_date = %v, want 2026-07-06", trend.ForecastCompletionDate)
	}
	if trend.WeeklyCompletionRate == nil || *trend.WeeklyCompletionRate != 1 {
		t.Fatalf("weekly_completion_rate = %v, want 1", trend.WeeklyCompletionRate)
	}

	// Advance 5 weeks with zero completions in trailing 28 days -> forecast becomes nil.
	clock = time.Date(2026, 7, 20, 12, 0, 0, 0, time.UTC)
	trendStalled, err := projects.Progress(ctx, ws.ID, proj.ID)
	if err != nil {
		t.Fatalf("progress when stalled: %v", err)
	}
	if trendStalled.ForecastCompletionDate != nil || trendStalled.WeeklyCompletionRate != nil {
		t.Fatalf("expected nil forecast when trailing 28 days had 0 completions, got %v / %v",
			trendStalled.ForecastCompletionDate, trendStalled.WeeklyCompletionRate)
	}

	// Completing all remaining issues also yields nil forecast.
	moveIssue(i3, "done")
	moveIssue(i5, "done")
	moveIssue(i6, "done")
	trendDone, err := projects.Progress(ctx, ws.ID, proj.ID)
	if err != nil {
		t.Fatal(err)
	}
	if trendDone.ForecastCompletionDate != nil {
		t.Fatalf("completed project forecast = %v, want nil", *trendDone.ForecastCompletionDate)
	}
	if lastDone := trendDone.Points[25]; lastDone.Scope != 5 || lastDone.Completed != 5 {
		t.Fatalf("completed project current point = %+v, want scope=5 completed=5", lastDone)
	}
}
