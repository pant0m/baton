package service_test

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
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

	// Verify Inbox received run_failover notification.
	inboxList, err := f.runs.Inbox.List(ctx, f.ws, f.owner, "inbox", 20)
	if err != nil {
		t.Fatalf("list inbox: %v", err)
	}
	foundFailoverInbox := false
	for _, item := range inboxList.Items {
		if item.Kind == "run_failover" {
			foundFailoverInbox = true
		}
	}
	if !foundFailoverInbox {
		t.Fatalf("expected run_failover inbox notification, got %+v", inboxList.Items)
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
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)

	commitSHA := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	version := "1.0.0"
	includeBadPath := false
	redirectMode := false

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
			if includeBadPath {
				entries = append(entries, map[string]any{"path": "../escape.txt", "mode": "100644", "type": "blob", "sha": "5555555555555555555555555555555555555555", "size": 10})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"truncated": false, "tree": entries})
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
	preview, err := plugins.PreviewFromGit(ctx, service.PreviewGitPluginInput{URL: "https://github.com/acme/kit"})
	if err != nil {
		t.Fatalf("preview github: %v", err)
	}
	if preview.Name != "acme-kit" || preview.Version != "1.0.0" || preview.SourceCommitSHA != commitSHA ||
		preview.SkillCount != 1 || preview.HookCount != 1 || preview.MCPCount != 1 ||
		!preview.RequiresMCPTrust || len(preview.MCPServers) != 1 || preview.MCPServers[0].Name != "docs" ||
		len(preview.Files) != 4 {
		t.Fatalf("unexpected github preview: %+v", preview)
	}

	// 2) MCP trust gate rejects install when trust_mcp == false.
	var vErr service.ErrValidation
	if _, err := plugins.InstallFromGit(ctx, f.ws, f.owner, service.InstallGitPluginInput{
		URL: "https://github.com/acme/kit", TrustMCP: false,
	}); !errors.As(err, &vErr) || vErr.Field != "trust_mcp" {
		t.Fatalf("expected trust_mcp validation error, got %v", err)
	}

	// 3) Install with trust_mcp == true succeeds and persists git provenance.
	installed, err := plugins.InstallFromGit(ctx, f.ws, f.owner, service.InstallGitPluginInput{
		URL: "https://github.com/acme/kit", TrustMCP: true, AutoBind: true,
	})
	if err != nil {
		t.Fatalf("install github plugin: %v", err)
	}
	if installed.SourceKind != "git" || installed.SourceURL != "https://github.com/acme/kit" ||
		installed.SourceRef != "main" || installed.SourceCommitSHA != commitSHA || len(installed.Files) != 4 {
		t.Fatalf("unexpected installed plugin: %+v", installed)
	}

	// 4) Sync updates version & commit SHA.
	commitSHA = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	version = "2.0.0"
	if _, err := plugins.SyncFromGit(ctx, f.ws, installed.ID, service.SyncGitPluginInput{TrustMCP: false}); !errors.As(err, &vErr) || vErr.Field != "trust_mcp" {
		t.Fatalf("expected trust_mcp validation error on sync, got %v", err)
	}
	synced, err := plugins.SyncFromGit(ctx, f.ws, installed.ID, service.SyncGitPluginInput{TrustMCP: true})
	if err != nil {
		t.Fatalf("sync git plugin: %v", err)
	}
	if synced.Version != "2.0.0" || synced.SourceCommitSHA != commitSHA {
		t.Fatalf("unexpected synced plugin: %+v", synced)
	}

	// 5) Path traversal in tree is rejected.
	includeBadPath = true
	if _, err := plugins.PreviewFromGit(ctx, service.PreviewGitPluginInput{URL: "https://github.com/acme/kit"}); err == nil {
		t.Fatal("expected error for path traversal entry in git tree")
	}
	includeBadPath = false

	// 6) Path traversal in URL is rejected.
	if _, err := plugins.PreviewFromGit(ctx, service.PreviewGitPluginInput{URL: "https://github.com/acme/kit/tree/main/../../etc"}); err == nil {
		t.Fatal("expected error for path traversal in URL")
	}

	// 7) Redirects are rejected (CheckRedirect disabled).
	redirectMode = true
	if _, err := plugins.PreviewFromGit(ctx, service.PreviewGitPluginInput{URL: "https://github.com/acme/kit"}); err == nil {
		t.Fatal("expected error on HTTP redirect")
	}
	redirectMode = false

	// 8) GitLab preview with subpath derives plugin name from subpath when plugin.json is absent.
	glPreview, err := plugins.PreviewFromGit(ctx, service.PreviewGitPluginInput{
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
