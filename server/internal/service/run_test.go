package service_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"baton/server/internal/service"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/protocol"
)

type runFixture struct {
	workflowFixture
	q      *db.Queries
	runs   *service.RunService
	agents *service.AgentService
	issues *service.IssueService
	actor  service.Actor
	agent  uuid.UUID
	claim  protocol.ClaimRequest
}

func newRunFixture(t *testing.T) runFixture {
	t.Helper()
	f := newWorkflowFixture(t)
	ctx := t.Context()
	q := db.New(f.pool)
	runtimes, err := service.NewRuntimeService(f.pool, q, statusClock).Register(ctx, f.ws, f.owner, runtimeInput())
	if err != nil {
		t.Fatal(err)
	}
	runtime := runtimes.Runtimes[0]
	agents := service.NewAgentService(f.pool, q, statusClock)
	agent, err := agents.Create(ctx, f.ws, f.owner, service.AgentInput{
		Name: new("Runner"), RuntimeID: &pgtype.UUID{Bytes: runtime.ID, Valid: true},
		EnvVars: map[string]*string{"TEST_SECRET": new("secret-value")}, CustomArgs: []string{"--test"},
	})
	if err != nil {
		t.Fatal(err)
	}
	return runFixture{
		workflowFixture: f, q: q, runs: service.NewRunService(f.pool, q, statusClock), agents: agents,
		issues: service.NewIssueService(f.pool, q, statusClock, f.statuses, nil),
		actor:  service.Actor{Type: "member", ID: f.owner}, agent: agent.ID,
		claim: protocol.ClaimRequest{RuntimeID: runtime.ID, Generation: runtime.Generation},
	}
}

func (f runFixture) createRunIssue(t *testing.T, status string) service.Issue {
	t.Helper()
	issue, err := f.issues.Create(t.Context(), f.ws, f.actor, service.IssueInput{Title: new("Run issue"), StatusKey: &status})
	if err != nil {
		t.Fatal(err)
	}
	return issue
}

func (f runFixture) seedRun(t *testing.T, issueID uuid.UUID) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	err := f.pool.QueryRow(t.Context(), `
		INSERT INTO runs (workspace_id, issue_id, agent_id, trigger_kind, triggered_by_type, triggered_by_id, status, created_at, updated_at)
		VALUES ($1, $2, $3, 'assign', 'member', $4, 'queued', $5, $5) RETURNING id`,
		f.ws, issueID, f.agent, f.owner, statusClock()).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func (f runFixture) lockRunTestRow(t *testing.T, ctx context.Context, query string, id uuid.UUID) (pgx.Tx, int) {
	t.Helper()
	tx, err := f.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback(context.Background()) })
	var pid int
	if err := tx.QueryRow(ctx, query, f.ws, id).Scan(&pid); err != nil {
		t.Fatal(err)
	}
	return tx, pid
}

func (f runFixture) waitRunLock(t *testing.T, ctx context.Context, pid int, count int) {
	t.Helper()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		var waiting int
		err := f.pool.QueryRow(ctx, `
			WITH RECURSIVE waiters(pid) AS (
				SELECT $1::int UNION
				SELECT a.pid FROM pg_stat_activity a JOIN waiters w ON w.pid = ANY(pg_blocking_pids(a.pid))
				WHERE a.datname = current_database()
			)
			SELECT count(*) - 1 FROM waiters`, pid).Scan(&waiting)
		if err != nil {
			t.Fatalf("waiting for %d blocked transactions: %v", count, err)
		}
		if waiting >= count {
			return
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
			t.Fatalf("only %d of %d transactions waited: %v", waiting, count, ctx.Err())
		}
	}
}

type claimResult struct {
	bundle *protocol.RunExecutionBundle
	err    error
}

func (f runFixture) claimAsync(ctx context.Context) <-chan claimResult {
	done := make(chan claimResult, 1)
	go func() {
		bundle, err := f.runs.Claim(ctx, f.ws, f.owner, f.claim)
		done <- claimResult{bundle, err}
	}()
	return done
}

