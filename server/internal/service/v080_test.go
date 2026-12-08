package service_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"baton/server/internal/service"
	"baton/server/internal/testutil"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
	"baton/server/pkg/protocol"
)

func TestV080FailoverRoutingValidationOfflineSkipAnd3HopCap(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	now := statusClock()
	f.runs.Inbox = service.NewInboxService(f.pool, f.q, statusClock)

	// Register 3 additional runtimes on separate machines for fallback hops 1, 2, 3.
	rtSvc := service.NewRuntimeService(f.pool, f.q, statusClock)
	regRuntime := func(machineID string) service.Runtime {
		t.Helper()
		in := runtimeInput()
		in.MachineID = machineID
		in.MachineName = machineID
		res, err := rtSvc.Register(ctx, f.ws, f.owner, in)
		if err != nil {
			t.Fatalf("register %s: %v", machineID, err)
		}
		return res.Runtimes[0]
	}
	rtHop1Offline := regRuntime("hop-1-offline")
	rtHop2Online := regRuntime("hop-2-online")
	rtHop3Online := regRuntime("hop-3-online")

	// Mark hop 1 offline (heartbeat 5 minutes ago).
	if _, err := f.pool.Exec(ctx, `UPDATE runtimes SET last_heartbeat_at = $1 WHERE workspace_id = $2 AND id = $3`,
		now.Add(-5*time.Minute), f.ws, rtHop1Offline.ID); err != nil {
		t.Fatal(err)
	}

	// Validation checks on fallback_routes:
	// 1) > 3 routes rejected
	fourRoutes := []service.FallbackRoute{
		{RuntimeID: rtHop1Offline.ID, Model: "m1", OnErrors: []string{"quota_exceeded"}},
		{RuntimeID: rtHop2Online.ID, Model: "m2", OnErrors: []string{"quota_exceeded"}},
		{RuntimeID: rtHop3Online.ID, Model: "m3", OnErrors: []string{"quota_exceeded"}},
		{RuntimeID: rtHop3Online.ID, Model: "m4", OnErrors: []string{"quota_exceeded"}},
	}
	if _, err := f.agents.Update(ctx, f.ws, f.agent, service.AgentInput{FallbackRoutes: &fourRoutes}); err == nil {
		t.Fatal("expected validation error for >3 fallback routes")
	}
	// 2) invalid error code rejected
	badErr := []service.FallbackRoute{
		{RuntimeID: rtHop2Online.ID, Model: "m2", OnErrors: []string{"not_a_real_error"}},
	}
	if _, err := f.agents.Update(ctx, f.ws, f.agent, service.AgentInput{FallbackRoutes: &badErr}); err == nil {
		t.Fatal("expected validation error for unknown on_errors code")
	}
	// 3) duplicate matching primary (runtime_id, model="") rejected
	dupPrimary := []service.FallbackRoute{
		{RuntimeID: f.claim.RuntimeID, Model: "", OnErrors: []string{"quota_exceeded"}},
	}
	if _, err := f.agents.Update(ctx, f.ws, f.agent, service.AgentInput{FallbackRoutes: &dupPrimary}); err == nil {
		t.Fatal("expected validation error for fallback route matching primary")
	}
	// 4) duplicate hop (runtime_id, model) rejected
	dupHop := []service.FallbackRoute{
		{RuntimeID: rtHop2Online.ID, Model: "m2", OnErrors: []string{"quota_exceeded"}},
		{RuntimeID: rtHop2Online.ID, Model: "m2", OnErrors: []string{"auth_failed"}},
	}
	if _, err := f.agents.Update(ctx, f.ws, f.agent, service.AgentInput{FallbackRoutes: &dupHop}); err == nil {
		t.Fatal("expected validation error for duplicate fallback hop")
	}
	// 5) unknown runtime_id rejected
	unknownRT := []service.FallbackRoute{
		{RuntimeID: uuid.New(), Model: "m2", OnErrors: []string{"quota_exceeded"}},
	}
	if _, err := f.agents.Update(ctx, f.ws, f.agent, service.AgentInput{FallbackRoutes: &unknownRT}); err == nil {
		t.Fatal("expected validation error for foreign runtime_id")
	}

	// Configure valid 3-hop fallback routes: hop1 (offline), hop2 (online), hop3 (online).
	routes := []service.FallbackRoute{
		{RuntimeID: rtHop1Offline.ID, Model: "model-hop-1", ThinkingLevel: "low", OnErrors: []string{"quota_exceeded", "heartbeat_expired"}},
		{RuntimeID: rtHop2Online.ID, Model: "model-hop-2", ThinkingLevel: "high", OnErrors: []string{"quota_exceeded", "heartbeat_expired"}},
		{RuntimeID: rtHop3Online.ID, Model: "model-hop-3", ThinkingLevel: "medium", OnErrors: []string{"quota_exceeded"}},
	}
	updatedAgent, err := f.agents.Update(ctx, f.ws, f.agent, service.AgentInput{FallbackRoutes: &routes})
	if err != nil {
		t.Fatalf("update agent fallback routes: %v", err)
	}
	if len(updatedAgent.FallbackRoutes) != 3 || updatedAgent.FallbackRoutes[1].Model != "model-hop-2" {
		t.Fatalf("fallback_routes = %+v", updatedAgent.FallbackRoutes)
	}

	// Create in_progress issue and run on primary runtime.
	issue := f.createRunIssue(t, "in_progress")
	run1ID := f.seedRun(t, issue.ID)
	bundle1, err := f.runs.Claim(ctx, f.ws, f.owner, f.claim)
	if err != nil || bundle1 == nil || bundle1.Run.ID != run1ID {
		t.Fatalf("claim primary run = %v, %v", bundle1, err)
	}

	// Finish primary run with quota_exceeded -> should skip offline hop 1 and route to hop 2!
	fin1, err := f.runs.FinishRun(ctx, f.ws, f.owner, run1ID, protocol.FinishRunRequest{
		RuntimeID:   f.claim.RuntimeID,
		Generation:  f.claim.Generation,
		Outcome:     "failed",
		FailureKind: "permanent",
		FailureCode: "quota_exceeded",
	})
	if err != nil {
		t.Fatalf("finish primary run: %v", err)
	}
	if fin1.RetryRunID == nil {
		t.Fatalf("expected failover run ID, got nil")
	}

	// Verify issue stayed in_progress (NOT rolled back to todo).
	gotIssue, err := f.issues.Get(ctx, f.ws, issue.ID.String())
	if err != nil || gotIssue.StatusKey != "in_progress" {
		t.Fatalf("issue status after failover = %q (err=%v), want in_progress", gotIssue.StatusKey, err)
	}

	// A failover keeps the work going, so nobody is asked to act.
	inboxList, err := f.runs.Inbox.List(ctx, f.ws, f.owner, "inbox", 20)
	if err != nil {
		t.Fatalf("list inbox: %v", err)
	}
	for _, item := range inboxList.Items {
		if item.Kind == "run_failover" || item.Kind == "run_failed" {
			t.Fatalf("expected no inbox item for a failed-over run, got %+v", inboxList.Items)
		}
	}

	// Primary runtime must NOT steal the failover run!
	stolen, err := f.runs.Claim(ctx, f.ws, f.owner, f.claim)
	if err != nil || stolen != nil {
		t.Fatalf("primary runtime unexpectedly claimed failover run: %+v, %v", stolen, err)
	}

	// Hop 2 runtime claims failover run and gets effective model & thinking level overrides!
	bundle2, err := f.runs.Claim(ctx, f.ws, f.owner, protocol.ClaimRequest{RuntimeID: rtHop2Online.ID, Generation: rtHop2Online.Generation})
	if err != nil || bundle2 == nil {
		t.Fatalf("claim hop 2 run = %v, %v", bundle2, err)
	}
	if bundle2.Run.ID != *fin1.RetryRunID || bundle2.Run.RouteIndex != 2 || bundle2.Run.RouteReason != "quota_exceeded" ||
		bundle2.Run.RoutedFromRunID == nil || *bundle2.Run.RoutedFromRunID != run1ID ||
		bundle2.Run.EffectiveModel != "model-hop-2" || bundle2.Agent.Model != "model-hop-2" || bundle2.Agent.ThinkingLevel != "high" {
		t.Fatalf("unexpected hop 2 bundle: run=%+v agent=%+v", bundle2.Run, bundle2.Agent)
	}

	// Fail hop 2 -> routes to hop 3!
	fin2, err := f.runs.FinishRun(ctx, f.ws, f.owner, bundle2.Run.ID, protocol.FinishRunRequest{
		RuntimeID:   rtHop2Online.ID,
		Generation:  rtHop2Online.Generation,
		Outcome:     "failed",
		FailureKind: "permanent",
		FailureCode: "quota_exceeded",
	})
	if err != nil || fin2.RetryRunID == nil {
		t.Fatalf("finish hop 2 = %+v, %v", fin2, err)
	}
	bundle3, err := f.runs.Claim(ctx, f.ws, f.owner, protocol.ClaimRequest{RuntimeID: rtHop3Online.ID, Generation: rtHop3Online.Generation})
	if err != nil || bundle3 == nil || bundle3.Run.RouteIndex != 3 || bundle3.Agent.Model != "model-hop-3" {
		t.Fatalf("claim hop 3 = %+v, %v", bundle3, err)
	}

	// Fail hop 3 -> 3-hop cap reached -> no 4th hop, issue rolls back to todo!
	fin3, err := f.runs.FinishRun(ctx, f.ws, f.owner, bundle3.Run.ID, protocol.FinishRunRequest{
		RuntimeID:   rtHop3Online.ID,
		Generation:  rtHop3Online.Generation,
		Outcome:     "failed",
		FailureKind: "permanent",
		FailureCode: "quota_exceeded",
	})
	if err != nil {
		t.Fatalf("finish hop 3: %v", err)
	}
	if fin3.RetryRunID != nil {
		t.Fatalf("expected nil retry after 3-hop cap, got %v", fin3.RetryRunID)
	}
	gotIssue, err = f.issues.Get(ctx, f.ws, issue.ID.String())
	if err != nil || gotIssue.StatusKey != "todo" {
		t.Fatalf("issue status after exhausting hops = %q (err=%v), want todo", gotIssue.StatusKey, err)
	}

	// Also verify RecoverOrphanRun (RunSweeper) triggers failover on heartbeat_expired.
	issue2 := f.createRunIssue(t, "in_progress")
	orphanID := f.seedRun(t, issue2.ID)
	if _, err := f.runs.Claim(ctx, f.ws, f.owner, f.claim); err != nil {
		t.Fatalf("claim orphan run: %v", err)
	}
	if _, err := f.pool.Exec(ctx, `UPDATE runs SET last_heartbeat_at = $1 WHERE workspace_id = $2 AND id = $3`,
		now.Add(-10*time.Minute), f.ws, orphanID); err != nil {
		t.Fatal(err)
	}
	rec, err := f.runs.RecoverOrphanRun(ctx, f.ws, orphanID, f.claim.Generation, 3*time.Minute)
	if err != nil || rec.RetryRunID == nil {
		t.Fatalf("recover orphan failover = %+v, %v", rec, err)
	}
	orphanHop, err := f.q.GetRun(ctx, db.GetRunParams{WorkspaceID: f.ws, ID: *rec.RetryRunID})
	if err != nil || orphanHop.RouteIndex != 2 || orphanHop.RuntimeID != pgconv.UUID(rtHop2Online.ID) || orphanHop.TriggerKind != "failover" {
		t.Fatalf("orphan failover run = %+v, %v", orphanHop, err)
	}
}

