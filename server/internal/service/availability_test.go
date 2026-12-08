package service_test

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"baton/server/internal/service"
	"baton/server/internal/testutil"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/protocol"
)

func TestAgentWorkloadIncludesOnlyCallersChats(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	other := uuid.New()
	issue := f.createRunIssue(t, "todo")
	base := statusClock()
	idleAgent, err := f.agents.Create(t.Context(), f.ws, f.owner, service.AgentInput{Name: new("Idle Agent")})
	if err != nil {
		t.Fatal(err)
	}
	sharedChat := testutil.InsertChat(t, f.pool, f.ws, other, f.agent)
	if _, err := f.pool.Exec(t.Context(), "UPDATE chats SET visibility = 'workspace' WHERE id = $1", sharedChat); err != nil {
		t.Fatal(err)
	}
	ownerPrivateTime := base.Add(2 * time.Minute)
	otherPrivateTime := base.Add(5 * time.Minute)
	sharedTime := base.Add(1 * time.Minute)
	issueCompletedTime := base.Add(30 * time.Second)
	for _, seed := range []testutil.SeedRun{
		{IssueID: issue.ID, Status: "queued", CreatedAt: base},
		{IssueID: issue.ID, Status: "completed", CreatedAt: issueCompletedTime},
		{ChatID: testutil.InsertChat(t, f.pool, f.ws, f.owner, f.agent), Status: "claimed", CreatedAt: ownerPrivateTime},
		{ChatID: testutil.InsertChat(t, f.pool, f.ws, other, f.agent), Status: "running", CreatedAt: otherPrivateTime},
		{ChatID: testutil.InsertChat(t, f.pool, f.ws, other, f.agent), Status: "queued", CreatedAt: base.Add(3 * time.Minute)},
		{ChatID: sharedChat, Status: "completed", CreatedAt: sharedTime},
	} {
		seed.WorkspaceID, seed.AgentID = f.ws, f.agent
		testutil.InsertRun(t, f.pool, seed)
	}
	for _, tc := range []struct {
		caller          uuid.UUID
		queued, running int64
		runCount        int64
		lastActive      time.Time
	}{
		{f.owner, 1, 1, 4, ownerPrivateTime},
		{other, 2, 1, 5, otherPrivateTime},
		{uuid.Nil, 1, 0, 2, issueCompletedTime},
	} {
		rows, err := f.agents.Workload(t.Context(), f.ws, tc.caller)
		if err != nil {
			t.Fatalf("workload for %s = %+v, %v", tc.caller, rows, err)
		}
		var found, idle *db.ListAgentWorkloadRow
		for i := range rows {
			if rows[i].AgentID == f.agent {
				found = &rows[i]
			}
			if rows[i].AgentID == idleAgent.ID {
				idle = &rows[i]
			}
		}
		if found == nil || !found.Online || found.Queued != tc.queued || found.Running != tc.running ||
			found.RunCount != tc.runCount || !found.LastActiveAt.Valid || !found.LastActiveAt.Time.Equal(tc.lastActive) {
			t.Fatalf("workload for %s = %+v, want agent %s online queued=%d running=%d run_count=%d last_active_at=%s",
				tc.caller, found, f.agent, tc.queued, tc.running, tc.runCount, tc.lastActive)
		}
		if idle == nil || idle.RunCount != 0 || idle.LastActiveAt.Valid {
			t.Fatalf("idle agent workload for %s = %+v, want run_count=0 last_active_at=NULL", tc.caller, idle)
		}
	}
}