func TestCompetingRunClaimsAndTokenLifecycle(t *testing.T) {
	f := newRunFixture(t)
	now := statusClock()
	f.runs = service.NewRunService(f.pool, f.q, func() time.Time { return now })
	issue := f.createRunIssue(t, "todo")
	id := f.seedRun(t, issue.ID)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	tx, pid := f.lockRunTestRow(t, ctx, "SELECT pg_backend_pid() FROM runtimes WHERE workspace_id=$1 AND id=$2 FOR UPDATE", f.claim.RuntimeID)
	first, second := f.claimAsync(ctx), f.claimAsync(ctx)
	f.waitRunLock(t, ctx, pid, 2)
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	a, b := <-first, <-second
	if a.bundle == nil {
		a, b = b, a
	}
	bundle := a.bundle
	if a.err != nil || b.err != nil || bundle == nil || b.bundle != nil {
		t.Fatalf("claim results = %v, %v, bundle present = %v, %v", a.err, b.err, bundle != nil, b.bundle != nil)
	}
	if bundle.Run.ID != id || bundle.Issue.Identifier != issue.Identifier || bundle.Agent.EnvVars["TEST_SECRET"] != "secret-value" ||
		!bundle.RunTokenExpiresAt.Equal(now.Add(4*time.Hour)) {
		t.Fatal("unexpected claim bundle")
	}
	token, err := f.runs.AuthenticateRunToken(ctx, bundle.RunToken)
	if err != nil || token != (service.RunTokenIdentity{RunID: id, AgentID: f.agent, IssueID: issue.ID, WorkspaceID: f.ws}) {
		t.Fatalf("token identity = %+v, %v", token, err)
	}
	req := protocol.StartRunRequest(f.claim)
	stale := req
	stale.Generation++
	if _, err := f.runs.StartRun(ctx, f.ws, f.owner, id, stale); !errors.Is(err, service.ErrStaleGeneration) {
		t.Fatalf("stale start = %v", err)
	}
	start, err := f.runs.StartRun(ctx, f.ws, f.owner, id, req)
	if err != nil || start.Status != "running" {
		t.Fatalf("start run = %+v, %v", start, err)
	}
	now = now.Add(time.Minute)
	again, err := f.runs.StartRun(ctx, f.ws, f.owner, id, req)
	if err != nil || again != start {
		t.Fatalf("duplicate start = %+v, %v", again, err)
	}
	heartbeat, err := f.runs.HeartbeatRun(ctx, f.ws, f.owner, id, protocol.RunHeartbeatRequest(f.claim))
	if err != nil || heartbeat.Status != "running" || !heartbeat.LeaseUntil.Equal(now.Add(3*time.Minute)) {
		t.Fatalf("heartbeat = %+v, %v", heartbeat, err)
	}
	now = bundle.RunTokenExpiresAt
	if _, err := f.runs.AuthenticateRunToken(ctx, bundle.RunToken); !errors.Is(err, service.ErrInvalidRunToken) {
		t.Fatalf("expired token = %v", err)
	}
	now = now.Add(-time.Hour)
	for range 2 {
		if row, err := f.runs.CancelRun(ctx, f.ws, id); err != nil || row.Status != "cancelled" {
			t.Fatalf("cancel = %s, %v", row.Status, err)
		}
	}
	if _, err := f.runs.AuthenticateRunToken(ctx, bundle.RunToken); !errors.Is(err, service.ErrInvalidRunToken) {
		t.Fatalf("revoked token = %v", err)
	}
	heartbeat, err = f.runs.HeartbeatRun(ctx, f.ws, f.owner, id, protocol.RunHeartbeatRequest(f.claim))
	if err != nil || !heartbeat.CancelRequested || heartbeat.Status != "cancelled" {
		t.Fatalf("cancelled heartbeat = %+v, %v", heartbeat, err)
	}
}

func TestArchiveWinsAgainstClaim(t *testing.T) {
	f := newRunFixture(t)
	f.seedRun(t, f.createRunIssue(t, "todo").ID)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	release := make(chan struct{})
	locked := make(chan int, 1)
	f.agents.OnAgentArchived = []service.AgentArchivedHook{func(ctx context.Context, tx pgx.Tx, _ db.Agent) error {
		var pid int
		if err := tx.QueryRow(ctx, "SELECT pg_backend_pid()").Scan(&pid); err != nil {
			return err
		}
		locked <- pid
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}}
	archived := make(chan error, 1)
	go func() { _, err := f.agents.Archive(ctx, f.ws, f.agent); archived <- err }()
	var pid int
	select {
	case pid = <-locked:
	case err := <-archived:
		t.Fatalf("archive ended before lock barrier: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	done := f.claimAsync(ctx)
	f.waitRunLock(t, ctx, pid, 1)
	close(release)
	if err := <-archived; err != nil {
		t.Fatal(err)
	}
	if got := <-done; got.err != nil || got.bundle != nil {
		t.Fatalf("claim after archive: bundle present = %v, err = %v", got.bundle != nil, got.err)
	}
}