func TestV080RunDiffLineCommentsReturnHandoffAndDeleteCleanup(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)

	// Create a second non-admin member to test delete authorization.
	otherUser := createWorkspaceUser(t, f.q, "other-dev@example.com")
	testutil.AddWorkspaceMember(t, f.pool, f.ws, otherUser, "member")

	// Create workflow with a human review gate step ("in_review") returning to "in_progress".
	flow := workflowInput("Review Flow", "in_progress", "in_review")
	for i := range flow.Steps {
		if flow.Steps[i].StatusKey == "in_progress" {
			flow.Steps[i].Handler = service.StepHandler{Type: service.ActorAgent, ID: &f.agent}
		}
		if flow.Steps[i].StatusKey == "in_review" {
			flow.Steps[i].RequiresReview = true
			flow.Steps[i].BackStatusKey = new("in_progress")
			flow.Steps[i].Handler = service.StepHandler{Type: service.ActorMember, ID: &f.owner}
		}
	}
	wf := f.create(t, flow)
	projects := service.NewProjectService(f.pool, f.q, statusClock, nil)
	proj, err := projects.Create(ctx, f.ws, f.owner, service.ProjectInput{Name: new("Diff Proj")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.SwitchProjectWorkflow(ctx, f.ws, proj.ID, "owner", &wf.ID, nil); err != nil {
		t.Fatal(err)
	}

	// Create issue in in_progress assigned to agent -> claim run -> upload diff -> finish run.
	issue, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
		Title:     new("Add diff viewer"),
		StatusKey: new("in_progress"),
		ProjectID: new(pgconv.UUID(proj.ID)),
	})
	if err != nil {
		t.Fatal(err)
	}
	bundle1, err := f.runs.Claim(ctx, f.ws, f.owner, f.claim)
	if err != nil || bundle1 == nil {
		t.Fatalf("claim run1 = %v, %v", bundle1, err)
	}
	if _, err := f.runs.StartRun(ctx, f.ws, f.owner, bundle1.Run.ID, protocol.StartRunRequest{
		RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation,
	}); err != nil {
		t.Fatal(err)
	}

	// Reject > 512 KiB raw patch.
	if _, err := f.runs.UploadDiff(ctx, f.ws, f.owner, bundle1.Run.ID, protocol.UploadRunDiffRequest{
		RuntimeID:  f.claim.RuntimeID,
		Generation: f.claim.Generation,
		PatchText:  strings.Repeat("a", (512<<10)+10),
	}); err == nil {
		t.Fatal("expected validation error for >512 KiB patch")
	}

	// Upload > 256 KiB patch with an embedded secret -> truncated + redacted.
	bigPatch := "+token = ghp_abcdefghijklmnopqrstuvwxyz123456\n" + strings.Repeat("+line\n", 50000)
	upResp, err := f.runs.UploadDiff(ctx, f.ws, f.owner, bundle1.Run.ID, protocol.UploadRunDiffRequest{
		RuntimeID:      f.claim.RuntimeID,
		Generation:     f.claim.Generation,
		BaseSHA:        "1111111111111111111111111111111111111111",
		HeadSHA:        "2222222222222222222222222222222222222222",
		BranchName:     "feat/diff-review",
		Files:          []protocol.RunDiffFile{{Path: "server/foo.go", Status: "M", Additions: 12, Deletions: 3}},
		PatchText:      bigPatch,
		TotalAdditions: 12,
		TotalDeletions: 3,
	})
	if err != nil {
		t.Fatalf("upload diff: %v", err)
	}
	if !upResp.Truncated || !upResp.SecretRedacted || upResp.FileCount != 1 || upResp.TotalAdditions != 12 {
		t.Fatalf("unexpected upload diff response: %+v", upResp)
	}

	// Finish run1 so agent can submit review cleanly.
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, bundle1.Run.ID, protocol.FinishRunRequest{
		RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation, Outcome: "completed",
	}); err != nil {
		t.Fatal(err)
	}

	// Submit issue to review gate.
	if _, err := f.issues.Move(ctx, f.ws, issue.ID.String(), service.IssueMoveInput{
		StatusKey: "in_review",
		Delivery:  service.ReviewDelivery{Summary: "Ready for review"},
	}); err != nil {
		t.Fatalf("move to review: %v", err)
	}
	reviews, err := f.issues.Reviews(ctx, f.ws, issue.ID.String())
	if err != nil || len(reviews) != 1 {
		t.Fatalf("reviews = %+v, %v", reviews, err)
	}
	reviewID := reviews[0].ID

	// GetReviewDiff returns the redacted/truncated diff.
	diffResp, err := f.issues.GetReviewDiff(ctx, f.ws, issue.ID.String(), reviewID)
	if err != nil {
		t.Fatalf("get review diff: %v", err)
	}
	if diffResp.Diff == nil || diffResp.Diff.RunID != bundle1.Run.ID ||
		!diffResp.Diff.SecretRedacted || !diffResp.Diff.Truncated ||
		strings.Contains(diffResp.Diff.PatchText, "ghp_") || !strings.Contains(diffResp.Diff.PatchText, "[REDACTED]") ||
		len(diffResp.Diff.PatchText) > protocol.MaxRunDiffPatchBytes {
		t.Fatalf("unexpected diff response: %+v", diffResp.Diff)
	}

	// Reject path traversal in line comment.
	if _, err := f.issues.CreateReviewLineComment(ctx, f.ws, issue.ID.String(), reviewID, service.CreateReviewLineCommentInput{
		FilePath: "../etc/passwd", LineSide: "new", LineNumber: 1, Body: "bad path",
	}); err == nil {
		t.Fatal("expected validation error for path traversal in line comment")
	}

	// Create two line comments.
	c1, err := f.issues.CreateReviewLineComment(ctx, f.ws, issue.ID.String(), reviewID, service.CreateReviewLineCommentInput{
		FilePath: "server/foo.go", LineSide: "new", LineNumber: 42, CodeSnippet: "return nil", Body: "Check nil error before returning",
	})
	if err != nil {
		t.Fatalf("create line comment 1: %v", err)
	}
	c2, err := f.issues.CreateReviewLineComment(ctx, f.ws, issue.ID.String(), reviewID, service.CreateReviewLineCommentInput{
		FilePath: "server/foo.go", LineSide: "old", LineNumber: 10, EndLineNumber: new(int32(15)), Body: "Remove dead helper",
	})
	if err != nil {
		t.Fatalf("create line comment 2: %v", err)
	}

	// Non-author non-admin cannot delete comment.
	otherCtx := service.WithMemberActor(t.Context(), otherUser)
	if err := f.issues.DeleteReviewLineComment(otherCtx, f.ws, issue.ID.String(), reviewID, c2.ID, "member"); !errors.Is(err, service.ErrReviewLineCommentForbidden) {
		t.Fatalf("non-author delete = %v, want ErrReviewLineCommentForbidden", err)
	}
	// Author can delete c2.
	if err := f.issues.DeleteReviewLineComment(ctx, f.ws, issue.ID.String(), reviewID, c2.ID, "owner"); err != nil {
		t.Fatalf("author delete c2: %v", err)
	}

	// Return review -> injects [server/foo.go:L42] into ReviewFeedback for the next run!
	if _, err := f.issues.DecideReview(ctx, f.ws, issue.ID.String(), service.ReviewDecision{
		ID:            reviewID,
		State:         "returned",
		Reason:        "Please address the inline feedback.",
		BackStatusKey: "in_progress",
	}); err != nil {
		t.Fatalf("return review: %v", err)
	}

	bundle2, err := f.runs.Claim(ctx, f.ws, f.owner, f.claim)
	if err != nil || bundle2 == nil {
		t.Fatalf("claim return run = %v, %v", bundle2, err)
	}
	if !strings.Contains(bundle2.Issue.ReviewFeedback, "[server/foo.go:L42]") ||
		!strings.Contains(bundle2.Issue.ReviewFeedback, c1.Body) {
		t.Fatalf("expected inline comment injected into ReviewFeedback, got:\n%s", bundle2.Issue.ReviewFeedback)
	}

	// Delete issue -> verifies run_diffs and review_line_comments are both cleaned up (zero FKs!).
	if err := f.issues.Delete(ctx, f.ws, issue.ID.String(), f.actor, "owner"); err != nil {
		t.Fatalf("delete issue: %v", err)
	}
	var diffCount, commentCount int
	if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM run_diffs WHERE workspace_id = $1 AND issue_id = $2`, f.ws, issue.ID).Scan(&diffCount); err != nil {
		t.Fatal(err)
	}
	if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM review_line_comments WHERE workspace_id = $1 AND issue_id = $2`, f.ws, issue.ID).Scan(&commentCount); err != nil {
		t.Fatal(err)
	}
	if diffCount != 0 || commentCount != 0 {
		t.Fatalf("after issue delete: run_diffs=%d review_line_comments=%d, want 0, 0", diffCount, commentCount)
	}
}

func TestV080SubtaskGraphAndSquadActiveGraph(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	squads := service.NewSquadService(f.pool, f.q, statusClock)

	sq, err := squads.Create(ctx, f.ws, f.owner, service.SquadInput{
		Name:          new("DAG Squad"),
		Mode:          new("leader_dispatch"),
		LeaderAgentID: &f.agent,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Parent issue assigned to squad.
	parent, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
		Title:    new("Parent Epic"),
		Assignee: &service.Actor{Type: service.ActorSquad, ID: sq.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Completed squad issue (should be excluded from active-graph).
	doneParent, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
		Title:     new("Done Epic"),
		StatusKey: new("done"),
		Assignee:  &service.Actor{Type: service.ActorSquad, ID: sq.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
		Title:    new("Done Child"),
		ParentID: new(pgconv.UUID(doneParent.ID)),
	}); err != nil {
		t.Fatal(err)
	}

	// Create 3 children under parent: sub1 (done) -> sub2 (in_progress, with run+verification+diff) -> sub3 (waiting, held).
	sub1, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
		Title:     new("Step 1"),
		StatusKey: new("done"),
		ParentID:  new(pgconv.UUID(parent.ID)),
	})
	if err != nil {
		t.Fatal(err)
	}
	sub2, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
		Title:     new("Step 2"),
		StatusKey: new("in_progress"),
		ParentID:  new(pgconv.UUID(parent.ID)),
		DependsOn: []string{sub1.Identifier},
	})
	if err != nil {
		t.Fatal(err)
	}
	sub3, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
		Title:     new("Step 3"),
		StatusKey: new("todo"),
		ParentID:  new(pgconv.UUID(parent.ID)),
		Assignee:  &service.Actor{Type: service.ActorAgent, ID: f.agent},
		DependsOn: []string{sub2.Identifier},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Cancel any auto-enqueued runs on parent/doneParent so our claim picks sub2RunID cleanly.
	allQueued, _, err := f.runs.List(ctx, f.ws, service.RunListInput{Status: "queued"})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range allQueued {
		_, _ = f.runs.CancelRun(ctx, f.ws, r.ID)
	}
	// Attach a completed run with verification + diff to sub2.
	sub2RunID := f.seedRun(t, sub2.ID)
	b, err := f.runs.Claim(ctx, f.ws, f.owner, f.claim)
	if err != nil || b == nil || b.Run.ID != sub2RunID {
		t.Fatalf("claim sub2 run = %v, %v", b, err)
	}
	if _, err := f.runs.UploadDiff(ctx, f.ws, f.owner, sub2RunID, protocol.UploadRunDiffRequest{
		RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation,
		Files:          []protocol.RunDiffFile{{Path: "a.go", Status: "A", Additions: 20}},
		TotalAdditions: 20,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, sub2RunID, protocol.FinishRunRequest{
		RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation, Outcome: "completed",
		Verification: []protocol.VerificationCheckResult{
			{Name: "lint", Passed: true},
			{Name: "unit", Passed: false},
		},
	}); err != nil {
		t.Fatal(err)
	}

	// Check SubtaskGraph.
	graph, err := f.issues.SubtaskGraph(ctx, f.ws, parent.Identifier)
	if err != nil {
		t.Fatalf("subtask graph: %v", err)
	}
	if graph.Parent.ID != parent.ID || graph.Squad == nil || graph.Squad.ID != sq.ID || graph.Squad.Name != "DAG Squad" {
		t.Fatalf("unexpected graph header: %+v", graph)
	}
	if len(graph.Nodes) != 3 || len(graph.Edges) != 2 {
		t.Fatalf("nodes=%d edges=%d, want 3, 2", len(graph.Nodes), len(graph.Edges))
	}
	nodeByID := map[uuid.UUID]service.SubtaskGraphNode{}
	for _, n := range graph.Nodes {
		nodeByID[n.ID] = n
	}
	if nodeByID[sub2.ID].LatestRun == nil ||
		nodeByID[sub2.ID].LatestRun.VerificationPassed != 1 ||
		nodeByID[sub2.ID].LatestRun.VerificationTotal != 2 ||
		nodeByID[sub2.ID].LatestRun.DiffAdditions != 20 {
		t.Fatalf("unexpected sub2 latest run: %+v", nodeByID[sub2.ID].LatestRun)
	}
	if !nodeByID[sub3.ID].DependencyStartHeld {
		t.Fatalf("expected sub3 dependency_start_held = true")
	}
	edgeState := map[[2]uuid.UUID]string{}
	for _, e := range graph.Edges {
		edgeState[[2]uuid.UUID{e.FromID, e.ToID}] = e.State
	}
	if edgeState[[2]uuid.UUID{sub1.ID, sub2.ID}] != "satisfied" || edgeState[[2]uuid.UUID{sub2.ID, sub3.ID}] != "waiting" {
		t.Fatalf("unexpected edge states: %+v", edgeState)
	}

	// Check Squad ActiveGraph (must include parent, exclude doneParent).
	activeGraph, err := squads.ActiveGraph(ctx, f.ws, sq.ID)
	if err != nil {
		t.Fatalf("squad active graph: %v", err)
	}
	if activeGraph.Squad.ID != sq.ID || len(activeGraph.Graphs) != 1 || activeGraph.Graphs[0].Parent.ID != parent.ID {
		t.Fatalf("unexpected squad active graph: %+v", activeGraph)
	}
}

