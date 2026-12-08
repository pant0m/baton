package service_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"baton/server/internal/service"
	"baton/server/internal/testutil"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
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
		Name: new("Runner"), RuntimeID: new(pgconv.UUID(runtime.ID)),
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
	t.Parallel()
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
	var storedHash string
	digest := sha256.Sum256([]byte(bundle.RunToken))
	if err := f.pool.QueryRow(ctx, "SELECT token_hash FROM run_tokens WHERE workspace_id=$1 AND run_id=$2", f.ws, id).Scan(&storedHash); err != nil ||
		storedHash != hex.EncodeToString(digest[:]) {
		t.Fatalf("token hash was not persisted: %v", err)
	}
	token, err := f.runs.AuthenticateRunToken(ctx, bundle.RunToken)
	if err != nil || token != (service.RunTokenIdentity{
		RunID: id, AgentID: f.agent, IssueID: issue.ID, WorkspaceID: f.ws, Scope: "issue",
		TriggerUserID: f.owner, TriggerUserRole: service.RoleOwner,
		OriginUserID: f.owner, OriginUserRole: service.RoleOwner,
	}) {
		t.Fatalf("token identity = %+v, %v", token, err)
	}
	req := protocol.StartRunRequest{RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation}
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
	heartbeat, err := f.runs.HeartbeatRun(ctx, f.ws, f.owner, id, protocol.RunHeartbeatRequest{RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation})
	if err != nil || heartbeat.Status != "running" || !heartbeat.LeaseUntil.Equal(now.Add(3*time.Minute)) {
		t.Fatalf("heartbeat = %+v, %v", heartbeat, err)
	}
	now = bundle.RunTokenExpiresAt
	if _, err := f.runs.AuthenticateRunToken(ctx, bundle.RunToken); err != nil {
		t.Fatalf("heartbeat-extended token at original expiry = %v", err)
	}
	now = now.Add(time.Minute)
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
	var revoked bool
	if err := f.pool.QueryRow(ctx, "SELECT revoked_at IS NOT NULL FROM run_tokens WHERE workspace_id=$1 AND run_id=$2", f.ws, id).Scan(&revoked); err != nil || !revoked {
		t.Fatalf("token was not marked revoked: %v", err)
	}
	heartbeat, err = f.runs.HeartbeatRun(ctx, f.ws, f.owner, id, protocol.RunHeartbeatRequest{RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation})
	if err != nil || !heartbeat.CancelRequested || heartbeat.Status != "cancelled" {
		t.Fatalf("cancelled heartbeat = %+v, %v", heartbeat, err)
	}
}

func TestArchiveWinsAgainstClaim(t *testing.T) {
	t.Parallel()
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

func TestClaimReadsCoherentExecutionSnapshot(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	projects := service.NewProjectService(f.pool, f.q, statusClock, nil)
	project, err := projects.Create(ctx, f.ws, f.owner, service.ProjectInput{Name: new("Before project")})
	if err != nil {
		t.Fatal(err)
	}
	resource, err := projects.AddResource(ctx, f.ws, project.ID, f.owner, service.AddProjectResourceInput{
		Kind: "repository", Label: "Before resource", Ref: service.ResourceRefInput{URL: new("https://example.test/org/repo.git")},
	})
	if err != nil {
		t.Fatal(err)
	}
	issue, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
		Title: new("Before issue"), ProjectID: new(pgconv.UUID(project.ID)),
	})
	if err != nil {
		t.Fatal(err)
	}
	id := f.seedRun(t, issue.ID)
	tx, err := f.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(t.Context())
	if _, err := tx.Exec(ctx, "LOCK TABLE project_resources IN ACCESS EXCLUSIVE MODE"); err != nil {
		t.Fatal(err)
	}
	var pid int
	if err := tx.QueryRow(ctx, "SELECT pg_backend_pid()").Scan(&pid); err != nil {
		t.Fatal(err)
	}
	result := f.claimAsync(ctx)
	f.waitRunLock(t, ctx, pid, 1)
	// The bundle already read the issue and project when it blocked on resources.
	// Later reads of agent and resources must still see the same snapshot.
	for _, edit := range []struct {
		sql string
		id  uuid.UUID
	}{
		{"UPDATE issues SET title='After issue' WHERE workspace_id=$1 AND id=$2", issue.ID},
		{`UPDATE agents SET env_vars='{"TEST_SECRET":"after"}' WHERE workspace_id=$1 AND id=$2`, f.agent},
		{"UPDATE project_resources SET label='After resource' WHERE workspace_id=$1 AND id=$2", resource.ID},
	} {
		if _, err := tx.Exec(ctx, edit.sql, f.ws, edit.id); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	got := <-result
	bundle := got.bundle
	if got.err != nil || bundle == nil || bundle.Run.ID != id || bundle.Issue.Title != "Before issue" ||
		bundle.Project == nil || bundle.Project.Name != "Before project" || len(bundle.Project.Resources) != 1 ||
		bundle.Project.Resources[0].Label != "Before resource" || bundle.Agent.EnvVars["TEST_SECRET"] != "secret-value" {
		t.Fatalf("claim did not preserve one execution snapshot: %v", got.err)
	}
}

