package service_test

import (
	"testing"

	"baton/server/internal/service"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

func TestIssueChangeCancelsSupersededQueuedRuns(t *testing.T) {
	t.Parallel()
	for _, who := range []string{"leader", "member"} {
		for _, action := range []string{"cancel", "reassign"} {
			t.Run(who+"/"+action, func(t *testing.T) {
				f := newSquadChildrenFixture(t)
				ctx := service.WithMemberActor(t.Context(), f.owner)
				// Bind both agents so any stale run can be claimed on this runtime.
				for _, agent := range []service.AgentResponse{f.backend, f.frontend} {
					if _, err := f.pool.Exec(ctx, "UPDATE agents SET runtime_id=$3 WHERE workspace_id=$1 AND id=$2", f.ws, agent.ID, f.claim.RuntimeID); err != nil {
						t.Fatal(err)
					}
				}
				if _, err := f.pool.Exec(ctx, "UPDATE runtimes SET max_concurrency=10 WHERE workspace_id=$1 AND id=$2", f.ws, f.claim.RuntimeID); err != nil {
					t.Fatal(err)
				}
				child := f.child
				changeCtx := ctx
				if who == "leader" {
					changeCtx = f.leaderCtx
				}
				if action == "reassign" {
					if _, err := f.issues.Update(changeCtx, f.ws, child.Identifier, service.IssueInput{
						SetAssignee: true, Assignee: &service.Actor{Type: "agent", ID: f.frontend.ID},
					}); err != nil {
						t.Fatal(err)
					}
				} else {
					// An independently queued comment run also becomes stale when closing.
					if _, err := f.q.EnqueueRun(ctx, db.EnqueueRunParams{
						WorkspaceID: f.ws, IssueID: pgconv.UUID(child.ID), AgentID: f.frontend.ID,
						RuntimeID: pgconv.UUID(f.claim.RuntimeID), TriggerKind: "mention", TriggeredByType: "member",
						TriggeredByID: f.owner, CreatedAt: statusClock(), RunMode: "rpc", Attempt: 1, TriggerContext: []byte("{}"),
					}); err != nil {
						t.Fatal(err)
					}
					if _, err := f.issues.Move(changeCtx, f.ws, child.Identifier, service.IssueMoveInput{StatusKey: "cancelled"}); err != nil {
						t.Fatal(err)
					}
				}
				claimedNew := false
				for {
					next, err := f.runs.Claim(ctx, f.ws, f.owner, f.claim)
					if err != nil {
						t.Fatal(err)
					}
					if next == nil {
						break
					}
					if next.Run.IssueID != child.ID {
						continue
					}
					if action != "reassign" || next.Run.AgentID != f.frontend.ID || claimedNew {
						t.Errorf("claimed stale child run for agent %s (%s)", next.Run.AgentID, next.Run.TriggerKind)
					} else {
						claimedNew = true
					}
				}
				if action == "reassign" && !claimedNew {
					t.Error("new assignee's run was not claimable")
				}
				var cancelled int
				if err := f.pool.QueryRow(ctx, "SELECT count(*) FROM runs WHERE workspace_id=$1 AND issue_id=$2 AND status='cancelled' AND failure_message<>'' AND finished_at IS NOT NULL",
					f.ws, child.ID).Scan(&cancelled); err != nil {
					t.Fatal(err)
				}
				want := 1
				if action == "cancel" {
					want = 2
				}
				if cancelled != want {
					t.Errorf("cancelled superseded runs = %d, want %d", cancelled, want)
				}
			})
		}
	}
}