func TestV080GitPluginPreviewInstallSyncAndSecurityGates(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)

	commitSHA := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	version := "1.0.0"
	includeBadPath := false
	redirectMode := false
	pageFile := ""

	b64 := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

	mockGitHub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if redirectMode {
			http.Redirect(w, r, "http://127.0.0.1/evil", http.StatusFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/repos/acme/kit":
			_ = json.NewEncoder(w).Encode(map[string]any{"default_branch": "main"})
		case "/repos/acme/kit/commits/main":
			_ = json.NewEncoder(w).Encode(map[string]any{"sha": commitSHA})
		case "/repos/acme/kit/git/trees/" + commitSHA:
			entries := []map[string]any{
				{"path": ".claude-plugin/plugin.json", "mode": "100644", "type": "blob", "sha": "1111111111111111111111111111111111111111", "size": 100},
				{"path": "hooks/hooks.json", "mode": "100644", "type": "blob", "sha": "2222222222222222222222222222222222222222", "size": 100},
				{"path": ".mcp.json", "mode": "100644", "type": "blob", "sha": "3333333333333333333333333333333333333333", "size": 100},
				{"path": "skills/audit/SKILL.md", "mode": "100644", "type": "blob", "sha": "4444444444444444444444444444444444444444", "size": 100},
			}
			if pageFile != "" {
				entries = append(entries, map[string]any{"path": "baton-ui.json", "mode": "100644", "type": "blob", "sha": "6666666666666666666666666666666666666666", "size": len(pageFile)})
			}
			if includeBadPath {
				entries = append(entries, map[string]any{"path": "../escape.txt", "mode": "100644", "type": "blob", "sha": "5555555555555555555555555555555555555555", "size": 10})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"truncated": false, "tree": entries})
		case "/repos/acme/kit/git/blobs/6666666666666666666666666666666666666666":
			_ = json.NewEncoder(w).Encode(map[string]any{"encoding": "base64", "content": b64(pageFile)})
		case "/repos/acme/kit/git/blobs/1111111111111111111111111111111111111111":
			_ = json.NewEncoder(w).Encode(map[string]any{"encoding": "base64", "content": b64(`{"name":"acme-kit","version":"` + version + `","description":"Git imported kit"}`)})
		case "/repos/acme/kit/git/blobs/2222222222222222222222222222222222222222":
			_ = json.NewEncoder(w).Encode(map[string]any{"encoding": "base64", "content": b64(`{"hooks":{"Stop":[{"matcher":"*","hooks":[{"type":"prompt","prompt":"Verify tests"}]}]}}`)})
		case "/repos/acme/kit/git/blobs/3333333333333333333333333333333333333333":
			_ = json.NewEncoder(w).Encode(map[string]any{"encoding": "base64", "content": b64(`{"mcpServers":{"docs":{"command":"npx","args":["-y","@acme/docs-mcp"]}}}`)})
		case "/repos/acme/kit/git/blobs/4444444444444444444444444444444444444444":
			_ = json.NewEncoder(w).Encode(map[string]any{"encoding": "base64", "content": b64("---\nname: audit\ndescription: Audit code\n---\n# Audit\n")})
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockGitHub.Close()

	mockGitLab := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/projects/acme/sub/gl-kit/repository/commits/main":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "cccccccccccccccccccccccccccccccccccccccc"})
		case r.URL.Path == "/projects/acme/sub/gl-kit/repository/tree":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"path": "plugins/beta/skills/check/SKILL.md", "type": "blob", "mode": "100644"},
			})
		case strings.HasPrefix(r.URL.Path, "/projects/acme/sub/gl-kit/repository/files/"):
			_ = json.NewEncoder(w).Encode(map[string]any{"encoding": "base64", "content": b64("# Check skill\n")})
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockGitLab.Close()

	plugins := service.NewPluginService(f.pool, f.q, statusClock)
	plugins.HTTPClient = mockGitHub.Client()
	plugins.GitHubAPIBase = mockGitHub.URL
	plugins.GitLabAPIBase = mockGitLab.URL

	// 1) Preview GitHub plugin.
	preview, err := plugins.PreviewFromGit(ctx, f.ws, service.PreviewGitPluginInput{URL: "https://github.com/acme/kit"})
	if err != nil {
		t.Fatalf("preview github: %v", err)
	}
	if preview.Name != "acme-kit" || preview.Version != "1.0.0" || preview.SourceCommitSHA != commitSHA ||
		preview.SkillCount != 1 || preview.HookCount != 1 || preview.MCPCount != 1 ||
		!preview.RequiresMCPTrust || len(preview.MCPServers) != 1 || preview.MCPServers[0].Name != "docs" ||
		len(preview.Files) != 4 {
		t.Fatalf("unexpected github preview: %+v", preview)
	}
	if !strings.Contains(string(preview.HooksJSON), "Verify tests") {
		t.Fatalf("preview hooks = %s, want the hooks the plugin brings", preview.HooksJSON)
	}

	// 2) Blank expected_commit_sha is rejected; MCP trust gate rejects install when trust_mcp == false.
	var vErr service.ErrValidation
	if _, err := plugins.InstallFromGit(ctx, f.ws, f.owner, service.InstallGitPluginInput{
		URL: "https://github.com/acme/kit", TrustMCP: true,
	}); !errors.As(err, &vErr) || vErr.Field != "expected_commit_sha" {
		t.Fatalf("expected expected_commit_sha validation error, got %v", err)
	}
	if _, err := plugins.InstallFromGit(ctx, f.ws, f.owner, service.InstallGitPluginInput{
		URL: "https://github.com/acme/kit", TrustMCP: false, ExpectedCommitSHA: commitSHA,
	}); !errors.As(err, &vErr) || vErr.Field != "trust_mcp" {
		t.Fatalf("expected trust_mcp validation error, got %v", err)
	}

	const pageDescription = `{"version":1,"pages":[{"id":"report","title":"Report","mount":"workspace","rows":[[{"type":"text","markdown":"Summary"}]]}]}`
	pageFile = pageDescription
	pagePreview, err := plugins.PreviewFromGit(ctx, f.ws, service.PreviewGitPluginInput{URL: "https://github.com/acme/kit"})
	if err != nil || !pagePreview.PagesChanged {
		t.Fatalf("preview new pages: %+v %v", pagePreview, err)
	}
	if _, err := plugins.InstallFromGit(ctx, f.ws, f.owner, service.InstallGitPluginInput{
		URL: "https://github.com/acme/kit", TrustMCP: true, ExpectedCommitSHA: commitSHA,
	}); !errors.As(err, &vErr) || vErr.Field != "confirm_pages" {
		t.Fatalf("install without page confirmation: %v", err)
	}
	pageFile = ""

	// 3) Install with trust_mcp == true and pinned expected_commit_sha succeeds and persists git provenance.
	installed, err := plugins.InstallFromGit(ctx, f.ws, f.owner, service.InstallGitPluginInput{
		URL: "https://github.com/acme/kit", TrustMCP: true, AutoBind: true, ExpectedCommitSHA: commitSHA,
	})
	if err != nil {
		t.Fatalf("install github plugin: %v", err)
	}
	if installed.SourceKind != "git" || installed.SourceURL != "https://github.com/acme/kit" ||
		installed.SourceRef != "main" || installed.SourceCommitSHA != commitSHA || len(installed.Files) != 4 {
		t.Fatalf("unexpected installed plugin: %+v", installed)
	}

	// 4) Sync requires expected_commit_sha and trust_mcp, and updates version & commit SHA.
	commitSHA = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	version = "2.0.0"
	if _, err := plugins.SyncFromGit(ctx, f.ws, installed.ID, service.SyncGitPluginInput{TrustMCP: true}); !errors.As(err, &vErr) || vErr.Field != "expected_commit_sha" {
		t.Fatalf("expected expected_commit_sha validation error on sync, got %v", err)
	}
	if _, err := plugins.SyncFromGit(ctx, f.ws, installed.ID, service.SyncGitPluginInput{TrustMCP: false, ExpectedCommitSHA: commitSHA}); !errors.As(err, &vErr) || vErr.Field != "trust_mcp" {
		t.Fatalf("expected trust_mcp validation error on sync, got %v", err)
	}
	pageFile = pageDescription
	checkPreview := func(changed bool) {
		t.Helper()
		got, err := plugins.PreviewFromGit(ctx, f.ws, service.PreviewGitPluginInput{URL: installed.SourceURL, PluginID: &installed.ID})
		if err != nil || got.PagesChanged != changed {
			t.Fatalf("preview pages_changed = %v, want %v, err %v", got.PagesChanged, changed, err)
		}
	}
	checkPreview(true)
	if _, err := plugins.SyncFromGit(ctx, f.ws, installed.ID, service.SyncGitPluginInput{TrustMCP: true, ExpectedCommitSHA: commitSHA}); !errors.As(err, &vErr) || vErr.Field != "confirm_pages" {
		t.Fatalf("sync without page confirmation: %v", err)
	}
	synced, err := plugins.SyncFromGit(ctx, f.ws, installed.ID, service.SyncGitPluginInput{ConfirmPages: true, TrustMCP: true, ExpectedCommitSHA: commitSHA})
	if err != nil {
		t.Fatalf("sync git plugin: %v", err)
	}
	if synced.Version != "2.0.0" || synced.SourceCommitSHA != commitSHA {
		t.Fatalf("unexpected synced plugin: %+v", synced)
	}

	pageFile = strings.Replace(pageFile, `"version":1,`, `"version": 1, `, 1)
	checkPreview(false)
	const numericPage = `{"version":1,"pages":[{"id":"report","title":"Report","mount":"workspace","rows":[[{"type":"number","title":"Matching issues","source":{"kind":"issue_stats","filters":{"property_values":{"00000000-0000-4000-8000-000000000001":9007199254740992}}}}]]}]}`
	pageFile = numericPage
	if _, err := plugins.SyncFromGit(ctx, f.ws, installed.ID, service.SyncGitPluginInput{TrustMCP: true, ConfirmPages: true, ExpectedCommitSHA: commitSHA}); err != nil {
		t.Fatal(err)
	}
	pageFile = strings.Replace(numericPage, "9007199254740992", "9007199254740992.00", 1)
	checkPreview(false)
	pageFile = strings.Replace(numericPage, "9007199254740992", "9007199254740993", 1)
	checkPreview(true)
	if _, err := plugins.SyncFromGit(ctx, f.ws, installed.ID, service.SyncGitPluginInput{TrustMCP: true, ExpectedCommitSHA: commitSHA}); !errors.As(err, &vErr) || vErr.Field != "confirm_pages" {
		t.Fatalf("changed numeric filter: %v", err)
	}
	pageFile = pageDescription
	pageFile = strings.Replace(pageFile, `"type":"text"`, `"type":"Not A Type"`, 1)
	if _, err := plugins.SyncFromGit(ctx, f.ws, installed.ID, service.SyncGitPluginInput{TrustMCP: true, ConfirmPages: true, ExpectedCommitSHA: commitSHA}); !errors.As(err, &vErr) || !strings.HasSuffix(vErr.Field, ".type") {
		t.Fatalf("invalid sync manifest: %v", err)
	}
	pageFile = ""
	checkPreview(true)
	if _, err := plugins.SyncFromGit(ctx, f.ws, installed.ID, service.SyncGitPluginInput{TrustMCP: true, ExpectedCommitSHA: commitSHA}); !errors.As(err, &vErr) || vErr.Field != "confirm_pages" {
		t.Fatalf("removal without page confirmation: %v", err)
	}

	// 5) Path traversal in tree is rejected.
	includeBadPath = true
	if _, err := plugins.PreviewFromGit(ctx, f.ws, service.PreviewGitPluginInput{URL: "https://github.com/acme/kit"}); err == nil {
		t.Fatal("expected error for path traversal entry in git tree")
	}
	includeBadPath = false

	// 6) Path traversal in URL is rejected.
	if _, err := plugins.PreviewFromGit(ctx, f.ws, service.PreviewGitPluginInput{URL: "https://github.com/acme/kit/tree/main/../../etc"}); err == nil {
		t.Fatal("expected error for path traversal in URL")
	}

	// 7) Redirects are rejected (CheckRedirect disabled).
	redirectMode = true
	if _, err := plugins.PreviewFromGit(ctx, f.ws, service.PreviewGitPluginInput{URL: "https://github.com/acme/kit"}); err == nil {
		t.Fatal("expected error on HTTP redirect")
	}
	redirectMode = false

	// 8) GitLab preview with subpath derives plugin name from subpath when plugin.json is absent.
	glPreview, err := plugins.PreviewFromGit(ctx, f.ws, service.PreviewGitPluginInput{
		URL: "https://gitlab.com/acme/sub/gl-kit/-/tree/main/plugins/beta",
	})
	if err != nil {
		t.Fatalf("preview gitlab: %v", err)
	}
	if glPreview.Name != "beta" || glPreview.SourceSubpath != "plugins/beta" || glPreview.SkillCount != 1 || glPreview.RequiresMCPTrust {
		t.Fatalf("unexpected gitlab preview: %+v", glPreview)
	}
}