func TestRunWaitReasonsAndDirectoryFence(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := t.Context()
	issue := f.createRunIssue(t, "todo")
	blocker := f.createRunIssue(t, "todo")
	active := testutil.InsertRun(t, f.pool, testutil.SeedRun{
		WorkspaceID: f.ws, IssueID: blocker.ID, AgentID: f.agent, RuntimeID: f.claim.RuntimeID, Status: "running", CreatedAt: statusClock(),
	})
	id := f.seedRun(t, issue.ID)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := f.pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	want := func(reason, ref string) {
		t.Helper()
		rows, err := f.runs.WaitReasons(ctx, f.ws, []uuid.UUID{id})
		row := rows[id]
		if err != nil || row.Reason != reason || row.IssueIdentifier != ref {
			t.Fatalf("wait = %+v, %v, want %q %q", row, err, reason, ref)
		}
	}
	want("", "")
	exec("UPDATE runtimes SET last_heartbeat_at = $2 WHERE id = $1", f.claim.RuntimeID, statusClock().Add(-time.Minute-time.Second))
	want("runtime_offline", "")
	exec("UPDATE runtimes SET last_heartbeat_at = $2, max_concurrency = 1 WHERE id = $1", f.claim.RuntimeID, statusClock())
	want("runtime_at_capacity", "")
	exec("UPDATE agents SET max_concurrency = 1 WHERE id = $1", f.agent)
	want("agent_at_capacity", "")
	exec("UPDATE issues SET dependency_start_held = true WHERE id = $1", issue.ID)
	want("prerequisites", "")
	exec("UPDATE issues SET dependency_start_held = false WHERE id = $1", issue.ID)
	exec("UPDATE runs SET status = 'claimed', runtime_id = $2, generation = $3 WHERE id = $1", id, f.claim.RuntimeID, f.claim.Generation)
	report := protocol.DirectoryWaitRequest{RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation, Waiting: true, BlockerRunID: active}
	if err := f.runs.ReportDirectoryWait(ctx, f.ws, f.owner, id, report); err != nil {
		t.Fatal(err)
	}
	want("working_directory", blocker.Identifier)
	report.Waiting, report.BlockerRunID = false, uuid.Nil
	if err := f.runs.ReportDirectoryWait(ctx, f.ws, f.owner, id, report); err != nil {
		t.Fatal(err)
	}
	want("", "")
	private := testutil.InsertChat(t, f.pool, f.ws, uuid.New(), f.agent)
	report.Waiting, report.BlockerRunID = true, testutil.InsertRun(t, f.pool, testutil.SeedRun{
		WorkspaceID: f.ws, ChatID: private, AgentID: f.agent, RuntimeID: f.claim.RuntimeID, Status: "running", CreatedAt: statusClock(),
	})
	if err := f.runs.ReportDirectoryWait(ctx, f.ws, f.owner, id, report); err != nil {
		t.Fatal(err)
	}
	want("working_directory", "")
	registration := runtimeInput()
	registration.ExpectedGeneration = &f.claim.Generation
	registration.BootID = uuid.New()
	registered, err := service.NewRuntimeService(f.pool, f.q, statusClock).Register(ctx, f.ws, f.owner, registration)
	if err != nil {
		t.Fatal(err)
	}
	want("", "")
	assertCleared := func() {
		t.Helper()
		var stored pgtype.UUID
		if err := f.pool.QueryRow(ctx, "SELECT directory_wait_blocker_id FROM runs WHERE id = $1", id).Scan(&stored); err != nil || stored.Valid {
			t.Fatalf("run retained directory wait: %+v, %v", stored, err)
		}
	}
	assertCleared()
	if err := f.runs.ReportDirectoryWait(ctx, f.ws, f.owner, id, report); err != service.ErrStaleGeneration {
		t.Fatalf("stale report = %v", err)
	}
	report.Generation = registered.Runtimes[0].Generation
	exec("UPDATE runs SET generation = $2 WHERE id = $1", id, report.Generation)
	if err := f.runs.ReportDirectoryWait(ctx, f.ws, f.owner, id, report); err != nil {
		t.Fatal(err)
	}
	if _, err := f.runs.CancelRun(ctx, f.ws, id); err != nil {
		t.Fatal(err)
	}
	want("", "")
	assertCleared()
}

func TestIssueUsageIncludesRetriesAndSquadMembers(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	issue := f.createRunIssue(t, "todo")
	otherIssue := f.createRunIssue(t, "todo")
	otherAgent, squad := uuid.New(), uuid.New()
	seed := func(issueID, agentID, chatID uuid.UUID) uuid.UUID {
		return testutil.InsertRun(t, f.pool, testutil.SeedRun{
			WorkspaceID: f.ws, IssueID: issueID, AgentID: agentID, ChatID: chatID, CreatedAt: statusClock(),
		})
	}
	original, retry, delegate := seed(issue.ID, f.agent, uuid.Nil), seed(issue.ID, f.agent, uuid.Nil), seed(issue.ID, otherAgent, uuid.Nil)
	unknown := seed(otherIssue.ID, f.agent, uuid.Nil)
	chat := seed(uuid.Nil, f.agent, testutil.InsertChat(t, f.pool, f.ws, f.owner, f.agent))
	if _, err := f.pool.Exec(t.Context(), "UPDATE runs SET squad_id = $1 WHERE id = ANY($2::uuid[])", squad, []uuid.UUID{original, retry, delegate}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(t.Context(), "UPDATE runs SET trigger_kind = 'retry', attempt = 2, retry_of_run_id = $1 WHERE id = $2", original, retry); err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct {
		id    uuid.UUID
		model string
		total int64
		cost  *float64
	}{{original, "a", 10, usageCost(0)}, {original, "b", 5, usageCost(0.25)}, {retry, "a", 20, nil},
		{unknown, "a", 1000, nil}, {chat, "a", 400, usageCost(10)}} {
		testutil.InsertRunUsage(t, f.pool, f.ws, row.id, testutil.SeedUsage{
			Provider: "test", Model: row.model, InputTokens: row.total, OutputTokens: 1, CacheReadTokens: 2, CacheWriteTokens: 3,
			Total: row.total + 6, CostUSD: row.cost,
		})
	}
	s := service.NewUsageService(f.pool, f.q, statusClock)
	got, err := s.IssueSummary(t.Context(), f.ws, issue.Identifier)
	if err != nil || got.Totals.RunCount != 3 || got.Totals.RetryCount != 1 || got.Totals.TotalTokens != 53 ||
		got.Totals.InputTokens != 35 || got.Totals.OutputTokens != 3 || got.Totals.CacheReadTokens != 6 ||
		got.Totals.CacheWriteTokens != 9 || got.Totals.CostMissingRuns != 2 || len(got.ByAgent) != 2 ||
		got.ByAgent[0].AgentID != f.agent || got.ByAgent[0].CostMissingRuns != 1 {
		t.Fatalf("usage = %+v, %v", got, err)
	}
	assertUsageCost(t, "issue", got.Totals.CostUSD, usageCost(0.25))
	got, err = s.IssueSummary(t.Context(), f.ws, otherIssue.ID.String())
	if err != nil || got.Totals.CostUSD != nil || got.Totals.CostMissingRuns != 1 {
		t.Fatalf("unknown cost = %+v, %v", got, err)
	}
}