func TestClaimSkipsLockedHigherPriorityRun(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	f.runs.TokenTTL = 25 * time.Hour
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	urgent, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Urgent"), Priority: new("urgent")})
	if err != nil {
		t.Fatal(err)
	}
	first := f.seedRun(t, urgent.ID)
	second := f.seedRun(t, f.createRunIssue(t, "todo").ID)
	tx, _ := f.lockRunTestRow(t, ctx, "SELECT pg_backend_pid() FROM runs WHERE workspace_id=$1 AND id=$2 FOR UPDATE", first)
	defer tx.Rollback(t.Context())
	bundle, err := f.runs.Claim(ctx, f.ws, f.owner, f.claim)
	if err != nil || bundle == nil || bundle.Run.ID != second {
		t.Fatalf("claim after skipped lock: bundle present=%t, err=%v", bundle != nil, err)
	}
	if !bundle.RunTokenExpiresAt.Equal(statusClock().Add(24 * time.Hour)) {
		t.Fatal("run token TTL exceeded the 24-hour maximum")
	}
}

func TestClaimBundleBudgetRequeuesAndRevokes(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := t.Context()
	issue, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
		Title: new("Run issue"), Description: new("Quotes, newline and HTML: \"\n<&>"),
	})
	if err != nil {
		t.Fatal(err)
	}
	first := f.seedRun(t, issue.ID)
	baseline, err := json.Marshal(f.mustClaim(t, first))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, first, f.finishRequest("cancelled", "")); err != nil {
		t.Fatal(err)
	}

	id := f.seedRun(t, issue.ID)
	f.runs.MaxClaimBundleBytes = len(baseline) - 1
	bundle, err := f.runs.Claim(ctx, f.ws, f.owner, f.claim)
	if bundle != nil || err == nil || !strings.Contains(err.Error(), "claim bundle exceeds") {
		t.Fatalf("oversize claim returned bundle=%t, err=%v", bundle != nil, err)
	}
	row, err := f.runs.Get(ctx, f.ws, id)
	if err != nil || row.Status != "queued" || row.ClaimedAt.Valid || row.Generation != 0 ||
		row.StartedAt.Valid || row.LastHeartbeatAt.Valid {
		t.Fatalf("oversize claim was not cleared: %+v, %v", row, err)
	}
	var revoked bool
	err = f.pool.QueryRow(ctx, "SELECT revoked_at IS NOT NULL FROM run_tokens WHERE workspace_id=$1 AND run_id=$2", f.ws, id).Scan(&revoked)
	if err != nil || !revoked {
		t.Fatalf("oversize claim token was not revoked: %v", err)
	}

	f.runs.MaxClaimBundleBytes = len(baseline) + 1
	bundle = f.mustClaim(t, id)
	encoded, err := json.Marshal(bundle)
	if err != nil || len(encoded) != f.runs.MaxClaimBundleBytes-1 {
		t.Fatalf("accepted bundle is %d bytes, want %d: %v", len(encoded), f.runs.MaxClaimBundleBytes-1, err)
	}
	var decoded protocol.RunExecutionBundle
	if err := json.Unmarshal(encoded, &decoded); err != nil || decoded.Run.ID != id {
		t.Fatalf("decode accepted bundle: %v", err)
	}
	row, err = f.runs.Get(ctx, f.ws, id)
	if err != nil || row.Status != "claimed" {
		t.Fatalf("accepted bundle claim state: %s, %v", row.Status, err)
	}
	if _, err := f.runs.AuthenticateRunToken(ctx, decoded.RunToken); err != nil {
		t.Fatalf("accepted bundle token rejected: %v", err)
	}
}