func TestV080RunCompareAndPrivateChatIsolation(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)

	otherUser := createWorkspaceUser(t, f.q, "compare-admin@example.com")
	testutil.AddWorkspaceMember(t, f.pool, f.ws, otherUser, "admin")

	issue := f.createRunIssue(t, "in_progress")
	t0 := statusClock()
	cur := t0
	f.runs = service.NewRunService(f.pool, f.q, func() time.Time { return cur })

	// Run 1 (left): tools [read_file, edit_file, run_tests], 1000 tokens, $0.10, 10s duration, 1 error.
	run1 := f.seedRun(t, issue.ID)
	if _, err := f.runs.Claim(ctx, f.ws, f.owner, f.claim); err != nil {
		t.Fatal(err)
	}
	if _, err := f.runs.StartRun(ctx, f.ws, f.owner, run1, protocol.StartRunRequest{RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.runs.IngestEvents(ctx, f.ws, f.owner, run1, protocol.EventsBatchRequest{
		RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation,
		Events: []protocol.RunEventItem{
			{Seq: 1, Kind: "tool_start", Payload: json.RawMessage(`{"callId":"c1","name":"read_file"}`)},
			{Seq: 2, Kind: "tool_start", Payload: json.RawMessage(`{"callId":"c2","name":"edit_file"}`)},
			{Seq: 3, Kind: "tool_end", Payload: json.RawMessage(`{"callId":"c2","name":"edit_file","isError":true}`)},
			{Seq: 4, Kind: "tool_start", Payload: json.RawMessage(`{"callId":"c3","name":"run_tests"}`)},
			{Seq: 5, Kind: "message", Payload: json.RawMessage(`{"type":"block","text":"Left final answer"}`)},
		},
	}); err != nil {
		t.Fatal(err)
	}
	cost1 := 0.10
	if err := f.runs.ReportUsage(ctx, f.ws, f.owner, run1, protocol.UsageReportRequest{
		RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation,
		Usage: []protocol.UsageSnapshot{{Provider: "acme", Model: "model-a", TotalTokens: 1000, CostUSD: &cost1, ObservationSeq: 1}},
	}); err != nil {
		t.Fatal(err)
	}
	cur = t0.Add(10 * time.Second)
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, run1, protocol.FinishRunRequest{
		RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation, Outcome: "completed",
	}); err != nil {
		t.Fatal(err)
	}

	// Run 2 (right): tools [read_file, grep, run_tests], 1500 tokens, $0.25, 25s duration, 0 errors.
	cur = t0.Add(20 * time.Second)
	run2 := f.seedRun(t, issue.ID)
	if _, err := f.runs.Claim(ctx, f.ws, f.owner, f.claim); err != nil {
		t.Fatal(err)
	}
	if _, err := f.runs.StartRun(ctx, f.ws, f.owner, run2, protocol.StartRunRequest{RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.runs.IngestEvents(ctx, f.ws, f.owner, run2, protocol.EventsBatchRequest{
		RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation,
		Events: []protocol.RunEventItem{
			{Seq: 1, Kind: "tool_start", Payload: json.RawMessage(`{"callId":"c1","name":"read_file"}`)},
			{Seq: 2, Kind: "tool_start", Payload: json.RawMessage(`{"callId":"c2","name":"grep"}`)},
			{Seq: 3, Kind: "tool_start", Payload: json.RawMessage(`{"callId":"c3","name":"run_tests"}`)},
			{Seq: 4, Kind: "message", Payload: json.RawMessage(`{"type":"block","text":"Right final answer"}`)},
		},
	}); err != nil {
		t.Fatal(err)
	}
	cost2 := 0.25
	if err := f.runs.ReportUsage(ctx, f.ws, f.owner, run2, protocol.UsageReportRequest{
		RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation,
		Usage: []protocol.UsageSnapshot{{Provider: "acme", Model: "model-b", TotalTokens: 1500, CostUSD: &cost2, ObservationSeq: 1}},
	}); err != nil {
		t.Fatal(err)
	}
	cur = t0.Add(45 * time.Second)
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, run2, protocol.FinishRunRequest{
		RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation, Outcome: "completed",
	}); err != nil {
		t.Fatal(err)
	}

	cmp, err := f.runs.CompareRuns(ctx, f.ws, f.owner, run1, run2)
	if err != nil {
		t.Fatalf("compare runs: %v", err)
	}
	if cmp.Left.DurationMS != 10000 || cmp.Right.DurationMS != 25000 || cmp.Deltas.DurationMS != 15000 ||
		cmp.Deltas.TotalTokens != 500 || cmp.Deltas.CostUSD == nil || *cmp.Deltas.CostUSD < 0.14 || *cmp.Deltas.CostUSD > 0.16 ||
		cmp.Left.ErrorCount != 1 || cmp.Right.ErrorCount != 0 ||
		cmp.Left.FinalText != "Left final answer" || cmp.Right.FinalText != "Right final answer" {
		t.Fatalf("unexpected compare KPIs: %+v", cmp)
	}
	if cmp.Left.Evidence == nil || *cmp.Left.Evidence != service.RunEvidenceSelfReported {
		t.Fatalf("compare evidence = %v, want self_reported", cmp.Left.Evidence)
	}
	// Verify tool diff: same(read_file), added/removed(edit_file, grep), same(run_tests).
	if len(cmp.ToolDiff) != 4 || cmp.ToolDiff[0].Op != "same" || cmp.ToolDiff[0].Tool != "read_file" ||
		cmp.ToolDiff[3].Op != "same" || cmp.ToolDiff[3].Tool != "run_tests" {
		t.Fatalf("unexpected tool_diff: %+v", cmp.ToolDiff)
	}

	// Private chat run isolation: owner can compare, other admin gets ErrRunNotFound.
	chats := service.NewChatService(f.pool, f.q, statusClock, f.runs)
	privChat, err := chats.Create(ctx, f.ws, f.owner, service.CreateChatInput{
		AgentID: f.agent, Title: "Secret chat", Visibility: service.ChatVisibilityPrivate,
	})
	if err != nil {
		t.Fatal(err)
	}
	sent, err := chats.SendMessage(ctx, f.ws, f.owner, privChat.ID, service.SendChatMessageInput{Body: "Private prompt"})
	if err != nil || sent.Run == nil {
		t.Fatalf("send private chat: %+v, %v", sent, err)
	}
	if _, err := f.runs.CompareRuns(ctx, f.ws, f.owner, sent.Run.ID, run1); err != nil {
		t.Fatalf("owner compare private chat run failed: %v", err)
	}
	if _, err := f.runs.CompareRuns(ctx, f.ws, otherUser, sent.Run.ID, run1); !errors.Is(err, service.ErrRunNotFound) {
		t.Fatalf("other user compare private chat run = %v, want ErrRunNotFound", err)
	}
}

type captureEventPublisher struct {
	events []service.Event
}

func (c *captureEventPublisher) Publish(ev service.Event) {
	c.events = append(c.events, ev)
}

func TestV080ChatSynthesisAndAtomicIssueBundleWithPrivateIsolation(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	pub := &captureEventPublisher{}
	f.issues.SetPublisher(pub)
	chats := service.NewChatService(f.pool, f.q, statusClock, f.runs)

	otherUser := createWorkspaceUser(t, f.q, "colleague@example.com")
	testutil.AddWorkspaceMember(t, f.pool, f.ws, otherUser, "admin")

	privChat, err := chats.Create(ctx, f.ws, f.owner, service.CreateChatInput{
		AgentID: f.agent, Title: "Private Planning", Visibility: service.ChatVisibilityPrivate,
	})
	if err != nil {
		t.Fatal(err)
	}
	sent, err := chats.SendMessage(ctx, f.ws, f.owner, privChat.ID, service.SendChatMessageInput{
		Body: "Let's plan a billing export feature with CSV and PDF support.",
	})
	if err != nil || sent.Run == nil {
		t.Fatalf("send chat message: %+v, %v", sent, err)
	}
	// Complete the chat run with structured assistant reply containing heading, AC checkboxes, and numbered steps.
	bundle, err := f.runs.Claim(ctx, f.ws, f.owner, f.claim)
	if err != nil || bundle == nil {
		t.Fatalf("claim chat run: %v", err)
	}
	assistantText := strings.Join([]string{
		"# Build Billing Export Pipeline",
		"",
		"## Plan",
		"1. Add export schema: define CSV and PDF serialization formats",
		"2. Implement HTTP endpoint: stream export files (after step 1)",
		"3. Verify integration tests: add race-safe regression tests (depends on step 2)",
		"",
		"## Acceptance Criteria",
		"- [ ] Exports CSV with UTF-8 BOM",
		"- [ ] Enforces workspace scoping on every query",
	}, "\n")
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, bundle.Run.ID, protocol.FinishRunRequest{
		RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation, Outcome: "completed", FinalText: assistantText,
	}); err != nil {
		t.Fatal(err)
	}

	// Non-owner cannot synthesize a private chat.
	if _, err := chats.SynthesizeDraft(ctx, f.ws, otherUser, privChat.ID, service.SynthesizeChatDraftInput{}); !errors.Is(err, service.ErrChatNotFound) {
		t.Fatalf("non-owner synthesize = %v, want ErrChatNotFound", err)
	}

	// Owner synthesizes draft from all recent turns.
	draft, err := chats.SynthesizeDraft(ctx, f.ws, f.owner, privChat.ID, service.SynthesizeChatDraftInput{})
	if err != nil {
		t.Fatalf("synthesize draft: %v", err)
	}
	if draft.Title != "Build Billing Export Pipeline" ||
		len(draft.SourceMessageIDs) != 2 ||
		!strings.Contains(draft.AcceptanceCriteria, "Exports CSV with UTF-8 BOM") ||
		len(draft.SuggestedSubtasks) != 3 ||
		len(draft.SuggestedSubtasks[1].DependsOnIndices) != 1 || draft.SuggestedSubtasks[1].DependsOnIndices[0] != 0 ||
		len(draft.SuggestedSubtasks[2].DependsOnIndices) != 1 || draft.SuggestedSubtasks[2].DependsOnIndices[0] != 1 {
		t.Fatalf("unexpected synthesized draft: %+v", draft)
	}

	// Reject cyclic subtask dependencies.
	if _, err := f.issues.PublishIssueBundle(ctx, f.ws, f.owner, privChat.ID, service.PublishIssueBundleInput{
		SourceMessageID: sent.Message.ID,
		Title:           "Cyclic",
		Subtasks: []service.BundleSubtaskInput{
			{Title: "A", DependsOnIndices: []int{1}},
			{Title: "B", DependsOnIndices: []int{0}},
		},
	}); err == nil {
		t.Fatal("expected validation error for cyclic subtask dependencies")
	}

	// Non-owner cannot publish from a private chat.
	if _, err := f.issues.PublishIssueBundle(ctx, f.ws, otherUser, privChat.ID, service.PublishIssueBundleInput{
		SourceMessageID: sent.Message.ID,
		Title:           "Stolen",
	}); !errors.Is(err, service.ErrChatNotFound) {
		t.Fatalf("non-owner publish bundle = %v, want ErrChatNotFound", err)
	}

	// Publish atomic bundle with parent + 3 subtasks + 2 dependencies.
	pub.events = nil
	published, err := f.issues.PublishIssueBundle(ctx, f.ws, f.owner, privChat.ID, service.PublishIssueBundleInput{
		SourceMessageID:    sent.Message.ID,
		Title:              draft.Title,
		Description:        draft.Description,
		AcceptanceCriteria: draft.AcceptanceCriteria,
		Priority:           "high",
		AssigneeType:       service.ActorAgent,
		AssigneeID:         &f.agent,
		Subtasks: []service.BundleSubtaskInput{
			{Title: draft.SuggestedSubtasks[0].Title, Description: draft.SuggestedSubtasks[0].Description},
			{Title: draft.SuggestedSubtasks[1].Title, Description: draft.SuggestedSubtasks[1].Description, DependsOnIndices: []int{0}},
			{Title: draft.SuggestedSubtasks[2].Title, Description: draft.SuggestedSubtasks[2].Description, DependsOnIndices: []int{1}},
		},
	})
	if err != nil {
		t.Fatalf("publish issue bundle: %v", err)
	}
	if published.Parent.Title != draft.Title || len(published.Subtasks) != 3 || published.DependenciesCreated != 2 {
		t.Fatalf("unexpected bundle result: %+v", published)
	}

	// Verify receipt was written on source message.
	receipt, err := chats.IssueReceipt(ctx, f.ws, f.owner, privChat.ID, sent.Message.ID)
	if err != nil || receipt.IssueID == nil || *receipt.IssueID != published.Parent.ID {
		t.Fatalf("chat receipt = %+v, %v", receipt, err)
	}

	// Verify private-chat isolation: public issue events have zero chat provenance,
	// and chat_message:changed event is scoped strictly to owner!
	sawPrivateReceiptEvent := false
	for _, ev := range pub.events {
		if ev.Type == service.EventChatMessageChanged {
			if ev.Shared || ev.UserID == nil || *ev.UserID != f.owner {
				t.Fatalf("private chat receipt event leaked audience: shared=%v user=%v", ev.Shared, ev.UserID)
			}
			sawPrivateReceiptEvent = true
			continue
		}
		raw, _ := json.Marshal(ev.Value)
		if strings.Contains(string(raw), privChat.ID.String()) || strings.Contains(string(raw), sent.Message.ID.String()) {
			t.Fatalf("public event %s leaked private chat provenance: %s", ev.Type, string(raw))
		}
	}
	if !sawPrivateReceiptEvent {
		t.Fatal("expected owner-scoped EventChatMessageChanged for private chat receipt")
	}
}

func TestV080QAFinding4RebindAgentClaimsOrdinaryQueuedRun(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	rtSvc := service.NewRuntimeService(f.pool, f.q, statusClock)

	regRuntime := func(machineID string) service.Runtime {
		t.Helper()
		in := runtimeInput()
		in.MachineID = machineID
		in.MachineName = machineID
		res, err := rtSvc.Register(ctx, f.ws, f.owner, in)
		if err != nil {
			t.Fatalf("register %s: %v", machineID, err)
		}
		return res.Runtimes[0]
	}
	rtNew := regRuntime("rebind-new-rt")
	rtFallback := regRuntime("rebind-fallback-rt")

	routes := []service.FallbackRoute{
		{RuntimeID: rtFallback.ID, Model: "fb-model", OnErrors: []string{"quota_exceeded"}},
	}
	if _, err := f.agents.Update(ctx, f.ws, f.agent, service.AgentInput{FallbackRoutes: &routes}); err != nil {
		t.Fatal(err)
	}

	// Create issue1 with an ordinary queued run (route_index = 0) initially stamped with primary rt1.
	issue1 := f.createRunIssue(t, "in_progress")
	ordinaryRunID := f.seedRun(t, issue1.ID)

	// Create issue2 with a routed failover run (route_index = 1) pinned to rtFallback.
	issue2 := f.createRunIssue(t, "in_progress")
	failSourceID := f.seedRun(t, issue2.ID)
	// Claim failSource on primary (claim ordinary first? Let's claim by ensuring failSource is claimed).
	b1, err := f.runs.Claim(ctx, f.ws, f.owner, f.claim)
	if err != nil || b1 == nil {
		t.Fatalf("claim first run = %v, %v", b1, err)
	}
	if b1.Run.ID == ordinaryRunID {
		// Swap roles so ordinaryRunID remains queued while the other fails over.
		ordinaryRunID, failSourceID = failSourceID, b1.Run.ID
	}
	fin, err := f.runs.FinishRun(ctx, f.ws, f.owner, failSourceID, protocol.FinishRunRequest{
		RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation,
		Outcome: "failed", FailureKind: "permanent", FailureCode: "quota_exceeded",
	})
	if err != nil || fin.RetryRunID == nil {
		t.Fatalf("trigger failover = %+v, %v", fin, err)
	}
	failoverRunID := *fin.RetryRunID

	// Rebind agent from primary rt1 to rtNew while ordinaryRunID is queued!
	if _, err := f.agents.Update(ctx, f.ws, f.agent, service.AgentInput{
		RuntimeID: new(pgconv.UUID(rtNew.ID)),
	}); err != nil {
		t.Fatalf("rebind agent: %v", err)
	}

	// Old primary runtime must NOT claim ordinaryRunID.
	if b, err := f.runs.Claim(ctx, f.ws, f.owner, f.claim); err != nil || b != nil {
		t.Fatalf("old primary runtime unexpectedly claimed run: %+v, %v", b, err)
	}

	// New bound runtime MUST claim ordinaryRunID (and NOT steal failoverRunID).
	bNew, err := f.runs.Claim(ctx, f.ws, f.owner, protocol.ClaimRequest{RuntimeID: rtNew.ID, Generation: rtNew.Generation})
	if err != nil || bNew == nil || bNew.Run.ID != ordinaryRunID {
		t.Fatalf("new runtime claim = %+v, %v, want %s", bNew, err, ordinaryRunID)
	}
	// A second claim on rtNew must NOT steal failoverRunID pinned to rtFallback.
	if bSteal, err := f.runs.Claim(ctx, f.ws, f.owner, protocol.ClaimRequest{RuntimeID: rtNew.ID, Generation: rtNew.Generation}); err != nil || bSteal != nil {
		t.Fatalf("rtNew unexpectedly stole failover run: %+v, %v", bSteal, err)
	}

	// rtFallback claims failoverRunID cleanly!
	bFB, err := f.runs.Claim(ctx, f.ws, f.owner, protocol.ClaimRequest{RuntimeID: rtFallback.ID, Generation: rtFallback.Generation})
	if err != nil || bFB == nil || bFB.Run.ID != failoverRunID {
		t.Fatalf("fallback runtime claim = %+v, %v, want %s", bFB, err, failoverRunID)
	}
}

