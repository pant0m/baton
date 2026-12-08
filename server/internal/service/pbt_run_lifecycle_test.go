package service_test

import (
	"testing"

	"github.com/google/uuid"
	"pgregory.net/rapid"

	"baton/server/internal/service"
	"baton/server/pkg/protocol"
)

// TestPBTRunLifecycleStateMachine verifies RunService state transition invariants:
//   - Valid transitions follow queued -> claimed -> running -> completed|failed|cancelled.
//   - Terminal states are absorbing (no subsequent StartRun or FinishRun succeeds).
//   - Stale runtime generation cannot start or finish a run.
//   - Run tokens are immediately revoked once a run reaches any terminal state.
//   - At most one active (queued/claimed/running) run exists per (agent, issue).
func TestPBTRunLifecycleStateMachine(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithViewer(service.WithMemberActor(t.Context(), f.owner), f.owner, service.RoleOwner)

	type trackedRun struct {
		id         uuid.UUID
		status     string // queued, claimed, running, completed, failed, cancelled
		token      string
		generation int64
	}

	rapid.Check(t, func(rt *rapid.T) {
		issue := f.createRunIssue(t, "todo")
		var active *trackedRun
		var terminals []*trackedRun
		defer func() {
			// Always drain any leftover active run even when a trial aborts or shrinks.
			if active != nil {
				if active.status == "queued" {
					if bundle, err := f.runs.Claim(ctx, f.ws, f.owner, f.claim); err == nil && bundle != nil {
						active.token = bundle.RunToken
						active.generation = f.claim.Generation
					}
				}
				_, _ = f.runs.FinishRun(ctx, f.ws, f.owner, active.id, protocol.FinishRunRequest{
					RuntimeID:  f.claim.RuntimeID,
					Generation: active.generation,
					Outcome:    "cancelled",
				})
			}
		}()

		steps := rapid.IntRange(4, 10).Draw(rt, "steps")
		for range steps {
			op := rapid.IntRange(0, 6).Draw(rt, "op")
			switch op {
			case 0: // Enqueue run (if none active)
				if active != nil {
					continue
				}
				runID := f.seedRun(t, issue.ID)
				active = &trackedRun{id: runID, status: "queued"}
			case 1: // Claim queued run
				if active == nil || active.status != "queued" {
					continue
				}
				bundle := f.mustClaim(t, active.id)
				active.status = "claimed"
				active.token = bundle.RunToken
				active.generation = f.claim.Generation
				if _, err := f.runs.AuthenticateRunToken(ctx, active.token); err != nil {
					rt.Fatalf("AuthenticateRunToken on claimed run failed: %v", err)
				}
			case 2: // Start claimed run (or reject stale generation)
				if active == nil || active.status != "claimed" {
					continue
				}
				if rapid.Bool().Draw(rt, "staleGenStart") {
					_, err := f.runs.StartRun(ctx, f.ws, f.owner, active.id, protocol.StartRunRequest{
						RuntimeID:  f.claim.RuntimeID,
						Generation: active.generation + 99,
					})
					if err == nil {
						rt.Fatalf("StartRun unexpectedly accepted stale generation")
					}
					continue
				}
				if _, err := f.runs.StartRun(ctx, f.ws, f.owner, active.id, protocol.StartRunRequest{
					RuntimeID:  f.claim.RuntimeID,
					Generation: active.generation,
				}); err != nil {
					rt.Fatalf("StartRun on claimed run: %v", err)
				}
				active.status = "running"
			case 3: // Finish claimed/running run with random terminal outcome
				if active == nil || (active.status != "claimed" && active.status != "running") {
					continue
				}
				outcome := rapid.SampledFrom([]string{"completed", "failed", "cancelled"}).Draw(rt, "outcome")
				if rapid.Bool().Draw(rt, "staleGenFinish") {
					_, err := f.runs.FinishRun(ctx, f.ws, f.owner, active.id, protocol.FinishRunRequest{
						RuntimeID:  f.claim.RuntimeID,
						Generation: active.generation + 77,
						Outcome:    outcome,
					})
					if err == nil {
						rt.Fatalf("FinishRun unexpectedly accepted stale generation")
					}
					continue
				}
				req := protocol.FinishRunRequest{
					RuntimeID:  f.claim.RuntimeID,
					Generation: active.generation,
					Outcome:    outcome,
				}
				if outcome == "completed" {
					req.FinalText = "done"
				} else if outcome == "failed" {
					req.FailureKind = "permanent"
					req.FailureMessage = "pbt failure"
				}
				if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, active.id, req); err != nil {
					rt.Fatalf("FinishRun(%s): %v", outcome, err)
				}
				active.status = outcome
				terminals = append(terminals, active)
				active = nil
			case 4: // Verify terminal state is absorbing and its token is revoked
				if len(terminals) == 0 {
					continue
				}
				tr := terminals[rapid.IntRange(0, len(terminals)-1).Draw(rt, "termIdx")]
				if tr.token != "" {
					if _, err := f.runs.AuthenticateRunToken(ctx, tr.token); err == nil {
						rt.Fatalf("terminal run (%s) token still authenticated!", tr.status)
					}
				}
				if _, err := f.runs.StartRun(ctx, f.ws, f.owner, tr.id, protocol.StartRunRequest{
					RuntimeID:  f.claim.RuntimeID,
					Generation: tr.generation,
				}); err == nil {
					rt.Fatalf("StartRun succeeded on terminal run (%s)", tr.status)
				}
				// FinishRun on a terminal run is idempotent and must preserve the original terminal status.
				altOutcome := "completed"
				if tr.status == "completed" {
					altOutcome = "failed"
				}
				res, err := f.runs.FinishRun(ctx, f.ws, f.owner, tr.id, protocol.FinishRunRequest{
					RuntimeID:      f.claim.RuntimeID,
					Generation:     tr.generation,
					Outcome:        altOutcome,
					FailureKind:    "permanent",
					FailureMessage: "should be ignored",
				})
				if err != nil {
					rt.Fatalf("idempotent FinishRun on terminal run (%s) returned err: %v", tr.status, err)
				}
				if res.Status != tr.status {
					rt.Fatalf("terminal run status mutated from %q to %q", tr.status, res.Status)
				}
			case 5: // Active token remains valid while claimed or running
				if active != nil && active.token != "" {
					if _, err := f.runs.AuthenticateRunToken(ctx, active.token); err != nil {
						rt.Fatalf("active run (%s) token failed auth: %v", active.status, err)
					}
				}
			case 6: // Cancel queued run directly via CancelIssueRun / FinishRun
				if active == nil || active.status != "queued" {
					continue
				}
				// Claim then cancel cleanly so no queued run leaks between trials.
				bundle := f.mustClaim(t, active.id)
				active.token = bundle.RunToken
				active.generation = f.claim.Generation
				if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, active.id, protocol.FinishRunRequest{
					RuntimeID:  f.claim.RuntimeID,
					Generation: active.generation,
					Outcome:    "cancelled",
				}); err != nil {
					rt.Fatalf("cancel queued run: %v", err)
				}
				active.status = "cancelled"
				terminals = append(terminals, active)
				active = nil
			}

			// Invariant: at most one active run for (f.agent, issue.ID) in PostgreSQL.
			var activeCount int
			if err := f.pool.QueryRow(ctx,
				`SELECT count(*) FROM runs WHERE workspace_id = $1 AND issue_id = $2 AND agent_id = $3 AND status IN ('queued','claimed','running')`,
				f.ws, issue.ID, f.agent,
			).Scan(&activeCount); err != nil {
				rt.Fatalf("count active runs: %v", err)
			}
			if activeCount > 1 {
				rt.Fatalf("invariant violated: %d active runs for same (agent, issue)", activeCount)
			}
		}
	})
}