func TestClaimBundleCancellationRequeuesAndRevokes(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx, stop := context.WithTimeout(t.Context(), 5*time.Second)
	defer stop()
	projects := service.NewProjectService(f.pool, f.q, statusClock, nil)
	project, err := projects.Create(ctx, f.ws, f.owner, service.ProjectInput{Name: new("Blocked project")})
	if err != nil {
		t.Fatal(err)
	}
	issue, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
		Title: new("Run issue"), ProjectID: new(pgconv.UUID(project.ID)),
	})
	if err != nil {
		t.Fatal(err)
	}
	id := f.seedRun(t, issue.ID)
	tx, err := f.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(t.Context())
	if _, err := tx.Exec(ctx, "LOCK TABLE project_resources IN ACCESS EXCLUSIVE MODE"); err != nil {
		t.Fatal(err)
	}
	var pid int
	if err := tx.QueryRow(ctx, "SELECT pg_backend_pid()").Scan(&pid); err != nil {
		t.Fatal(err)
	}
	claimCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	result := f.claimAsync(claimCtx)
	f.waitRunLock(t, ctx, pid, 1)

	// Only the digest is stored. Substitute a known digest to exercise the auth
	// path with the exact token row that phase one committed.
	oldToken := "bat_run_0123456789abcdef0123456789abcdef01234567"
	digest := sha256.Sum256([]byte(oldToken))
	tag, err := f.pool.Exec(ctx, "UPDATE run_tokens SET token_hash=$3 WHERE workspace_id=$1 AND run_id=$2", f.ws, id, hex.EncodeToString(digest[:]))
	if err != nil || tag.RowsAffected() != 1 {
		t.Fatalf("phase one token missing: %v", err)
	}
	if _, err := f.runs.AuthenticateRunToken(ctx, oldToken); err != nil {
		t.Fatalf("phase one token inactive before cancellation: %v", err)
	}
	cancel()
	if got := <-result; got.bundle != nil || !errors.Is(got.err, context.Canceled) {
		t.Fatalf("cancelled bundle read: %v", got.err)
	}
	row, err := f.runs.Get(ctx, f.ws, id)
	if err != nil || row.Status != "queued" || row.ClaimedAt.Valid || row.StartedAt.Valid ||
		row.LastHeartbeatAt.Valid || row.Generation != 0 {
		t.Fatalf("claim was not cleared: %+v, %v", row, err)
	}
	var revoked bool
	if err := f.pool.QueryRow(ctx, "SELECT revoked_at IS NOT NULL FROM run_tokens WHERE workspace_id=$1 AND run_id=$2", f.ws, id).Scan(&revoked); err != nil || !revoked {
		t.Fatalf("first token was not revoked: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	bundle, err := f.runs.Claim(ctx, f.ws, f.owner, f.claim)
	if err != nil || bundle == nil || bundle.Run.ID != id {
		t.Fatalf("reclaim: %v", err)
	}
	var active int
	if err := f.pool.QueryRow(ctx, "SELECT count(*) FROM run_tokens WHERE workspace_id=$1 AND run_id=$2 AND revoked_at IS NULL", f.ws, id).Scan(&active); err != nil || active != 1 {
		t.Fatalf("active token count = %d, %v", active, err)
	}
	if _, err := f.runs.AuthenticateRunToken(ctx, bundle.RunToken); err != nil {
		t.Fatalf("new token rejected: %v", err)
	}
	if _, err := f.runs.AuthenticateRunToken(ctx, oldToken); !errors.Is(err, service.ErrInvalidRunToken) {
		t.Fatalf("old token accepted after reclaim: %v", err)
	}
}

type runClaimObserver func(service.Event)

func (observe runClaimObserver) Publish(event service.Event) { observe(event) }

func TestClaimCompensationLeavesReplacedGenerationForRecovery(t *testing.T) {
	t.Parallel()
	for _, ordering := range []string{"compensation first", "recovery first"} {
		t.Run(ordering, func(t *testing.T) {
			f := newRunFixture(t)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			issue := f.createRunIssue(t, "in_progress")
			id := f.seedRun(t, issue.ID)
			// The last attempt must fail and roll the issue back.
			if _, err := f.pool.Exec(ctx, "UPDATE runs SET attempt=2 WHERE workspace_id=$1 AND id=$2", f.ws, id); err != nil {
				t.Fatal(err)
			}
			claimed := make(chan struct{})
			resume := make(chan struct{})
			f.runs.SetPublisher(runClaimObserver(func(event service.Event) {
				if row, ok := event.Value.(service.RunChanged); ok && row.ID == id && row.Status == "claimed" {
					close(claimed)
					select {
					case <-resume:
					case <-ctx.Done():
					}
				}
			}))
			result := f.claimAsync(ctx)
			select {
			case <-claimed:
			case <-ctx.Done():
				t.Fatal("phase one did not commit the claim")
			}
			in := runtimeInput()
			in.ExpectedGeneration = &f.claim.Generation
			runtimes := service.NewRuntimeService(f.pool, f.q, statusClock)
			if _, err := runtimes.Register(ctx, f.ws, f.owner, in); err != nil {
				t.Fatal(err)
			}
			recoverRun := func() {
				t.Helper()
				out, err := f.runs.RecoverOrphanRun(ctx, f.ws, id, f.claim.Generation, 3*time.Minute)
				if err != nil || out.Status != "failed" || out.RetryRunID != nil {
					t.Fatalf("recovery = %+v, %v", out, err)
				}
			}
			if ordering == "recovery first" {
				recoverRun()
			}
			close(resume)
			got := <-result
			if ordering == "compensation first" {
				if got.bundle != nil || !errors.Is(got.err, service.ErrStaleGeneration) {
					t.Fatalf("claim result = %+v", got)
				}
				row, err := f.runs.Get(ctx, f.ws, id)
				if err != nil || row.Status != "claimed" || row.Generation != f.claim.Generation {
					t.Fatalf("claim before recovery = %+v, %v", row, err)
				}
				recoverRun()
			} else if got.bundle != nil || got.err != nil {
				t.Fatalf("recovered claim result = %+v", got)
			}
			row, err := f.runs.Get(ctx, f.ws, id)
			if err != nil || row.Status != "failed" || row.FailureMessage != "run failed (runtime generation replaced)" {
				t.Fatalf("recovered run = %+v, %v", row, err)
			}
			current, err := f.q.GetIssue(ctx, db.GetIssueParams{WorkspaceID: f.ws, ID: issue.ID})
			if err != nil || current.StatusKey != "todo" {
				t.Fatalf("restored issue status = %q, %v", current.StatusKey, err)
			}
			var revoked bool
			if err := f.pool.QueryRow(ctx, "SELECT revoked_at IS NOT NULL FROM run_tokens WHERE workspace_id=$1 AND run_id=$2", f.ws, id).Scan(&revoked); err != nil || !revoked {
				t.Fatalf("token revoked = %t, %v", revoked, err)
			}
		})
	}
}

func TestClaimedIssueRunDeclaresTaskBranchModel(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	run := f.seedRun(t, f.createRunIssue(t, "todo").ID)
	if got := f.mustClaim(t, run).BranchModel; got != "task" {
		t.Fatalf("branch model = %q", got)
	}
}

func TestClaimedChatRunDeclaresNoBranchModel(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	chats, chat := newRunChat(t, f)
	sent, err := chats.SendMessage(t.Context(), f.ws, f.owner, chat.ID, service.SendChatMessageInput{Body: "Question", ClientOpID: "first"})
	if err != nil {
		t.Fatal(err)
	}
	if got := f.mustClaim(t, sent.Run.ID).BranchModel; got != "" {
		t.Fatalf("branch model = %q", got)
	}
}
func TestClaimFinishedIssueRelationships(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	issue := f.createRunIssue(t, "todo")
	child := f.createRunIssue(t, "done")
	open := f.createRunIssue(t, "todo")
	for _, id := range []uuid.UUID{child.ID, open.ID} {
		if _, err := f.pool.Exec(t.Context(), "UPDATE issues SET parent_id=$1 WHERE workspace_id=$2 AND id=$3", issue.ID, f.ws, id); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.pool.Exec(t.Context(), "UPDATE issues SET assignee_type='agent', assignee_id=$1 WHERE workspace_id=$2 AND id=$3", f.agent, f.ws, issue.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(t.Context(), "INSERT INTO issue_dependencies(workspace_id,issue_id,blocker_id,created_by_type,created_by_id,created_at) VALUES($1,$2,$3,'member',$4,now())", f.ws, issue.ID, child.ID, f.owner); err != nil {
		t.Fatal(err)
	}
	r := f.mustClaim(t, f.seedRun(t, issue.ID)).TaskRelationships
	if r == nil || !r.Responsible || r.SquadAssigned || r.Parent != nil || len(r.FinishedChildren) != 1 || r.FinishedChildren[0].ID != child.ID || len(r.FinishedPrerequisites) != 1 || r.FinishedPrerequisites[0] != r.FinishedChildren[0] {
		t.Fatalf("relationships = %+v", r)
	}
}
func TestClaimFiltersParentAndUsesAssignedSquadLeader(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := t.Context()
	projects := service.NewProjectService(f.pool, f.q, statusClock, nil)
	p, err := projects.Create(ctx, f.ws, f.owner, service.ProjectInput{Name: new("Project")})
	if err != nil {
		t.Fatal(err)
	}
	other, err := projects.Create(ctx, f.ws, f.owner, service.ProjectInput{Name: new("Other")})
	if err != nil {
		t.Fatal(err)
	}
	leader, err := f.agents.Create(ctx, f.ws, f.owner, service.AgentInput{Name: new("Leader"), RuntimeID: new(pgconv.UUID(f.claim.RuntimeID))})
	if err != nil {
		t.Fatal(err)
	}
	squad, err := service.NewSquadService(f.pool, f.q, statusClock).Create(ctx, f.ws, f.owner, service.SquadInput{Name: new("Squad"), LeaderAgentID: &leader.ID, Members: &[]service.SquadMemberInput{{MemberType: "agent", MemberID: f.agent}, {MemberType: "agent", MemberID: leader.ID}}})
	if err != nil {
		t.Fatal(err)
	}
	parent := f.createRunIssue(t, "backlog")
	child := f.createRunIssue(t, "backlog")
	if _, err := f.pool.Exec(ctx, "UPDATE issues SET parent_id=$1, project_id=$2, assignee_type='squad', assignee_id=$3 WHERE workspace_id=$4 AND id=$5", parent.ID, p.ID, squad.ID, f.ws, child.ID); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, kind               string
		project, assignee, agent uuid.UUID
		parent, responsible      bool
	}{
		{"same-project squad parent", "squad", p.ID, squad.ID, leader.ID, true, true},
		{"member run", "agent", p.ID, f.agent, f.agent, true, false},
		{"different projects", "agent", other.ID, f.agent, leader.ID, false, true},
		{"human parent", "member", p.ID, f.owner, f.agent, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := f.pool.Exec(ctx, "UPDATE issues SET project_id=$1,assignee_type=$2,assignee_id=$3 WHERE workspace_id=$4 AND id=$5", tc.project, tc.kind, tc.assignee, f.ws, parent.ID); err != nil {
				t.Fatal(err)
			}
			id := f.seedRun(t, child.ID)
			if _, err := f.pool.Exec(ctx, "UPDATE runs SET agent_id=$1,squad_id=$2 WHERE workspace_id=$3 AND id=$4", tc.agent, squad.ID, f.ws, id); err != nil {
				t.Fatal(err)
			}
			r := f.mustClaim(t, id).TaskRelationships
			if !r.SquadAssigned || r.Responsible != tc.responsible || (r.Parent != nil) != tc.parent || (r.Parent != nil && r.Parent.Identifier != parent.Identifier) {
				t.Fatalf("relationships: %+v", r)
			}
			if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, id, f.finishRequest("completed", "")); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestRemoveMemberEndsDelegatedRun(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := t.Context()
	member := createWorkspaceUser(t, f.q, "trigger@example.test")
	testutil.AddWorkspaceMember(t, f.pool, f.ws, member, service.RoleMember)
	issue := f.createRunIssue(t, "todo")
	run := f.seedRun(t, issue.ID)
	if _, err := f.pool.Exec(ctx, "UPDATE runs SET triggered_by_id=$1 WHERE id=$2", member, run); err != nil {
		t.Fatal(err)
	}
	bundle := f.claimCollaborationRun(t)
	if err := service.NewWorkspaceService(f.pool, f.q, statusClock).RemoveMember(ctx, f.ws, f.owner, member); err != nil {
		t.Fatal(err)
	}
	row, err := f.q.GetRunInternal(ctx, db.GetRunInternalParams{WorkspaceID: f.ws, ID: run})
	if err != nil {
		t.Fatal(err)
	}
	if row.Status != "cancelled" || row.FailureMessage != "trigger_member_removed" {
		t.Errorf("after member removal: status=%s reason=%q", row.Status, row.FailureMessage)
	}
	if _, err = f.runs.AuthenticateRunToken(ctx, bundle.RunToken); !errors.Is(err, service.ErrInvalidRunToken) {
		t.Error("removed member still resolves as a run principal")
	}
}