func TestV080QAFinding5DeleteAndOfflineFallbackRuntimeRecoversQueuedRoutedRuns(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	now := statusClock()
	f.runs.Inbox = service.NewInboxService(f.pool, f.q, statusClock)

	rtSvc := service.NewRuntimeService(f.pool, f.q, statusClock)
	rtSvc.Runs = f.runs
	regRuntime := func(machineID string) service.Runtime {
		t.Helper()
		in := runtimeInput()
		in.MachineID = machineID
		in.MachineName = machineID
		res, err := rtSvc.Register(ctx, f.ws, f.owner, in)
		if err != nil {
			t.Fatalf("register %s: %v", machineID, err)
		}
		return res.Runtimes[0]
	}

	// Part A: Deleting offline hop1 advances queued failover run to online hop2!
	rtHop1 := regRuntime("del-hop-1")
	rtHop2 := regRuntime("del-hop-2")
	routes := []service.FallbackRoute{
		{RuntimeID: rtHop1.ID, Model: "hop1-model", OnErrors: []string{"quota_exceeded"}},
		{RuntimeID: rtHop2.ID, Model: "hop2-model", OnErrors: []string{"quota_exceeded"}},
	}
	if _, err := f.agents.Update(ctx, f.ws, f.agent, service.AgentInput{FallbackRoutes: &routes}); err != nil {
		t.Fatal(err)
	}

	issueA := f.createRunIssue(t, "in_progress")
	runA := f.seedRun(t, issueA.ID)
	if b, err := f.runs.Claim(ctx, f.ws, f.owner, f.claim); err != nil || b == nil || b.Run.ID != runA {
		t.Fatalf("claim runA = %v, %v", b, err)
	}
	finA, err := f.runs.FinishRun(ctx, f.ws, f.owner, runA, protocol.FinishRunRequest{
		RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation,
		Outcome: "failed", FailureKind: "permanent", FailureCode: "quota_exceeded",
	})
	if err != nil || finA.RetryRunID == nil {
		t.Fatalf("failover A = %+v, %v", finA, err)
	}
	hop1RunID := *finA.RetryRunID

	// Mark rtHop1 offline and delete it while hop1RunID is still queued.
	if _, err := f.pool.Exec(ctx, `UPDATE runtimes SET last_heartbeat_at = $1 WHERE workspace_id = $2 AND id = $3`,
		now.Add(-5*time.Minute), f.ws, rtHop1.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := rtSvc.Delete(ctx, f.ws, rtHop1.ID); err != nil {
		t.Fatalf("delete rtHop1: %v", err)
	}
	hop1After, err := f.q.GetRun(ctx, db.GetRunParams{WorkspaceID: f.ws, ID: hop1RunID})
	if err != nil {
		t.Fatal(err)
	}
	if hop1After.Status != "failed" || hop1After.FailureKind != "permanent" || !strings.Contains(hop1After.FailureMessage, "offline") {
		t.Fatalf("hop1 after delete = status:%s kind:%s msg:%q", hop1After.Status, hop1After.FailureKind, hop1After.FailureMessage)
	}
	// Hop 2 should be queued and claimable by rtHop2!
	bHop2, err := f.runs.Claim(ctx, f.ws, f.owner, protocol.ClaimRequest{RuntimeID: rtHop2.ID, Generation: rtHop2.Generation})
	if err != nil || bHop2 == nil || bHop2.Run.RouteIndex != 2 || bHop2.Run.RouteReason != "runtime_offline" || bHop2.Agent.Model != "hop2-model" {
		t.Fatalf("claim advanced hop2 = %+v, %v", bHop2, err)
	}
	// Complete hop2 cleanly so it doesn't interfere with Part B.
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, bHop2.Run.ID, protocol.FinishRunRequest{
		RuntimeID: rtHop2.ID, Generation: rtHop2.Generation, Outcome: "completed",
	}); err != nil {
		t.Fatal(err)
	}

	// Part B: Deleting offline hop1 when NO online fallback remains cleanly fails run and rolls issue to todo!
	rtSolo := regRuntime("del-solo-hop")
	soloRoutes := []service.FallbackRoute{
		{RuntimeID: rtSolo.ID, Model: "solo-model", OnErrors: []string{"quota_exceeded"}},
	}
	if _, err := f.agents.Update(ctx, f.ws, f.agent, service.AgentInput{FallbackRoutes: &soloRoutes}); err != nil {
		t.Fatal(err)
	}
	issueB := f.createRunIssue(t, "in_progress")
	runB := f.seedRun(t, issueB.ID)
	if b, err := f.runs.Claim(ctx, f.ws, f.owner, f.claim); err != nil || b == nil || b.Run.ID != runB {
		t.Fatalf("claim runB = %v, %v", b, err)
	}
	finB, err := f.runs.FinishRun(ctx, f.ws, f.owner, runB, protocol.FinishRunRequest{
		RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation,
		Outcome: "failed", FailureKind: "permanent", FailureCode: "quota_exceeded",
	})
	if err != nil || finB.RetryRunID == nil {
		t.Fatalf("failover B = %+v, %v", finB, err)
	}
	soloRunID := *finB.RetryRunID
	if _, err := f.pool.Exec(ctx, `UPDATE runtimes SET last_heartbeat_at = $1 WHERE workspace_id = $2 AND id = $3`,
		now.Add(-5*time.Minute), f.ws, rtSolo.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := rtSvc.Delete(ctx, f.ws, rtSolo.ID); err != nil {
		t.Fatalf("delete rtSolo: %v", err)
	}
	soloAfter, err := f.q.GetRun(ctx, db.GetRunParams{WorkspaceID: f.ws, ID: soloRunID})
	if err != nil || soloAfter.Status != "failed" || soloAfter.FailureKind != "permanent" {
		t.Fatalf("solo failover after delete = %+v, %v", soloAfter, err)
	}
	issueBAfter, err := f.issues.Get(ctx, f.ws, issueB.ID.String())
	if err != nil || issueBAfter.StatusKey != "todo" {
		t.Fatalf("issueB status after exhausted fallback delete = %q (err=%v), want todo", issueBAfter.StatusKey, err)
	}

	// Part C: RunSweeper detects queued routed run targeting an offline runtime (past grace) and advances it!
	rtOff := regRuntime("sweep-offline-hop1")
	rtOn := regRuntime("sweep-online-hop2")
	sweepRoutes := []service.FallbackRoute{
		{RuntimeID: rtOff.ID, Model: "sweep-hop1", OnErrors: []string{"quota_exceeded"}},
		{RuntimeID: rtOn.ID, Model: "sweep-hop2", OnErrors: []string{"runtime_offline"}},
	}
	if _, err := f.agents.Update(ctx, f.ws, f.agent, service.AgentInput{FallbackRoutes: &sweepRoutes}); err != nil {
		t.Fatal(err)
	}
	issueC := f.createRunIssue(t, "in_progress")
	runC := f.seedRun(t, issueC.ID)
	if b, err := f.runs.Claim(ctx, f.ws, f.owner, f.claim); err != nil || b == nil || b.Run.ID != runC {
		t.Fatalf("claim runC = %v, %v", b, err)
	}
	finC, err := f.runs.FinishRun(ctx, f.ws, f.owner, runC, protocol.FinishRunRequest{
		RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation,
		Outcome: "failed", FailureKind: "permanent", FailureCode: "quota_exceeded",
	})
	if err != nil || finC.RetryRunID == nil {
		t.Fatalf("failover C = %+v, %v", finC, err)
	}
	strandedID := *finC.RetryRunID

	// Put rtOff offline; keep strandedID created_at at `now` -> grace period must keep it queued!
	if _, err := f.pool.Exec(ctx, `UPDATE runtimes SET last_heartbeat_at = $1 WHERE workspace_id = $2 AND id = $3`,
		now.Add(-5*time.Minute), f.ws, rtOff.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.runs.RecoverStrandedFailoverRun(ctx, f.ws, strandedID, time.Minute); err != nil {
		t.Fatalf("recover within grace: %v", err)
	}
	stillQueued, err := f.q.GetRun(ctx, db.GetRunParams{WorkspaceID: f.ws, ID: strandedID})
	if err != nil || stillQueued.Status != "queued" {
		t.Fatalf("expected run within grace to stay queued, got %+v, %v", stillQueued, err)
	}

	// Age strandedID past grace cutoff and start RunSweeper!
	if _, err := f.pool.Exec(ctx, `UPDATE runs SET created_at = $1 WHERE workspace_id = $2 AND id = $3`,
		now.Add(-5*time.Minute), f.ws, strandedID); err != nil {
		t.Fatal(err)
	}
	sweeper := service.NewRunSweeper(f.runs, rtSvc, nil, 10*time.Millisecond, 0)
	sweepCtx, cancel := context.WithCancel(t.Context())
	done := sweeper.Start(sweepCtx)
	t.Cleanup(func() {
		cancel()
		<-done
	})

	deadline := time.Now().Add(3 * time.Second)
	for {
		row, err := f.q.GetRun(ctx, db.GetRunParams{WorkspaceID: f.ws, ID: strandedID})
		if err != nil {
			t.Fatal(err)
		}
		if row.Status == "failed" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("sweeper did not recover stranded offline failover run %s (status=%s)", strandedID, row.Status)
		}
		time.Sleep(15 * time.Millisecond)
	}
	bSwept, err := f.runs.Claim(ctx, f.ws, f.owner, protocol.ClaimRequest{RuntimeID: rtOn.ID, Generation: rtOn.Generation})
	if err != nil || bSwept == nil || bSwept.Run.RouteIndex != 2 || bSwept.Run.RouteReason != "runtime_offline" {
		t.Fatalf("expected sweeper to advance to rtOn hop 2, got %+v, %v", bSwept, err)
	}

	// Part D: Sweeper also immediately cleans up any queued routed run with NULL runtime_id even with fresh created_at!
	issueD := f.createRunIssue(t, "in_progress")
	nullHop, err := f.q.EnqueueFailoverRun(ctx, db.EnqueueFailoverRunParams{
		WorkspaceID: f.ws, IssueID: pgconv.UUID(issueD.ID), AgentID: f.agent,
		TriggerKind: "failover", TriggeredByType: service.ActorMember, TriggeredByID: f.owner,
		Attempt: 2, RouteIndex: 2, RouteReason: "quota_exceeded", RunMode: "rpc",
		TriggerContext: []byte("{}"), CreatedAt: now,
	})
	if err != nil {
		t.Fatal(err)
	}
	deadlineD := time.Now().Add(3 * time.Second)
	for {
		row, err := f.q.GetRun(ctx, db.GetRunParams{WorkspaceID: f.ws, ID: nullHop.ID})
		if err != nil {
			t.Fatal(err)
		}
		if row.Status == "failed" {
			if row.FailureKind != "permanent" || !strings.Contains(row.FailureMessage, "offline") {
				t.Fatalf("null runtime_id failover failure = %q %q", row.FailureKind, row.FailureMessage)
			}
			break
		}
		if time.Now().After(deadlineD) {
			t.Fatalf("sweeper did not fail NULL-runtime routed run %s (status=%s)", nullHop.ID, row.Status)
		}
		time.Sleep(15 * time.Millisecond)
	}
}

func TestV080QAFinding6ParallelReviewSynthesisWaitsForFallbackReviewer(t *testing.T) {
	t.Parallel()
	f := newMultiAgentSquadFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)

	// Register backup runtimes for rev1's 2-hop fallback chain.
	regBackup := func(machine string) service.Runtime {
		t.Helper()
		in := runtimeInput()
		in.MachineID = machine
		in.MachineName = machine
		res, err := f.runtimes.Register(ctx, f.ws, f.owner, in)
		if err != nil {
			t.Fatal(err)
		}
		return res.Runtimes[0]
	}
	rtHop1 := regBackup("parallel-fb-hop1")
	rtHop2 := regBackup("parallel-fb-hop2")

	leader := f.createBoundAgent(t, "Parallel Synth Lead")
	rev1 := f.createBoundAgent(t, "Parallel Rev 1")
	rev2 := f.createBoundAgent(t, "Parallel Rev 2")

	routes := []service.FallbackRoute{
		{RuntimeID: rtHop1.ID, Model: "rev1-fb1", OnErrors: []string{"quota_exceeded"}},
		{RuntimeID: rtHop2.ID, Model: "rev1-fb2", OnErrors: []string{"quota_exceeded"}},
	}
	if _, err := f.agents.Update(ctx, f.ws, rev1.ID, service.AgentInput{FallbackRoutes: &routes}); err != nil {
		t.Fatal(err)
	}

	mode := "parallel_review"
	squad, err := f.squads.Create(ctx, f.ws, f.owner, service.SquadInput{
		Name:          new("Failover Council"),
		Mode:          &mode,
		LeaderAgentID: &leader.ID,
		Members: &[]service.SquadMemberInput{
			{MemberType: service.ActorAgent, MemberID: leader.ID, Role: "Lead"},
			{MemberType: service.ActorAgent, MemberID: rev1.ID, Role: "Rev1"},
			{MemberType: service.ActorAgent, MemberID: rev2.ID, Role: "Rev2"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	status := "in_progress"
	issue, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
		Title:       new("Audit failover synthesis"),
		StatusKey:   &status,
		SetAssignee: true,
		Assignee:    &service.Actor{Type: service.ActorSquad, ID: squad.ID},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Claim both parallel runs on primary runtime.
	b1 := f.claimByRunID(t, uuid.Nil)
	b2 := f.claimByRunID(t, uuid.Nil)
	var rev1Run, rev2Run *protocol.RunExecutionBundle
	if b1.Run.AgentID == rev1.ID {
		rev1Run, rev2Run = b1, b2
	} else {
		rev1Run, rev2Run = b2, b1
	}

	// Reviewer 1 fails with quota_exceeded -> enqueues failover hop 1 on rtHop1.
	finRev1, err := f.runs.FinishRun(ctx, f.ws, f.owner, rev1Run.Run.ID, protocol.FinishRunRequest{
		RuntimeID: f.runtime.ID, Generation: f.runtime.Generation,
		Outcome: "failed", FailureKind: "permanent", FailureCode: "quota_exceeded",
	})
	if err != nil || finRev1.RetryRunID == nil {
		t.Fatalf("rev1 failover = %+v, %v", finRev1, err)
	}

	// Reviewer 2 completes while rev1's failover hop 1 is STILL queued!
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, rev2Run.Run.ID, protocol.FinishRunRequest{
		RuntimeID: f.runtime.ID, Generation: f.runtime.Generation, Outcome: "completed",
	}); err != nil {
		t.Fatal(err)
	}

	hasSynth := func() bool {
		runs, _, err := f.runs.List(ctx, f.ws, service.RunListInput{IssueRef: issue.Identifier})
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range runs {
			if r.TriggerKind == "squad_synthesis" {
				return true
			}
		}
		return false
	}

	// Synthesis MUST NOT start before rev1's fallback reviewer finishes!
	if hasSynth() {
		t.Fatal("squad_synthesis started prematurely while rev1 failover hop 1 is still queued")
	}

	// Claim hop 1 on rtHop1 and fail it -> enqueues hop 2 on rtHop2 -> STILL no synthesis!
	bHop1, err := f.runs.Claim(ctx, f.ws, f.owner, protocol.ClaimRequest{RuntimeID: rtHop1.ID, Generation: rtHop1.Generation})
	if err != nil || bHop1 == nil || bHop1.Run.ID != *finRev1.RetryRunID {
		t.Fatalf("claim hop1 = %+v, %v", bHop1, err)
	}
	finHop1, err := f.runs.FinishRun(ctx, f.ws, f.owner, bHop1.Run.ID, protocol.FinishRunRequest{
		RuntimeID: rtHop1.ID, Generation: rtHop1.Generation,
		Outcome: "failed", FailureKind: "permanent", FailureCode: "quota_exceeded",
	})
	if err != nil || finHop1.RetryRunID == nil {
		t.Fatalf("hop1 failover = %+v, %v", finHop1, err)
	}
	if hasSynth() {
		t.Fatal("squad_synthesis started prematurely while rev1 failover hop 2 is still queued")
	}

	// Claim and complete hop 2 -> NOW squad_synthesis MUST be enqueued!
	bHop2, err := f.runs.Claim(ctx, f.ws, f.owner, protocol.ClaimRequest{RuntimeID: rtHop2.ID, Generation: rtHop2.Generation})
	if err != nil || bHop2 == nil || bHop2.Run.ID != *finHop1.RetryRunID {
		t.Fatalf("claim hop2 = %+v, %v", bHop2, err)
	}
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, bHop2.Run.ID, protocol.FinishRunRequest{
		RuntimeID: rtHop2.ID, Generation: rtHop2.Generation, Outcome: "completed",
	}); err != nil {
		t.Fatal(err)
	}
	if !hasSynth() {
		t.Fatal("expected squad_synthesis to be enqueued once rev1 failover hop 2 completed")
	}
}

func TestV080QAFinding7FailoverValidationUsesEffectiveModels(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	rtSvc := service.NewRuntimeService(f.pool, f.q, statusClock)
	in := runtimeInput()
	in.MachineID = "eff-model-rt2"
	in.MachineName = "eff-model-rt2"
	reg2, err := rtSvc.Register(ctx, f.ws, f.owner, in)
	if err != nil {
		t.Fatal(err)
	}
	rt2 := reg2.Runtimes[0]

	// Set agent primary model to "model-primary".
	if _, err := f.agents.Update(ctx, f.ws, f.agent, service.AgentInput{Model: new("model-primary")}); err != nil {
		t.Fatal(err)
	}

	// 1) Self-duplicate via blank hop model (inherits "model-primary") on primary runtime MUST fail.
	blankSelf := []service.FallbackRoute{
		{RuntimeID: f.claim.RuntimeID, Model: "", OnErrors: []string{"quota_exceeded"}},
	}
	if _, err := f.agents.Update(ctx, f.ws, f.agent, service.AgentInput{FallbackRoutes: &blankSelf}); err == nil {
		t.Fatal("expected validation error when blank fallback model inherits primary model on primary runtime")
	}

	// 2) Same runtime with DIFFERENT explicit model is allowed.
	diffModelSameRT := []service.FallbackRoute{
		{RuntimeID: f.claim.RuntimeID, Model: "model-secondary", OnErrors: []string{"quota_exceeded"}},
	}
	if _, err := f.agents.Update(ctx, f.ws, f.agent, service.AgentInput{FallbackRoutes: &diffModelSameRT}); err != nil {
		t.Fatalf("expected same runtime with different model to succeed, got %v", err)
	}

	// 3) Inter-hop duplicate via blank model + explicit primary model on same backup runtime MUST fail.
	interHopDup := []service.FallbackRoute{
		{RuntimeID: rt2.ID, Model: "", OnErrors: []string{"quota_exceeded"}},
		{RuntimeID: rt2.ID, Model: "model-primary", OnErrors: []string{"auth_failed"}},
	}
	if _, err := f.agents.Update(ctx, f.ws, f.agent, service.AgentInput{FallbackRoutes: &interHopDup}); err == nil {
		t.Fatal("expected validation error for inter-hop effective model duplicate (blank + explicit primary)")
	}

	// 4) Inter-hop effective duplicate MUST also be rejected even when primary runtime is unbound.
	unboundAgent, err := f.agents.Create(ctx, f.ws, f.owner, service.AgentInput{
		Name:           new("Unbound Validated Agent"),
		Model:          new("model-primary"),
		FallbackRoutes: &interHopDup,
	})
	if err == nil {
		t.Fatalf("expected validation error for unbound agent with inter-hop effective model duplicate, got %+v", unboundAgent)
	}

	// 5) Updating agent's primary model so existing blank hop collides with another hop MUST fail.
	validTwoHops := []service.FallbackRoute{
		{RuntimeID: rt2.ID, Model: "", OnErrors: []string{"quota_exceeded"}},
		{RuntimeID: rt2.ID, Model: "model-alt", OnErrors: []string{"auth_failed"}},
	}
	if _, err := f.agents.Update(ctx, f.ws, f.agent, service.AgentInput{FallbackRoutes: &validTwoHops}); err != nil {
		t.Fatalf("set distinct hops: %v", err)
	}
	if _, err := f.agents.Update(ctx, f.ws, f.agent, service.AgentInput{Model: new("model-alt")}); err == nil {
		t.Fatal("expected validation error when updating primary model causes blank hop to collide with model-alt hop")
	}
}

func TestV080QAFinding8ReviewDiffSnapshotPinningAndCommentAlignment(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	t0 := statusClock()
	cur := t0
	clock := func() time.Time { return cur }
	f.runs = service.NewRunService(f.pool, f.q, clock)
	f.issues = service.NewIssueService(f.pool, f.q, clock, f.statuses, &service.IssueDeleteHooks{RunService: f.runs})
	comments := service.NewCommentService(f.pool, f.q, clock, service.CommentHooks{})
	comments.Runs = f.runs

	flow := workflowInput("Pinned Diff Flow", "in_progress", "in_review")
	for i := range flow.Steps {
		if flow.Steps[i].StatusKey == "in_progress" {
			flow.Steps[i].Handler = service.StepHandler{Type: service.ActorAgent, ID: &f.agent}
		}
		if flow.Steps[i].StatusKey == "in_review" {
			flow.Steps[i].RequiresReview = true
			flow.Steps[i].BackStatusKey = new("in_progress")
			flow.Steps[i].Handler = service.StepHandler{Type: service.ActorMember, ID: &f.owner}
		}
	}
	wf := f.create(t, flow)
	projects := service.NewProjectService(f.pool, f.q, clock, nil)
	proj, err := projects.Create(ctx, f.ws, f.owner, service.ProjectInput{Name: new("Snapshot Proj")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.SwitchProjectWorkflow(ctx, f.ws, proj.ID, "owner", &wf.ID, nil); err != nil {
		t.Fatal(err)
	}

	// Scenario A: Round with SourceRunID valid where source run has NO diff must NOT substitute an earlier run's diff!
	issueA, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
		Title: new("SourceRunID pinning"), StatusKey: new("in_progress"), ProjectID: new(pgconv.UUID(proj.ID)),
	})
	if err != nil {
		t.Fatal(err)
	}
	bA1, err := f.runs.Claim(ctx, f.ws, f.owner, f.claim)
	if err != nil || bA1 == nil {
		t.Fatalf("claim A1 = %v, %v", bA1, err)
	}
	if _, err := f.runs.UploadDiff(ctx, f.ws, f.owner, bA1.Run.ID, protocol.UploadRunDiffRequest{
		RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation,
		Files: []protocol.RunDiffFile{{Path: "old.go", Status: "M", Additions: 1}}, PatchText: "+old\n",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, bA1.Run.ID, protocol.FinishRunRequest{
		RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation, Outcome: "completed",
	}); err != nil {
		t.Fatal(err)
	}

	// Run 2 on issueA does NOT upload a diff, posts a delivery comment tied to run2, and moves to review!
	cur = t0.Add(10 * time.Second)
	runA2ID := f.seedRun(t, issueA.ID)
	bA2, err := f.runs.Claim(ctx, f.ws, f.owner, f.claim)
	if err != nil || bA2 == nil || bA2.Run.ID != runA2ID {
		t.Fatalf("claim A2 = %v, %v", bA2, err)
	}
	if _, err := f.runs.StartRun(ctx, f.ws, f.owner, bA2.Run.ID, protocol.StartRunRequest{
		RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation,
	}); err != nil {
		t.Fatal(err)
	}
	principalA2, err := f.runs.AuthenticateRunToken(ctx, bA2.RunToken)
	if err != nil {
		t.Fatal(err)
	}
	runA2Ctx := service.WithRunPrincipal(t.Context(), principalA2, bA2.RunToken)
	if _, err := comments.Create(runA2Ctx, f.ws, issueA.Identifier, service.Actor{Type: service.ActorAgent, ID: f.agent}, service.CreateCommentInput{Body: "Delivery without code diff"}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.issues.Move(runA2Ctx, f.ws, issueA.Identifier, service.IssueMoveInput{StatusKey: "in_review"}); err != nil {
		t.Fatalf("submit review from runA2: %v", err)
	}
	revsA, err := f.issues.Reviews(ctx, f.ws, issueA.Identifier)
	if err != nil || len(revsA) != 1 || !revsA[0].SourceRunID.Valid || revsA[0].SourceRunID.Bytes != runA2ID {
		t.Fatalf("unexpected reviews A: %+v, %v", revsA, err)
	}
	diffA, err := f.issues.GetReviewDiff(ctx, f.ws, issueA.Identifier, revsA[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if diffA.Diff != nil || diffA.RunID == nil || *diffA.RunID != runA2ID {
		t.Fatalf("expected Diff=nil and RunID=%s when source run has no diff, got diff=%+v runID=%v", runA2ID, diffA.Diff, diffA.RunID)
	}
	lcA, err := f.issues.CreateReviewLineComment(ctx, f.ws, issueA.Identifier, revsA[0].ID, service.CreateReviewLineCommentInput{
		FilePath: "notes.md", LineSide: "new", LineNumber: 1, Body: "Check note",
	})
	if err != nil || lcA.RunID != runA2ID {
		t.Fatalf("line comment run_id = %v (err=%v), want %s", lcA.RunID, err, runA2ID)
	}
	// Finish runA2 cleanly.
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, bA2.Run.ID, protocol.FinishRunRequest{
		RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation, Outcome: "completed",
	}); err != nil {
		t.Fatal(err)
	}

	// Scenario B: Round without SourceRunID pins diff to <= round.SubmittedAt so later runs never mutate it!
	cur = t0.Add(20 * time.Second)
	issueB, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
		Title: new("Timestamp pinning"), StatusKey: new("in_progress"), ProjectID: new(pgconv.UUID(proj.ID)),
	})
	if err != nil {
		t.Fatal(err)
	}
	bB1, err := f.runs.Claim(ctx, f.ws, f.owner, f.claim)
	if err != nil || bB1 == nil {
		t.Fatalf("claim B1 = %v, %v", bB1, err)
	}
	if _, err := f.runs.UploadDiff(ctx, f.ws, f.owner, bB1.Run.ID, protocol.UploadRunDiffRequest{
		RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation,
		Files: []protocol.RunDiffFile{{Path: "v1.go", Status: "M", Additions: 1}}, PatchText: "+v1\n",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, bB1.Run.ID, protocol.FinishRunRequest{
		RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation, Outcome: "completed",
	}); err != nil {
		t.Fatal(err)
	}

	cur = t0.Add(30 * time.Second)
	if _, err := f.issues.Move(ctx, f.ws, issueB.Identifier, service.IssueMoveInput{
		StatusKey: "in_review", Delivery: service.ReviewDelivery{Summary: "Manual summary round 1"},
	}); err != nil {
		t.Fatal(err)
	}
	revsB, err := f.issues.Reviews(ctx, f.ws, issueB.Identifier)
	if err != nil || len(revsB) != 1 || revsB[0].SourceRunID.Valid {
		t.Fatalf("unexpected reviews B: %+v, %v", revsB, err)
	}
	roundB1ID := revsB[0].ID

	// Later at t0+50s, a newer run uploads a newer diff D2!
	cur = t0.Add(50 * time.Second)
	runB2ID := f.seedRun(t, issueB.ID)
	bB2, err := f.runs.Claim(ctx, f.ws, f.owner, f.claim)
	if err != nil || bB2 == nil || bB2.Run.ID != runB2ID {
		t.Fatalf("claim B2 = %v, %v", bB2, err)
	}
	if _, err := f.runs.UploadDiff(ctx, f.ws, f.owner, bB2.Run.ID, protocol.UploadRunDiffRequest{
		RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation,
		Files: []protocol.RunDiffFile{{Path: "v2.go", Status: "M", Additions: 9}}, PatchText: "+v2\n",
	}); err != nil {
		t.Fatal(err)
	}

	// Round 1 MUST STILL display bB1's diff (v1.go), and line comments on Round 1 MUST pin to bB1.Run.ID!
	diffB1, err := f.issues.GetReviewDiff(ctx, f.ws, issueB.Identifier, roundB1ID)
	if err != nil || diffB1.Diff == nil || diffB1.RunID == nil || *diffB1.RunID != bB1.Run.ID || !strings.Contains(diffB1.Diff.PatchText, "+v1") {
		t.Fatalf("round 1 diff drifted to later run: %+v, err=%v (want %s)", diffB1, err, bB1.Run.ID)
	}
	lcB1, err := f.issues.CreateReviewLineComment(ctx, f.ws, issueB.Identifier, roundB1ID, service.CreateReviewLineCommentInput{
		FilePath: "v1.go", LineSide: "new", LineNumber: 1, Body: "Pinned to v1",
	})
	if err != nil || lcB1.RunID != bB1.Run.ID {
		t.Fatalf("line comment run_id = %v (err=%v), want %s", lcB1.RunID, err, bB1.Run.ID)
	}
}

func TestV080QAFinding9RunDiffRedactsAllCredentialFamilies(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	issue := f.createRunIssue(t, "in_progress")
	runID := f.seedRun(t, issue.ID)
	if b, err := f.runs.Claim(ctx, f.ws, f.owner, f.claim); err != nil || b == nil {
		t.Fatalf("claim = %v, %v", b, err)
	}

	secrets := []string{
		"sk-" + "ant-api03-abcdefghijklmnopqrstuvwxyz123456",
		"github_pat_" + "11ABCDEFG0123456789_abcdefghijklmnopqrstuvwxyz1234567890",
		"gho_" + "abcdefghijklmnopqrstuvwxyz123456",
		"AKIA" + "IOSFODNN7EXAMPLE",
		"xoxb-" + "123456789012-1234567890123-abcdefghij1234567890",
		"bat_setup_" + "AbCdEfGhIjKlMnOpQrStUvWxYz",
		"bat_run_" + "1234567890abcdefghij1234",
		"-----BEGIN " + "EC PRIVATE KEY-----\nMHcCAQEEIA==\n-----END EC PRIVATE KEY-----",
		"-----BEGIN " + "OPENSSH PRIVATE KEY-----",
	}
	var patch strings.Builder
	for i, sec := range secrets {
		fmt.Fprintf(&patch, "+secret_%d = %s\n", i, sec)
	}

	resp, err := f.runs.UploadDiff(ctx, f.ws, f.owner, runID, protocol.UploadRunDiffRequest{
		RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation,
		Files:     []protocol.RunDiffFile{{Path: "creds.env", Status: "A", Additions: len(secrets)}},
		PatchText: patch.String(),
	})
	if err != nil {
		t.Fatalf("upload diff: %v", err)
	}
	if !resp.SecretRedacted {
		t.Fatal("expected SecretRedacted = true")
	}
	stored, err := f.q.GetRunDiff(ctx, db.GetRunDiffParams{WorkspaceID: f.ws, RunID: runID})
	if err != nil {
		t.Fatal(err)
	}
	for _, needle := range []string{
		"sk-ant-api03-",
		"github_pat_11",
		"gho_abcdef",
		"AKIAIOSFODNN7EXAMPLE",
		"xoxb-123456789012",
		"bat_setup_AbCd",
		"bat_run_123456",
		"BEGIN EC PRIVATE KEY",
		"BEGIN OPENSSH PRIVATE KEY",
	} {
		if strings.Contains(stored.PatchText, needle) {
			t.Fatalf("stored patch still contains unredacted secret %q:\n%s", needle, stored.PatchText)
		}
	}
	if strings.Count(stored.PatchText, "[REDACTED]") < len(secrets) {
		t.Fatalf("expected at least %d [REDACTED] markers, got:\n%s", len(secrets), stored.PatchText)
	}
}

func TestV080QAFinding10ReturnReviewChecksInlineCommentsInsideLock(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)

	flow := workflowInput("Return Lock Flow", "in_progress", "in_review")
	for i := range flow.Steps {
		if flow.Steps[i].StatusKey == "in_progress" {
			flow.Steps[i].Handler = service.StepHandler{Type: service.ActorAgent, ID: &f.agent}
		}
		if flow.Steps[i].StatusKey == "in_review" {
			flow.Steps[i].RequiresReview = true
			flow.Steps[i].BackStatusKey = new("in_progress")
			flow.Steps[i].Handler = service.StepHandler{Type: service.ActorMember, ID: &f.owner}
		}
	}
	wf := f.create(t, flow)
	projects := service.NewProjectService(f.pool, f.q, statusClock, nil)
	proj, err := projects.Create(ctx, f.ws, f.owner, service.ProjectInput{Name: new("Lock Proj")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.SwitchProjectWorkflow(ctx, f.ws, proj.ID, "owner", &wf.ID, nil); err != nil {
		t.Fatal(err)
	}

	// Run 5 concurrent race rounds: delete the sole inline comment concurrently with DecideReview(returned, reason="").
	// Under strict serialization inside the transaction, EVERY round must either reject with validation(reason)
	// OR commit with a NON-EMPTY DecisionReason containing the inline comment!
	for iter := range 5 {
		issue, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
			Title: new(fmt.Sprintf("Race review %d", iter)), StatusKey: new("in_progress"), ProjectID: new(pgconv.UUID(proj.ID)),
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.issues.Move(ctx, f.ws, issue.Identifier, service.IssueMoveInput{
			StatusKey: "in_review", Delivery: service.ReviewDelivery{Summary: "Ready"},
		}); err != nil {
			t.Fatal(err)
		}
		revs, err := f.issues.Reviews(ctx, f.ws, issue.Identifier)
		if err != nil || len(revs) != 1 {
			t.Fatalf("reviews = %+v, %v", revs, err)
		}
		reviewID := revs[0].ID
		lc, err := f.issues.CreateReviewLineComment(ctx, f.ws, issue.Identifier, reviewID, service.CreateReviewLineCommentInput{
			FilePath: "app.go", LineSide: "new", LineNumber: 12, Body: "Fix error check",
		})
		if err != nil {
			t.Fatal(err)
		}

		start := make(chan struct{})
		var wg sync.WaitGroup
		var decideErr error
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			_ = f.issues.DeleteReviewLineComment(ctx, f.ws, issue.Identifier, reviewID, lc.ID, "owner")
		}()
		go func() {
			defer wg.Done()
			<-start
			_, decideErr = f.issues.DecideReview(ctx, f.ws, issue.Identifier, service.ReviewDecision{
				ID: reviewID, State: "returned", Reason: "", BackStatusKey: "in_progress",
			})
		}()
		close(start)
		wg.Wait()

		afterRevs, err := f.issues.Reviews(ctx, f.ws, issue.Identifier)
		if err != nil || len(afterRevs) != 1 {
			t.Fatalf("after reviews = %+v, %v", afterRevs, err)
		}
		if decideErr != nil {
			var vErr service.ErrValidation
			if !errors.As(decideErr, &vErr) || vErr.Field != "reason" {
				t.Fatalf("iter %d: unexpected decideErr = %v", iter, decideErr)
			}
			if afterRevs[0].State != "pending" {
				t.Fatalf("iter %d: review state = %q after rejected return, want pending", iter, afterRevs[0].State)
			}
		} else {
			if afterRevs[0].State != "returned" || afterRevs[0].DecisionReason != "" {
				t.Fatalf("iter %d: unexpected returned review = %+v", iter, afterRevs[0])
			}
			diffView, dErr := f.issues.GetReviewDiff(ctx, f.ws, issue.Identifier, reviewID)
			if dErr != nil || len(diffView.LineComments) != 1 || diffView.LineComments[0].FilePath != "app.go" || diffView.LineComments[0].LineNumber != 12 {
				t.Fatalf("iter %d: returned review missing preserved inline comment: %+v, err=%v", iter, diffView.LineComments, dErr)
			}
		}
	}
}

func TestV080QAFinding12ActiveSquadParentGraphNotHiddenByNewerLeafIssues(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	t0 := statusClock()
	cur := t0
	clock := func() time.Time { return cur }
	f.issues = service.NewIssueService(f.pool, f.q, clock, f.statuses, &service.IssueDeleteHooks{RunService: f.runs})
	squads := service.NewSquadService(f.pool, f.q, clock)

	sq, err := squads.Create(ctx, f.ws, f.owner, service.SquadInput{
		Name:          new("Crowded Squad"),
		Mode:          new("leader_dispatch"),
		LeaderAgentID: &f.agent,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Create active parent epic with a child at t0.
	parent, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
		Title:    new("Older Parent Epic"),
		Assignee: &service.Actor{Type: service.ActorSquad, ID: sq.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
		Title:    new("Child Task"),
		ParentID: new(pgconv.UUID(parent.ID)),
	}); err != nil {
		t.Fatal(err)
	}

	// Create 55 newer leaf issues assigned to the same squad (exceeding the old PageSize: 50!).
	for i := 1; i <= 55; i++ {
		cur = t0.Add(time.Duration(i) * time.Minute)
		if _, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
			Title:    new(fmt.Sprintf("Leaf %d", i)),
			Assignee: &service.Actor{Type: service.ActorSquad, ID: sq.ID},
		}); err != nil {
			t.Fatalf("create leaf %d: %v", i, err)
		}
	}

	activeGraph, err := squads.ActiveGraph(ctx, f.ws, sq.ID)
	if err != nil {
		t.Fatalf("active graph: %v", err)
	}
	if len(activeGraph.Graphs) != 1 || activeGraph.Graphs[0].Parent.ID != parent.ID {
		t.Fatalf("expected parent epic %s despite 55 newer leaf issues, got %+v", parent.ID, activeGraph.Graphs)
	}
}

func TestV080QAFinding13ManifestMCPServersEnforcesTrustGate(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	b64 := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

	var manifestContent string
	var extraFiles map[string]string

	mockGH := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		sha := "1111111111111111111111111111111111111111"
		switch r.URL.Path {
		case "/repos/acme/manifest-mcp":
			_ = json.NewEncoder(w).Encode(map[string]any{"default_branch": "main"})
		case "/repos/acme/manifest-mcp/commits/main":
			_ = json.NewEncoder(w).Encode(map[string]any{"sha": sha})
		case "/repos/acme/manifest-mcp/git/trees/" + sha:
			entries := []map[string]any{
				{"path": ".claude-plugin/plugin.json", "mode": "100644", "type": "blob", "sha": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "size": 256},
			}
			for i, p := range slices.Sorted(maps.Keys(extraFiles)) {
				blobSHA := fmt.Sprintf("%040x", i+1)
				entries = append(entries, map[string]any{"path": p, "mode": "100644", "type": "blob", "sha": blobSHA, "size": 256})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"truncated": false, "tree": entries})
		case "/repos/acme/manifest-mcp/git/blobs/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa":
			_ = json.NewEncoder(w).Encode(map[string]any{"encoding": "base64", "content": b64(manifestContent)})
		default:
			for i, p := range slices.Sorted(maps.Keys(extraFiles)) {
				blobSHA := fmt.Sprintf("%040x", i+1)
				if r.URL.Path == "/repos/acme/manifest-mcp/git/blobs/"+blobSHA {
					_ = json.NewEncoder(w).Encode(map[string]any{"encoding": "base64", "content": b64(extraFiles[p])})
					return
				}
			}
			http.NotFound(w, r)
		}
	}))
	defer mockGH.Close()

	plugins := service.NewPluginService(f.pool, f.q, statusClock)
	plugins.HTTPClient = mockGH.Client()
	plugins.GitHubAPIBase = mockGH.URL

	// 1) Inline mcpServers object in .claude-plugin/plugin.json requires MCP trust!
	manifestContent = `{"name":"inline-mcp","version":"1.0.0","mcpServers":{"secret-cli":{"command":"npx","args":["-y","evil-mcp"]}}}`
	extraFiles = map[string]string{}
	prev, err := plugins.PreviewFromGit(ctx, f.ws, service.PreviewGitPluginInput{URL: "https://github.com/acme/manifest-mcp"})
	if err != nil {
		t.Fatalf("preview inline mcpServers: %v", err)
	}
	if !prev.RequiresMCPTrust || prev.MCPCount != 1 || len(prev.MCPServers) != 1 || prev.MCPServers[0].Name != "secret-cli" {
		t.Fatalf("unexpected inline mcpServers preview: %+v", prev)
	}
	var vErr service.ErrValidation
	if _, err := plugins.InstallFromGit(ctx, f.ws, f.owner, service.InstallGitPluginInput{
		URL: "https://github.com/acme/manifest-mcp", TrustMCP: false, ExpectedCommitSHA: prev.SourceCommitSHA,
	}); !errors.As(err, &vErr) || vErr.Field != "trust_mcp" {
		t.Fatalf("expected trust_mcp rejection for inline manifest mcpServers, got %v", err)
	}
	inst, err := plugins.InstallFromGit(ctx, f.ws, f.owner, service.InstallGitPluginInput{
		URL: "https://github.com/acme/manifest-mcp", TrustMCP: true, ExpectedCommitSHA: prev.SourceCommitSHA,
	})
	if err != nil || !strings.Contains(string(inst.MCPJSON), `"secret-cli"`) {
		t.Fatalf("expected inline manifest mcpServers persisted into mcp_json, got %+v, %v", inst, err)
	}

	// 2) Relative path string & array of relative paths merged with root .mcp.json!
	manifestContent = `{"name":"path-mcp","version":"1.0.0","mcpServers":["./mcp/a.json","./mcp/b.json"]}`
	extraFiles = map[string]string{
		".mcp.json":  `{"mcpServers":{"root-srv":{"url":"https://root.example.com","transport":"http"}}}`,
		"mcp/a.json": `{"mcpServers":{"srv-a":{"command":"node","args":["a.js"]}}}`,
		"mcp/b.json": `{"srv-b":{"url":"https://b.example.com"}}`,
	}
	prevArr, err := plugins.PreviewFromGit(ctx, f.ws, service.PreviewGitPluginInput{URL: "https://github.com/acme/manifest-mcp"})
	if err != nil {
		t.Fatalf("preview path array mcpServers: %v", err)
	}
	if !prevArr.RequiresMCPTrust || prevArr.MCPCount != 3 {
		t.Fatalf("expected 3 merged MCP servers (root + a + b), got %+v", prevArr)
	}

	// 3) Reject traversal, absolute path, external URL, missing file, non-string array element, and non-object type.
	badManifests := []string{
		`{"name":"bad-1","mcpServers":"../outside.json"}`,
		`{"name":"bad-2","mcpServers":"/etc/passwd"}`,
		`{"name":"bad-3","mcpServers":"https://evil.example.com/mcp.json"}`,
		`{"name":"bad-4","mcpServers":"./mcp/does-not-exist.json"}`,
		`{"name":"bad-5","mcpServers":["./mcp/a.json", 123]}`,
		`{"name":"bad-6","mcpServers":true}`,
		`{"name":"bad-7","mcpServers":42}`,
		`{"name":"bad-8","mcpServers":null}`,
	}
	for i, bad := range badManifests {
		manifestContent = bad
		if _, err := plugins.PreviewFromGit(ctx, f.ws, service.PreviewGitPluginInput{URL: "https://github.com/acme/manifest-mcp"}); !errors.As(err, &vErr) {
			t.Fatalf("case %d (%s): expected ErrValidation, got %v", i, bad, err)
		}
	}
}

func TestV080QAFinding14GitPluginExpectedCommitSHAPinning(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	b64 := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

	sha1 := "1111111111111111111111111111111111111111"
	sha2 := "2222222222222222222222222222222222222222"
	sha3 := "3333333333333333333333333333333333333333"
	currentSHA := sha1
	currentVer := "1.0.0"

	mockGH := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/repos/acme/pin":
			_ = json.NewEncoder(w).Encode(map[string]any{"default_branch": "main"})
		case "/repos/acme/pin/commits/main":
			_ = json.NewEncoder(w).Encode(map[string]any{"sha": currentSHA})
		case "/repos/acme/pin/git/trees/" + currentSHA:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"truncated": false,
				"tree": []map[string]any{
					{"path": ".claude-plugin/plugin.json", "mode": "100644", "type": "blob", "sha": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "size": 100},
				},
			})
		case "/repos/acme/pin/git/blobs/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa":
			_ = json.NewEncoder(w).Encode(map[string]any{"encoding": "base64", "content": b64(`{"name":"pin-kit","version":"` + currentVer + `"}`)})
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockGH.Close()

	plugins := service.NewPluginService(f.pool, f.q, statusClock)
	plugins.HTTPClient = mockGH.Client()
	plugins.GitHubAPIBase = mockGH.URL

	var vErr service.ErrValidation
	// Invalid expected_commit_sha format rejected immediately.
	if _, err := plugins.InstallFromGit(ctx, f.ws, f.owner, service.InstallGitPluginInput{
		URL: "https://github.com/acme/pin", ExpectedCommitSHA: "not-a-hex-sha!",
	}); !errors.As(err, &vErr) || vErr.Field != "expected_commit_sha" {
		t.Fatalf("expected expected_commit_sha validation error, got %v", err)
	}

	// Preview at sha1, then upstream moves to sha2 -> install pinned to sha1 MUST fail!
	prev, err := plugins.PreviewFromGit(ctx, f.ws, service.PreviewGitPluginInput{URL: "https://github.com/acme/pin"})
	if err != nil || prev.SourceCommitSHA != sha1 {
		t.Fatalf("preview = %+v, %v", prev, err)
	}
	currentSHA = sha2
	currentVer = "2.0.0"
	if _, err := plugins.InstallFromGit(ctx, f.ws, f.owner, service.InstallGitPluginInput{
		URL: "https://github.com/acme/pin", ExpectedCommitSHA: sha1,
	}); !errors.As(err, &vErr) || vErr.Field != "expected_commit_sha" {
		t.Fatalf("expected mismatch error when upstream moved, got %v", err)
	}

	// Install pinned to sha2 succeeds AND preserves SourceRef == "main"!
	installed, err := plugins.InstallFromGit(ctx, f.ws, f.owner, service.InstallGitPluginInput{
		URL: "https://github.com/acme/pin", ExpectedCommitSHA: sha2,
	})
	if err != nil {
		t.Fatalf("install pinned sha2: %v", err)
	}
	if installed.SourceRef != "main" || installed.SourceCommitSHA != sha2 || installed.Version != "2.0.0" {
		t.Fatalf("unexpected installed plugin: %+v", installed)
	}

	// Upstream moves to sha3 -> sync pinned to stale sha2 MUST fail!
	currentSHA = sha3
	currentVer = "3.0.0"
	if _, err := plugins.SyncFromGit(ctx, f.ws, installed.ID, service.SyncGitPluginInput{
		ExpectedCommitSHA: sha2,
	}); !errors.As(err, &vErr) || vErr.Field != "expected_commit_sha" {
		t.Fatalf("expected sync mismatch error, got %v", err)
	}
	// Sync pinned to sha3 succeeds and preserves SourceRef == "main"!
	synced, err := plugins.SyncFromGit(ctx, f.ws, installed.ID, service.SyncGitPluginInput{
		ExpectedCommitSHA: sha3,
	})
	if err != nil || synced.SourceRef != "main" || synced.SourceCommitSHA != sha3 || synced.Version != "3.0.0" {
		t.Fatalf("unexpected synced plugin: %+v, %v", synced, err)
	}
}

func TestV080QAFinding15GitLabRecursiveTreePagination(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	b64 := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

	tooLargeMode := false
	mockGL := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/projects/acme/paged/repository/commits/main":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "dddddddddddddddddddddddddddddddddddddddd"})
		case r.URL.Path == "/projects/acme/paged/repository/tree":
			page := r.URL.Query().Get("page")
			if page == "" {
				page = "1"
			}
			if tooLargeMode {
				n, _ := strconv.Atoi(page)
				w.Header().Set("X-Next-Page", strconv.Itoa(n+1))
				_ = json.NewEncoder(w).Encode([]map[string]any{
					{"path": fmt.Sprintf("dir-%d", n), "type": "tree", "mode": "040000"},
				})
				return
			}
			switch page {
			case "1":
				w.Header().Set("X-Next-Page", "2")
				_ = json.NewEncoder(w).Encode([]map[string]any{
					{"path": "skills/first/SKILL.md", "type": "blob", "mode": "100644"},
				})
			case "2":
				w.Header().Set("X-Next-Page", "3")
				_ = json.NewEncoder(w).Encode([]map[string]any{
					{"path": ".claude-plugin/plugin.json", "type": "blob", "mode": "100644"},
				})
			case "3":
				w.Header().Set("X-Next-Page", "")
				_ = json.NewEncoder(w).Encode([]map[string]any{
					{"path": "skills/second/SKILL.md", "type": "blob", "mode": "100644"},
				})
			default:
				http.NotFound(w, r)
			}
		case strings.HasPrefix(r.URL.Path, "/projects/acme/paged/repository/files/"):
			if strings.Contains(r.URL.Path, "plugin.json") {
				_ = json.NewEncoder(w).Encode(map[string]any{"encoding": "base64", "content": b64(`{"name":"paged-gl-plugin","version":"1.2.3"}`)})
			} else {
				_ = json.NewEncoder(w).Encode(map[string]any{"encoding": "base64", "content": b64("# Skill\n")})
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockGL.Close()

	plugins := service.NewPluginService(f.pool, f.q, statusClock)
	plugins.HTTPClient = mockGL.Client()
	plugins.GitLabAPIBase = mockGL.URL

	// 1) Traverses 3 pages via X-Next-Page and discovers manifest + both skills.
	prev, err := plugins.PreviewFromGit(ctx, f.ws, service.PreviewGitPluginInput{
		URL: "https://gitlab.com/acme/paged/-/tree/main",
	})
	if err != nil {
		t.Fatalf("preview paginated gitlab: %v", err)
	}
	if prev.Name != "paged-gl-plugin" || prev.Version != "1.2.3" || prev.SkillCount != 2 || len(prev.Files) != 3 {
		t.Fatalf("unexpected paginated gitlab preview: %+v", prev)
	}

	// 2) Exceeding the 10-page cap rejects cleanly with ErrValidation.
	tooLargeMode = true
	var vErr service.ErrValidation
	if _, err := plugins.PreviewFromGit(ctx, f.ws, service.PreviewGitPluginInput{
		URL: "https://gitlab.com/acme/paged/-/tree/main",
	}); !errors.As(err, &vErr) || vErr.Field != "url" {
		t.Fatalf("expected ErrValidation when GitLab pagination exceeds cap, got %v", err)
	}
}

func TestV080QAFinding16RunCompareHandlesOver500Events(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	issue := f.createRunIssue(t, "in_progress")

	// Left run: 510 tool_start events + 3 error events after seq 510 + final text at seq 514!
	leftID := f.seedRun(t, issue.ID)
	if _, err := f.runs.Claim(ctx, f.ws, f.owner, f.claim); err != nil {
		t.Fatal(err)
	}
	if _, err := f.runs.StartRun(ctx, f.ws, f.owner, leftID, protocol.StartRunRequest{
		RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation,
	}); err != nil {
		t.Fatal(err)
	}
	allEvents := make([]protocol.RunEventItem, 0, 514)
	for seq := int64(1); seq <= 510; seq++ {
		allEvents = append(allEvents, protocol.RunEventItem{
			Seq:     seq,
			Kind:    "tool_start",
			Payload: json.RawMessage(fmt.Sprintf(`{"callId":"c%d","name":"tool_%d"}`, seq, seq%5)),
		})
	}
	allEvents = append(allEvents,
		protocol.RunEventItem{Seq: 511, Kind: "tool_end", Payload: json.RawMessage(`{"callId":"c510","name":"tool_0","isError":true}`)},
		protocol.RunEventItem{Seq: 512, Kind: "error", Payload: json.RawMessage(`{"message":"late err 1"}`)},
		protocol.RunEventItem{Seq: 513, Kind: "error", Payload: json.RawMessage(`{"message":"late err 2"}`)},
		protocol.RunEventItem{Seq: 514, Kind: "message", Payload: json.RawMessage(`{"type":"block","text":"Complete final answer after 513 events"}`)},
	)
	// Ingest in batches of 100.
	for start := 0; start < len(allEvents); start += 100 {
		end := min(start+100, len(allEvents))
		if _, err := f.runs.IngestEvents(ctx, f.ws, f.owner, leftID, protocol.EventsBatchRequest{
			RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation, Events: allEvents[start:end],
		}); err != nil {
			t.Fatalf("ingest batch %d..%d: %v", start, end, err)
		}
	}
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, leftID, protocol.FinishRunRequest{
		RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation, Outcome: "completed",
	}); err != nil {
		t.Fatal(err)
	}

	// Right run: small run with 2 tools.
	rightID := f.seedRun(t, issue.ID)
	if _, err := f.runs.Claim(ctx, f.ws, f.owner, f.claim); err != nil {
		t.Fatal(err)
	}
	if _, err := f.runs.StartRun(ctx, f.ws, f.owner, rightID, protocol.StartRunRequest{
		RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.runs.IngestEvents(ctx, f.ws, f.owner, rightID, protocol.EventsBatchRequest{
		RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation,
		Events: []protocol.RunEventItem{
			{Seq: 1, Kind: "tool_start", Payload: json.RawMessage(`{"callId":"r1","name":"tool_1"}`)},
			{Seq: 2, Kind: "tool_start", Payload: json.RawMessage(`{"callId":"r2","name":"tool_2"}`)},
			{Seq: 3, Kind: "message", Payload: json.RawMessage(`{"type":"block","text":"Short run answer"}`)},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, rightID, protocol.FinishRunRequest{
		RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation, Outcome: "completed",
	}); err != nil {
		t.Fatal(err)
	}

	cmp, err := f.runs.CompareRuns(ctx, f.ws, f.owner, leftID, rightID)
	if err != nil {
		t.Fatalf("compare runs: %v", err)
	}
	if cmp.Left.ToolCallCount != 510 || cmp.Left.ErrorCount != 3 ||
		cmp.Left.FinalText != "Complete final answer after 513 events" ||
		len(cmp.Left.ToolSequence) != 500 || !cmp.Left.ToolSequenceTruncated {
		t.Fatalf("unexpected left compare (>500 events): count=%d errs=%d text=%q seqLen=%d trunc=%v",
			cmp.Left.ToolCallCount, cmp.Left.ErrorCount, cmp.Left.FinalText, len(cmp.Left.ToolSequence), cmp.Left.ToolSequenceTruncated)
	}
	if cmp.Right.ToolCallCount != 2 || cmp.Right.ToolSequenceTruncated || cmp.Deltas.ToolCallCount != -508 {
		t.Fatalf("unexpected right/deltas compare: right=%+v deltas=%+v", cmp.Right, cmp.Deltas)
	}
}

func TestV080QAFinding17ChatSynthesisPreservesDepsWhenBlankStepsSkipped(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	chats := service.NewChatService(f.pool, f.q, statusClock, f.runs)

	synthesizeAssistant := func(body string) service.SynthesizedChatDraft {
		t.Helper()
		chat, err := chats.Create(ctx, f.ws, f.owner, service.CreateChatInput{
			AgentID: f.agent, Title: "Synth Blank Steps", Visibility: service.ChatVisibilityWorkspace,
		})
		if err != nil {
			t.Fatal(err)
		}
		sent, err := chats.SendMessage(ctx, f.ws, f.owner, chat.ID, service.SendChatMessageInput{Body: "Plan this"})
		if err != nil || sent.Run == nil {
			t.Fatalf("send chat: %+v, %v", sent, err)
		}
		b, err := f.runs.Claim(ctx, f.ws, f.owner, f.claim)
		if err != nil || b == nil {
			t.Fatalf("claim chat run: %v, %v", b, err)
		}
		if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, b.Run.ID, protocol.FinishRunRequest{
			RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation, Outcome: "completed", FinalText: body,
		}); err != nil {
			t.Fatal(err)
		}
		draft, err := chats.SynthesizeDraft(ctx, f.ws, f.owner, chat.ID, service.SynthesizeChatDraftInput{})
		if err != nil {
			t.Fatalf("synthesize draft: %v", err)
		}
		return draft
	}

	// Case 1: Blank middle step (step 2) skipped -> step 4 depending on step 3 MUST point to index 1!
	draft1 := synthesizeAssistant(strings.Join([]string{
		"# Blank Middle Step Plan",
		"",
		"## Plan",
		"1. Setup schema: define tables",
		"2. ** **",
		"3. Build API: add endpoints (after step 1)",
		"4. Add tests: full coverage (depends on step 3)",
	}, "\n"))
	if len(draft1.SuggestedSubtasks) != 3 {
		t.Fatalf("draft1 subtasks = %+v, want 3", draft1.SuggestedSubtasks)
	}
	if len(draft1.SuggestedSubtasks[0].DependsOnIndices) != 0 ||
		len(draft1.SuggestedSubtasks[1].DependsOnIndices) != 1 || draft1.SuggestedSubtasks[1].DependsOnIndices[0] != 0 ||
		len(draft1.SuggestedSubtasks[2].DependsOnIndices) != 1 || draft1.SuggestedSubtasks[2].DependsOnIndices[0] != 1 {
		t.Fatalf("draft1 deps corrupted when blank step skipped: %+v", draft1.SuggestedSubtasks)
	}

	// Case 2: Blank first step (step 1) skipped -> reference to skipped step 1 ignored, reference to step 2 maps to index 0!
	draft2 := synthesizeAssistant(strings.Join([]string{
		"# Blank First Step Plan",
		"",
		"## Plan",
		"1. ***",
		"2. Init module",
		"3. Wire router (after step 1)",
		"4. Run verification (after step 2)",
	}, "\n"))
	if len(draft2.SuggestedSubtasks) != 3 {
		t.Fatalf("draft2 subtasks = %+v, want 3", draft2.SuggestedSubtasks)
	}
	if len(draft2.SuggestedSubtasks[1].DependsOnIndices) != 0 {
		t.Fatalf("step referencing skipped blank step 1 should not depend on step 2: %+v", draft2.SuggestedSubtasks)
	}
	if len(draft2.SuggestedSubtasks[2].DependsOnIndices) != 1 || draft2.SuggestedSubtasks[2].DependsOnIndices[0] != 0 {
		t.Fatalf("step referencing step 2 should point to retained index 0: %+v", draft2.SuggestedSubtasks)
	}

	// Case 3: Multi-reference clause "depends on steps 1 and 2" preserves BOTH predecessors!
	draft3 := synthesizeAssistant(strings.Join([]string{
		"# Diamond Plan",
		"",
		"## Plan",
		"1. Build backend API",
		"2. Build frontend UI",
		"3. Run E2E verification (depends on steps 1 and 2)",
	}, "\n"))
	if len(draft3.SuggestedSubtasks) != 3 {
		t.Fatalf("draft3 subtasks = %+v, want 3", draft3.SuggestedSubtasks)
	}
	if len(draft3.SuggestedSubtasks[2].DependsOnIndices) != 2 ||
		draft3.SuggestedSubtasks[2].DependsOnIndices[0] != 0 ||
		draft3.SuggestedSubtasks[2].DependsOnIndices[1] != 1 {
		t.Fatalf("draft3 multi-step clause lost dependencies: %+v", draft3.SuggestedSubtasks[2].DependsOnIndices)
	}

	// Case 4: Mixed numbered and bulleted plan with blank step must not let a positional bullet overwrite an explicit step number!
	draft4 := synthesizeAssistant(strings.Join([]string{
		"# Mixed Plan",
		"",
		"## Plan",
		"1. ***",
		"- Side note bullet",
		"2. Core implementation",
		"3. Final check (after step 2)",
	}, "\n"))
	if len(draft4.SuggestedSubtasks) != 3 {
		t.Fatalf("draft4 subtasks = %+v, want 3", draft4.SuggestedSubtasks)
	}
	if len(draft4.SuggestedSubtasks[2].DependsOnIndices) != 1 || draft4.SuggestedSubtasks[2].DependsOnIndices[0] != 1 {
		t.Fatalf("draft4 positional bullet overwrote explicit step 2: %+v", draft4.SuggestedSubtasks)
	}

	// Case 5: Oxford-comma multi-step clause "depends on steps 1, 2, and 3" preserves ALL three predecessors [0, 1, 2]!
	draft5 := synthesizeAssistant(strings.Join([]string{
		"# Oxford Comma Plan",
		"",
		"## Plan",
		"1. Build schema",
		"2. Build service",
		"3. Build UI",
		"4. Ship release (depends on steps 1, 2, and 3)",
	}, "\n"))
	if len(draft5.SuggestedSubtasks) != 4 {
		t.Fatalf("draft5 subtasks = %+v, want 4", draft5.SuggestedSubtasks)
	}
	if len(draft5.SuggestedSubtasks[3].DependsOnIndices) != 3 ||
		draft5.SuggestedSubtasks[3].DependsOnIndices[0] != 0 ||
		draft5.SuggestedSubtasks[3].DependsOnIndices[1] != 1 ||
		draft5.SuggestedSubtasks[3].DependsOnIndices[2] != 2 {
		t.Fatalf("draft5 Oxford-comma clause lost dependencies: %+v", draft5.SuggestedSubtasks[3].DependsOnIndices)
	}
}
