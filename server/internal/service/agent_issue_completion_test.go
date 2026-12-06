package service_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"baton/server/internal/service"
	"baton/server/internal/testutil"
	"baton/server/pkg/db/pgconv"
	"baton/server/pkg/protocol"
)

func TestAgentIssueCompletionGateMatrix(t *testing.T) {
	cases := []struct {
		name      string
		level     string
		isRun     bool
		subIssue  bool
		changed   bool
		category  string
		reviewed  bool
		evidence  string
		wantGated bool
		wantRule  string
	}{
		{"allowed top-level agent done", "allowed", true, false, true, "done", false, "", false, ""},
		{"unknown level defaults to allowed", "legacy", true, false, true, "done", false, "", false, ""},
		{"checked without finished run", "checked", true, false, true, "done", false, "", true, "checked"},
		{"checked with self_reported run", "checked", true, false, true, "done", false, "self_reported", true, "checked"},
		{"checked with no_change run", "checked", true, false, true, "done", false, "no_change", true, "checked"},
		{"checked with check_failed run", "checked", true, false, true, "done", false, "check_failed", true, "checked"},
		{"checked with checked run", "checked", true, false, true, "done", false, "checked", false, ""},
		{"reviewed even with checked run", "reviewed", true, false, true, "done", false, "checked", true, "reviewed"},
		{"reviewed sub-issue unaffected", "reviewed", true, true, true, "done", false, "", false, ""},
		{"checked sub-issue unaffected", "checked", true, true, true, "done", false, "", false, ""},
		{"reviewed member move unaffected", "reviewed", false, false, true, "done", false, "", false, ""},
		{"reviewed non-done move unaffected", "reviewed", true, false, true, "in_progress", false, "", false, ""},
		{"reviewed unchanged status unaffected", "reviewed", true, false, false, "done", false, "", false, ""},
		{"reviewed when member review already applies", "reviewed", true, false, true, "done", true, "", false, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gated, rule := service.ShouldGateAgentIssueCompletion(tc.level, tc.isRun, tc.subIssue, tc.changed, tc.category, tc.reviewed, tc.evidence)
			if gated != tc.wantGated || rule != tc.wantRule {
				t.Fatalf("ShouldGateAgentIssueCompletion = (%t, %q), want (%t, %q)", gated, rule, tc.wantGated, tc.wantRule)
			}
		})
	}

	selfCases := []struct {
		name         string
		current      bool
		isRun        bool
		changed      bool
		actorType    string
		category     string
		approvedGate bool
		want         bool
	}{
		{"agent closes without review", false, true, true, "agent", "done", false, true},
		{"agent closes after approved workflow gate", false, true, true, "agent", "done", true, false},
		{"member closes", true, false, true, "member", "done", false, false},
		{"system PR merge closes", true, false, true, "system", "done", true, false},
		{"reopened by member clears flag", true, false, true, "member", "in_progress", false, false},
		{"reopened by agent clears flag", true, true, true, "agent", "in_progress", false, false},
		{"cancelled clears flag", true, false, true, "member", "closed", false, false},
		{"non-status edit preserves true", true, false, false, "member", "done", false, true},
		{"non-status edit preserves false", false, true, false, "agent", "in_progress", false, false},
	}
	for _, tc := range selfCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := service.NextIssueSelfCompleted(tc.current, tc.isRun, tc.changed, tc.actorType, tc.category, tc.approvedGate); got != tc.want {
				t.Fatalf("NextIssueSelfCompleted = %t, want %t", got, tc.want)
			}
		})
	}
}

func TestAgentIssueCompletionThreeLevelsAndSubIssues(t *testing.T) {
	f := newRunFixture(t)
	f.issues.Runs = f.runs
	f.issues.Inbox = service.NewInboxService(f.pool, f.q, statusClock)
	f.runs.Inbox = f.issues.Inbox
	wsSvc := service.NewWorkspaceService(f.pool, f.q, statusClock)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	agentActor := service.Actor{Type: service.ActorAgent, ID: f.agent}
	createUnownedAssigned := func(title string) service.Issue {
		t.Helper()
		iss, err := f.issues.Create(ctx, f.ws, agentActor, service.IssueInput{Title: new(title)})
		if err != nil {
			t.Fatal(err)
		}
		iss, err = f.issues.Update(ctx, f.ws, iss.Identifier, service.IssueInput{Assignee: &agentActor, SetAssignee: true})
		if err != nil {
			t.Fatal(err)
		}
		return iss
	}

	// 1. Default level ("allowed"): unowned agent-created top-level issue closes directly and sets SelfCompleted.
	unownedAllowed := createUnownedAssigned("Unowned allowed")
	b1 := f.claimCollaborationRun(t)
	p1, err := f.runs.AuthenticateRunToken(ctx, b1.RunToken)
	if err != nil {
		t.Fatal(err)
	}
	res1, err := f.issues.Move(service.WithRunPrincipal(ctx, p1, b1.RunToken), f.ws, unownedAllowed.Identifier, service.IssueMoveInput{StatusKey: "done"})
	if err != nil {
		t.Fatalf("allowed move to done: %v", err)
	}
	if res1.Issue.StatusKey != "done" || !res1.Issue.SelfCompleted || res1.CompletionReview != nil {
		t.Fatalf("allowed result = status %q selfCompleted=%t review=%+v", res1.Issue.StatusKey, res1.Issue.SelfCompleted, res1.CompletionReview)
	}
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, b1.Run.ID, f.finishRequest("completed", "")); err != nil {
		t.Fatal(err)
	}

	// 2. Switch workspace to "checked": without a checked finished run, Move("done") redirects to in_review.
	if _, err := wsSvc.Update(ctx, f.ws, f.actor, service.UpdateWorkspaceInput{AgentIssueCompletion: new("checked")}); err != nil {
		t.Fatal(err)
	}
	unownedChecked := createUnownedAssigned("Unowned checked")
	b2 := f.claimCollaborationRun(t)
	p2, err := f.runs.AuthenticateRunToken(ctx, b2.RunToken)
	if err != nil {
		t.Fatal(err)
	}
	rc2 := service.WithRunPrincipal(ctx, p2, b2.RunToken)
	res2, err := f.issues.Move(rc2, f.ws, unownedChecked.Identifier, service.IssueMoveInput{StatusKey: "done"})
	if err != nil {
		t.Fatalf("checked without evidence should redirect to in_review: %v", err)
	}
	if res2.Issue.StatusKey != "in_review" || res2.Issue.SelfCompleted || res2.Issue.AssigneeID.Bytes != f.owner {
		t.Fatalf("redirected issue = status %q selfCompleted=%t assignee=%v", res2.Issue.StatusKey, res2.Issue.SelfCompleted, res2.Issue.AssigneeID)
	}
	if res2.CompletionReview == nil || res2.CompletionReview.Rule != "checked" || res2.CompletionReview.Reviewer.ID != f.owner || res2.CompletionReview.DeliverySubmitted {
		t.Fatalf("completion_review = %+v", res2.CompletionReview)
	}
	if !strings.Contains(res2.CompletionReview.NextStep, "in_review") || !strings.Contains(res2.CompletionReview.NextStep, f.owner.String()) {
		t.Fatalf("next_step missing guidance: %q", res2.CompletionReview.NextStep)
	}
	// Agent follows the instructions to post and attach a delivery comment while in in_review.
	comments := service.NewCommentService(f.pool, f.q, statusClock, service.CommentHooks{})
	c2, err := comments.Create(rc2, f.ws, unownedChecked.Identifier, agentActor, service.CreateCommentInput{Body: "Ready for verification"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.issues.Move(rc2, f.ws, unownedChecked.Identifier, service.IssueMoveInput{
		StatusKey: "in_review", Delivery: service.ReviewDelivery{CommentID: &c2.ID},
	}); err != nil {
		t.Fatalf("attach delivery comment after redirect: %v", err)
	}
	rounds, err := f.issues.Reviews(ctx, f.ws, unownedChecked.Identifier)
	if err != nil || len(rounds) == 0 || rounds[0].State != "pending" || rounds[0].Delivery != "Ready for verification" {
		t.Fatalf("pending round after attaching comment = %+v, %v", rounds, err)
	}
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, b2.Run.ID, f.finishRequest("completed", "")); err != nil {
		t.Fatal(err)
	}

	// 3. Under "checked": when the latest finished run has evidence == "checked", closing is allowed!
	checkedPass := createUnownedAssigned("Checked pass")
	b3a := f.claimCollaborationRun(t)
	reqChecked := f.finishRequest("completed", "")
	reqChecked.Verification = []protocol.VerificationCheckResult{{Name: "test", Passed: true, Attempt: 1}}
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, b3a.Run.ID, reqChecked); err != nil {
		t.Fatal(err)
	}
	nextRun, err := service.EnqueueIssueRunTx(ctx, f.q, f.ws, checkedPass.ID, f.agent, "assign", f.actor, statusClock())
	if err != nil {
		t.Fatal(err)
	}
	b3b := f.mustClaim(t, nextRun.ID)
	p3b, err := f.runs.AuthenticateRunToken(ctx, b3b.RunToken)
	if err != nil {
		t.Fatal(err)
	}
	res3, err := f.issues.Move(service.WithRunPrincipal(ctx, p3b, b3b.RunToken), f.ws, checkedPass.Identifier, service.IssueMoveInput{StatusKey: "done"})
	if err != nil {
		t.Fatalf("checked with checked evidence move to done: %v", err)
	}
	if res3.Issue.StatusKey != "done" || !res3.Issue.SelfCompleted || res3.CompletionReview != nil {
		t.Fatalf("checked allowed result = status %q selfCompleted=%t review=%+v", res3.Issue.StatusKey, res3.Issue.SelfCompleted, res3.CompletionReview)
	}
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, b3b.Run.ID, f.finishRequest("completed", "")); err != nil {
		t.Fatal(err)
	}

	// 4. Switch workspace to "reviewed": even with a "checked" finished run, closing redirects to in_review.
	if _, err := wsSvc.Update(ctx, f.ws, f.actor, service.UpdateWorkspaceInput{AgentIssueCompletion: new("reviewed")}); err != nil {
		t.Fatal(err)
	}
	reviewedIssue := createUnownedAssigned("Always reviewed")
	b4a := f.claimCollaborationRun(t)
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, b4a.Run.ID, reqChecked); err != nil {
		t.Fatal(err)
	}
	nextRun4, err := service.EnqueueIssueRunTx(ctx, f.q, f.ws, reviewedIssue.ID, f.agent, "assign", f.actor, statusClock())
	if err != nil {
		t.Fatal(err)
	}
	b4b := f.mustClaim(t, nextRun4.ID)
	p4b, err := f.runs.AuthenticateRunToken(ctx, b4b.RunToken)
	if err != nil {
		t.Fatal(err)
	}
	rc4b := service.WithRunPrincipal(ctx, p4b, b4b.RunToken)
	if _, err := comments.Create(rc4b, f.ws, reviewedIssue.Identifier, agentActor, service.CreateCommentInput{Body: "Delivery summary"}); err != nil {
		t.Fatal(err)
	}
	res4, err := f.issues.Move(rc4b, f.ws, reviewedIssue.Identifier, service.IssueMoveInput{StatusKey: "done"})
	if err != nil {
		t.Fatalf("reviewed move to done: %v", err)
	}
	if res4.Issue.StatusKey != "in_review" || res4.Issue.SelfCompleted {
		t.Fatalf("reviewed result = status %q selfCompleted=%t", res4.Issue.StatusKey, res4.Issue.SelfCompleted)
	}
	if res4.CompletionReview == nil || res4.CompletionReview.Rule != "reviewed" || !res4.CompletionReview.DeliverySubmitted {
		t.Fatalf("reviewed completion_review = %+v", res4.CompletionReview)
	}
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, b4b.Run.ID, f.finishRequest("completed", "")); err != nil {
		t.Fatal(err)
	}

	// 5. Sub-issues under an agent-assigned parent are unaffected even under "reviewed".
	parent, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
		Title: new("Agent parent"), Assignee: &agentActor, SetAssignee: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	parentBundle := f.claimCollaborationRun(t)
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, parentBundle.Run.ID, f.finishRequest("completed", "")); err != nil {
		t.Fatal(err)
	}
	child, err := f.issues.Create(ctx, f.ws, agentActor, service.IssueInput{
		Title: new("Sub-issue"), ParentID: new(pgconv.UUID(parent.ID)),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.issues.Update(ctx, f.ws, child.Identifier, service.IssueInput{Assignee: &agentActor, SetAssignee: true}); err != nil {
		t.Fatal(err)
	}
	childBundle := f.claimCollaborationRun(t)
	childPrincipal, err := f.runs.AuthenticateRunToken(ctx, childBundle.RunToken)
	if err != nil {
		t.Fatal(err)
	}
	childRes, err := f.issues.Move(service.WithRunPrincipal(ctx, childPrincipal, childBundle.RunToken), f.ws, child.Identifier, service.IssueMoveInput{StatusKey: "done"})
	if err != nil {
		t.Fatalf("sub-issue move to done under reviewed: %v", err)
	}
	// The mark is for final deliveries; a sub-issue closed by its parent's agent is routine and stays unmarked.
	if childRes.Issue.StatusKey != "done" || childRes.Issue.SelfCompleted {
		t.Fatalf("sub-issue result = status %q selfCompleted=%t", childRes.Issue.StatusKey, childRes.Issue.SelfCompleted)
	}
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, childBundle.Run.ID, f.finishRequest("completed", "")); err != nil {
		t.Fatal(err)
	}

	// 6. Member moves are unaffected under "reviewed" and clear SelfCompleted.
	memberIssue, err := f.issues.Create(ctx, f.ws, agentActor, service.IssueInput{Title: new("Member closes")})
	if err != nil {
		t.Fatal(err)
	}
	memberRes, err := f.issues.Move(ctx, f.ws, memberIssue.Identifier, service.IssueMoveInput{StatusKey: "done"})
	if err != nil || memberRes.Issue.StatusKey != "done" || memberRes.Issue.SelfCompleted {
		t.Fatalf("member move = %+v, %v", memberRes, err)
	}
}

func TestAgentIssueCompletionReviewerFallbackOrder(t *testing.T) {
	f := newRunFixture(t)
	wsSvc := service.NewWorkspaceService(f.pool, f.q, statusClock)
	projSvc := service.NewProjectService(f.pool, f.q, statusClock, nil)
	comments := service.NewCommentService(f.pool, f.q, statusClock, service.CommentHooks{})
	comments.Runs = f.runs
	f.issues.Runs = f.runs
	ctx := service.WithMemberActor(t.Context(), f.owner)
	if _, err := wsSvc.Update(ctx, f.ws, f.actor, service.UpdateWorkspaceInput{AgentIssueCompletion: new("reviewed")}); err != nil {
		t.Fatal(err)
	}

	leadUser := createWorkspaceUser(t, f.q, "lead@example.test")
	testutil.AddWorkspaceMember(t, f.pool, f.ws, leadUser, "member")
	triggerUser := createWorkspaceUser(t, f.q, "trigger@example.test")
	testutil.AddWorkspaceMember(t, f.pool, f.ws, triggerUser, "member")
	outsiderMember := createWorkspaceUser(t, f.q, "outsider-member@example.test")
	testutil.AddWorkspaceMember(t, f.pool, f.ws, outsiderMember, "member")
	ownerCandidate := createWorkspaceUser(t, f.q, "issue-owner@example.test")
	testutil.AddWorkspaceMember(t, f.pool, f.ws, ownerCandidate, "member")
	creatorCandidate := createWorkspaceUser(t, f.q, "issue-creator@example.test")
	testutil.AddWorkspaceMember(t, f.pool, f.ws, creatorCandidate, "member")

	// Create a second agent so we can test a multi-hop run chain (member -> agent1 -> @mention agent2).
	agent2, err := f.agents.Create(ctx, f.ws, f.owner, service.AgentInput{
		Name: new("WorkerTwo"), RuntimeID: new(pgconv.UUID(f.claim.RuntimeID)),
	})
	if err != nil {
		t.Fatal(err)
	}
	agentActor1 := service.Actor{Type: service.ActorAgent, ID: f.agent}
	agentActor2 := service.Actor{Type: service.ActorAgent, ID: agent2.ID}

	// Create a custom status "QA" and workflow with agent2 handling it so hop1 (agent1) hands off to hop2 (agent2).
	qaStatus := createStatus(t, f.statuses, f.ws, "QA")
	chainFlow := workflowInput("Chain Flow", "in_progress", qaStatus.Key, "in_review")
	for i := range chainFlow.Steps {
		if chainFlow.Steps[i].StatusKey == qaStatus.Key {
			chainFlow.Steps[i].Handler = service.StepHandler{Type: service.ActorAgent, ID: &agent2.ID}
		}
	}
	chainWF := f.create(t, chainFlow)

	// Private project led by leadUser; grant triggerUser, ownerCandidate, creatorCandidate access, keep outsiderMember out.
	leadActor := service.Actor{Type: service.ActorMember, ID: leadUser}
	privProj, err := projSvc.Create(ctx, f.ws, f.owner, service.ProjectInput{
		Name: new("Private Core"), Visibility: new("private"), Lead: &leadActor, SetLead: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.SwitchProjectWorkflow(ctx, f.ws, privProj.ID, "owner", &chainWF.ID, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := projSvc.AddMember(ctx, f.ws, privProj.ID, f.owner, "owner", service.AddProjectMemberInput{UserID: triggerUser, Role: "member"}); err != nil {
		t.Fatal(err)
	}
	if _, err := projSvc.AddMember(ctx, f.ws, privProj.ID, f.owner, "owner", service.AddProjectMemberInput{UserID: ownerCandidate, Role: "member"}); err != nil {
		t.Fatal(err)
	}
	if _, err := projSvc.AddMember(ctx, f.ws, privProj.ID, f.owner, "owner", service.AddProjectMemberInput{UserID: creatorCandidate, Role: "member"}); err != nil {
		t.Fatal(err)
	}

	// Steps 1 & 2 on a no-in_review workflow (where deliveryReviewer does not run):
	// Step 1 picks ownerCandidate; once ownerCandidate loses project access, Step 2 picks creatorCandidate!
	directWF := f.create(t, workflowInput("Direct Reviewer Order", "in_progress"))
	directProj, err := projSvc.Create(ctx, f.ws, f.owner, service.ProjectInput{
		Name: new("Direct Private"), Visibility: new("private"), Lead: &leadActor, SetLead: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.SwitchProjectWorkflow(ctx, f.ws, directProj.ID, "owner", &directWF.ID, nil); err != nil {
		t.Fatal(err)
	}
	for _, uid := range [3]string{ownerCandidate.String(), creatorCandidate.String(), triggerUser.String()} {
		_ = uid
	}
	if _, err := projSvc.AddMember(ctx, f.ws, directProj.ID, f.owner, "owner", service.AddProjectMemberInput{UserID: ownerCandidate, Role: "member"}); err != nil {
		t.Fatal(err)
	}
	if _, err := projSvc.AddMember(ctx, f.ws, directProj.ID, f.owner, "owner", service.AddProjectMemberInput{UserID: creatorCandidate, Role: "member"}); err != nil {
		t.Fatal(err)
	}
	step12Issue, err := f.issues.Create(service.WithMemberActor(t.Context(), creatorCandidate), f.ws, service.Actor{Type: service.ActorMember, ID: creatorCandidate}, service.IssueInput{
		Title: new("Owner then creator"), ProjectID: new(pgconv.UUID(directProj.ID)), OwnerID: new(pgconv.UUID(ownerCandidate)), Assignee: &agentActor1, SetAssignee: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	b12 := f.claimCollaborationRun(t)
	p12, err := f.runs.AuthenticateRunToken(ctx, b12.RunToken)
	if err != nil {
		t.Fatal(err)
	}
	rc12 := service.WithRunPrincipal(ctx, p12, b12.RunToken)
	_, err = f.issues.Move(rc12, f.ws, step12Issue.Identifier, service.IssueMoveInput{StatusKey: "done"})
	var reqErr *service.AgentCompletionReviewRequiredError
	if !errors.As(err, &reqErr) || reqErr.ReviewerID != ownerCandidate {
		t.Fatalf("step 1 reviewer = %+v (%v), want ownerCandidate %v", reqErr, err, ownerCandidate)
	}
	// Remove ownerCandidate from private project -> Step 2 picks creatorCandidate!
	if err := projSvc.RemoveMember(ctx, f.ws, directProj.ID, ownerCandidate, f.owner, "owner"); err != nil {
		t.Fatal(err)
	}
	_, err = f.issues.Move(rc12, f.ws, step12Issue.Identifier, service.IssueMoveInput{StatusKey: "done"})
	if !errors.As(err, &reqErr) || reqErr.ReviewerID != creatorCandidate {
		t.Fatalf("step 2 reviewer = %+v (%v), want creatorCandidate %v", reqErr, err, creatorCandidate)
	}
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, b12.Run.ID, f.finishRequest("completed", "")); err != nil {
		t.Fatal(err)
	}

	// Step 3: No owner, agent creator, multi-hop workflow handoff chain started by triggerUser -> chooses triggerUser!
	chainIssue, err := f.issues.Create(ctx, f.ws, agentActor1, service.IssueInput{
		Title: new("Chain issue"), ProjectID: new(pgconv.UUID(privProj.ID)),
	})
	if err != nil {
		t.Fatal(err)
	}
	// triggerUser assigns agent1 (hop 1).
	triggerCtx := service.WithMemberActor(t.Context(), triggerUser)
	if _, err := f.issues.Update(triggerCtx, f.ws, chainIssue.Identifier, service.IssueInput{
		Assignee: &agentActor1, SetAssignee: true,
	}); err != nil {
		t.Fatal(err)
	}
	hop1 := f.claimCollaborationRun(t)
	pHop1, err := f.runs.AuthenticateRunToken(ctx, hop1.RunToken)
	if err != nil {
		t.Fatal(err)
	}
	rcHop1 := service.WithRunPrincipal(ctx, pHop1, hop1.RunToken)
	// agent1 hands off to agent2 by moving to the "qa" step handled by agent2 (hop 2).
	if _, err := f.issues.Move(rcHop1, f.ws, chainIssue.Identifier, service.IssueMoveInput{StatusKey: qaStatus.Key}); err != nil {
		t.Fatalf("handoff to qa: %v", err)
	}
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, hop1.Run.ID, f.finishRequest("completed", "")); err != nil {
		t.Fatal(err)
	}
	hop2 := f.claimCollaborationRun(t)
	if hop2.Run.AgentID != agent2.ID {
		t.Fatalf("hop2 agent = %v, want %v", hop2.Run.AgentID, agent2.ID)
	}
	pHop2, err := f.runs.AuthenticateRunToken(ctx, hop2.RunToken)
	if err != nil {
		t.Fatal(err)
	}
	resChain, err := f.issues.Move(service.WithRunPrincipal(ctx, pHop2, hop2.RunToken), f.ws, chainIssue.Identifier, service.IssueMoveInput{StatusKey: "done"})
	if err != nil {
		t.Fatalf("chain move to done: %v", err)
	}
	if resChain.CompletionReview == nil || resChain.CompletionReview.Reviewer.ID != triggerUser {
		t.Fatalf("step 3 reviewer = %+v, want triggerUser %v", resChain.CompletionReview, triggerUser)
	}
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, hop2.Run.ID, f.finishRequest("completed", "")); err != nil {
		t.Fatal(err)
	}

	// Step 4: Triggering member cannot open the private project (outsiderMember) -> skips to project lead (leadUser)!
	leadFallbackIssue, err := f.issues.Create(ctx, f.ws, agentActor1, service.IssueInput{
		Title: new("Lead fallback"), ProjectID: new(pgconv.UUID(privProj.ID)),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.issues.Update(ctx, f.ws, leadFallbackIssue.Identifier, service.IssueInput{Assignee: &agentActor2, SetAssignee: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := projSvc.AddMember(ctx, f.ws, privProj.ID, f.owner, "owner", service.AddProjectMemberInput{UserID: outsiderMember, Role: "member"}); err != nil {
		t.Fatal(err)
	}
	bLead := f.claimCollaborationRun(t)
	if err := projSvc.RemoveMember(ctx, f.ws, privProj.ID, outsiderMember, f.owner, "owner"); err != nil {
		t.Fatal(err)
	}
	_ = comments
	if _, err := f.pool.Exec(ctx, `UPDATE runs SET triggered_by_type = 'member', triggered_by_id = $1, app_user_id = $1 WHERE id = $2`, outsiderMember, bLead.Run.ID); err != nil {
		t.Fatal(err)
	}
	pLead, err := f.runs.AuthenticateRunToken(ctx, bLead.RunToken)
	if err != nil {
		t.Fatal(err)
	}
	resLead, err := f.issues.Move(service.WithRunPrincipal(ctx, pLead, bLead.RunToken), f.ws, leadFallbackIssue.Identifier, service.IssueMoveInput{StatusKey: "done"})
	if err != nil {
		t.Fatalf("lead fallback move: %v", err)
	}
	if resLead.CompletionReview == nil || resLead.CompletionReview.Reviewer.ID != leadUser {
		t.Fatalf("step 4 reviewer = %+v, want leadUser %v", resLead.CompletionReview, leadUser)
	}
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, bLead.Run.ID, f.finishRequest("completed", "")); err != nil {
		t.Fatal(err)
	}

	// Step 5: Project has no lead and run was started by an agent -> falls back to workspace owner (f.owner)!
	noLeadProj, err := projSvc.Create(ctx, f.ws, leadUser, service.ProjectInput{
		Name: new("Leadless project"), Visibility: new("private"),
	})
	if err != nil {
		t.Fatal(err)
	}
	ownerFallbackIssue, err := f.issues.Create(ctx, f.ws, agentActor1, service.IssueInput{
		Title: new("Owner fallback"), ProjectID: new(pgconv.UUID(noLeadProj.ID)),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.issues.Update(ctx, f.ws, ownerFallbackIssue.Identifier, service.IssueInput{Assignee: &agentActor1, SetAssignee: true}); err != nil {
		t.Fatal(err)
	}
	bOwner := f.claimCollaborationRun(t)
	if _, err := f.pool.Exec(ctx, `UPDATE runs SET triggered_by_type = 'agent', triggered_by_id = $1, app_user_id = NULL, parent_run_id = NULL WHERE id = $2`, f.agent, bOwner.Run.ID); err != nil {
		t.Fatal(err)
	}
	pOwner, err := f.runs.AuthenticateRunToken(ctx, bOwner.RunToken)
	if err != nil {
		t.Fatal(err)
	}
	resOwner, err := f.issues.Move(service.WithRunPrincipal(ctx, pOwner, bOwner.RunToken), f.ws, ownerFallbackIssue.Identifier, service.IssueMoveInput{StatusKey: "done"})
	if err != nil {
		t.Fatalf("owner fallback move: %v", err)
	}
	if resOwner.CompletionReview == nil || resOwner.CompletionReview.Reviewer.ID != f.owner {
		t.Fatalf("step 5 reviewer = %+v, want workspace owner %v", resOwner.CompletionReview, f.owner)
	}
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, bOwner.Run.ID, f.finishRequest("completed", "")); err != nil {
		t.Fatal(err)
	}
}

func TestAgentIssueCompletionNoReviewStepRefusesWithGuidance(t *testing.T) {
	f := newRunFixture(t)
	f.issues.Runs = f.runs
	wsSvc := service.NewWorkspaceService(f.pool, f.q, statusClock)
	projSvc := service.NewProjectService(f.pool, f.q, statusClock, nil)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	if _, err := wsSvc.Update(ctx, f.ws, f.actor, service.UpdateWorkspaceInput{AgentIssueCompletion: new("reviewed")}); err != nil {
		t.Fatal(err)
	}

	// Workflow with todo -> in_progress -> done -> cancelled (no in_review step).
	wf := f.create(t, workflowInput("Direct Flow", "in_progress"))
	proj, err := projSvc.Create(ctx, f.ws, f.owner, service.ProjectInput{Name: new("Direct Project")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.SwitchProjectWorkflow(ctx, f.ws, proj.ID, "owner", &wf.ID, nil); err != nil {
		t.Fatal(err)
	}
	agentActor := service.Actor{Type: service.ActorAgent, ID: f.agent}
	issue, err := f.issues.Create(ctx, f.ws, agentActor, service.IssueInput{
		Title: new("No review step"), ProjectID: new(pgconv.UUID(proj.ID)),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.issues.Update(ctx, f.ws, issue.Identifier, service.IssueInput{Assignee: &agentActor, SetAssignee: true}); err != nil {
		t.Fatal(err)
	}
	b := f.claimCollaborationRun(t)
	p, err := f.runs.AuthenticateRunToken(ctx, b.RunToken)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.issues.Move(service.WithRunPrincipal(ctx, p, b.RunToken), f.ws, issue.Identifier, service.IssueMoveInput{StatusKey: "done"})
	if !errors.Is(err, service.ErrAgentCompletionReviewRequired) {
		t.Fatalf("move without review step err = %v, want ErrAgentCompletionReviewRequired", err)
	}
	msg := err.Error()
	for _, sub := range []string{"reviewed", f.owner.String(), "comment", "assign"} {
		if !strings.Contains(msg, sub) {
			t.Fatalf("error %q missing %q", msg, sub)
		}
	}
	persisted, err := f.issues.Get(ctx, f.ws, issue.Identifier)
	if err != nil || persisted.StatusKey == "done" || persisted.SelfCompleted {
		t.Fatalf("issue after refused move = status %q selfCompleted=%t err=%v", persisted.StatusKey, persisted.SelfCompleted, err)
	}
}

func TestSelfCompletedClearedOnMemberReviewOrReopen(t *testing.T) {
	f := newRunFixture(t)
	f.issues.Runs = f.runs
	ctx := service.WithMemberActor(t.Context(), f.owner)
	agentActor := service.Actor{Type: service.ActorAgent, ID: f.agent}

	issue, err := f.issues.Create(ctx, f.ws, agentActor, service.IssueInput{Title: new("Lifecycle")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.issues.Update(ctx, f.ws, issue.Identifier, service.IssueInput{Assignee: &agentActor, SetAssignee: true}); err != nil {
		t.Fatal(err)
	}
	b1 := f.claimCollaborationRun(t)
	p1, err := f.runs.AuthenticateRunToken(ctx, b1.RunToken)
	if err != nil {
		t.Fatal(err)
	}
	moved, err := f.issues.Move(service.WithRunPrincipal(ctx, p1, b1.RunToken), f.ws, issue.Identifier, service.IssueMoveInput{StatusKey: "done"})
	if err != nil || !moved.Issue.SelfCompleted {
		t.Fatalf("initial self completion = %+v, %v", moved, err)
	}
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, b1.Run.ID, f.finishRequest("completed", "")); err != nil {
		t.Fatal(err)
	}

	// Reopening clears SelfCompleted.
	reopened, err := f.issues.Move(ctx, f.ws, issue.Identifier, service.IssueMoveInput{StatusKey: "in_progress"})
	if err != nil || reopened.Issue.SelfCompleted {
		t.Fatalf("after reopen selfCompleted = %t, %v", reopened.Issue.SelfCompleted, err)
	}

	// Agent self-completes again, then workspace switches to "reviewed", member reopens, agent submits to review, member approves -> SelfCompleted is false.
	next, err := service.EnqueueIssueRunTx(ctx, f.q, f.ws, issue.ID, f.agent, "assign", f.actor, statusClock())
	if err != nil {
		t.Fatal(err)
	}
	b2 := f.mustClaim(t, next.ID)
	p2, err := f.runs.AuthenticateRunToken(ctx, b2.RunToken)
	if err != nil {
		t.Fatal(err)
	}
	moved2, err := f.issues.Move(service.WithRunPrincipal(ctx, p2, b2.RunToken), f.ws, issue.Identifier, service.IssueMoveInput{StatusKey: "done"})
	if err != nil || !moved2.Issue.SelfCompleted {
		t.Fatalf("second self completion = %+v, %v", moved2, err)
	}
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, b2.Run.ID, f.finishRequest("completed", "")); err != nil {
		t.Fatal(err)
	}

	wsSvc := service.NewWorkspaceService(f.pool, f.q, statusClock)
	if _, err := wsSvc.Update(ctx, f.ws, f.actor, service.UpdateWorkspaceInput{AgentIssueCompletion: new("reviewed")}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.issues.Move(ctx, f.ws, issue.Identifier, service.IssueMoveInput{StatusKey: "in_progress"}); err != nil {
		t.Fatal(err)
	}
	next3, err := service.EnqueueIssueRunTx(ctx, f.q, f.ws, issue.ID, f.agent, "assign", f.actor, statusClock())
	if err != nil {
		t.Fatal(err)
	}
	b3 := f.mustClaim(t, next3.ID)
	p3, err := f.runs.AuthenticateRunToken(ctx, b3.RunToken)
	if err != nil {
		t.Fatal(err)
	}
	rc3 := service.WithRunPrincipal(ctx, p3, b3.RunToken)
	comments := service.NewCommentService(f.pool, f.q, statusClock, service.CommentHooks{})
	if _, err := comments.Create(rc3, f.ws, issue.Identifier, agentActor, service.CreateCommentInput{Body: "Final delivery"}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.issues.Move(rc3, f.ws, issue.Identifier, service.IssueMoveInput{StatusKey: "done"}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, b3.Run.ID, f.finishRequest("completed", "")); err != nil {
		t.Fatal(err)
	}
	rounds, err := f.issues.Reviews(ctx, f.ws, issue.Identifier)
	if err != nil || len(rounds) == 0 || rounds[0].State != "pending" {
		t.Fatalf("rounds before approve = %+v, %v", rounds, err)
	}
	approved, err := f.issues.DecideReview(ctx, f.ws, issue.Identifier, service.ReviewDecision{ID: rounds[0].ID, State: "approved"})
	if err != nil || approved.Issue.StatusKey != "done" || approved.Issue.SelfCompleted {
		t.Fatalf("after member review approval = status %q selfCompleted=%t err=%v", approved.Issue.StatusKey, approved.Issue.SelfCompleted, err)
	}
}

func TestSelfCompletedFilterAggregateAndSavedViews(t *testing.T) {
	f := newRunFixture(t)
	f.issues.Runs = f.runs
	ctx := service.WithMemberActor(t.Context(), f.owner)
	agentActor := service.Actor{Type: service.ActorAgent, ID: f.agent}

	agentDone, err := f.issues.Create(ctx, f.ws, agentActor, service.IssueInput{Title: new("Agent self done")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.issues.Update(ctx, f.ws, agentDone.Identifier, service.IssueInput{Assignee: &agentActor, SetAssignee: true}); err != nil {
		t.Fatal(err)
	}
	b := f.claimCollaborationRun(t)
	p, err := f.runs.AuthenticateRunToken(ctx, b.RunToken)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.issues.Move(service.WithRunPrincipal(ctx, p, b.RunToken), f.ws, agentDone.Identifier, service.IssueMoveInput{StatusKey: "done"}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, b.Run.ID, f.finishRequest("completed", "")); err != nil {
		t.Fatal(err)
	}

	memberDone, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Member done")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.issues.Move(ctx, f.ws, memberDone.Identifier, service.IssueMoveInput{StatusKey: "done"}); err != nil {
		t.Fatal(err)
	}

	selfRows, _, err := f.issues.List(ctx, f.ws, service.IssueListInput{SelfCompleted: "true"})
	if err != nil || len(selfRows) != 1 || selfRows[0].ID != agentDone.ID {
		t.Fatalf("List(self_completed=true) = %+v, %v", selfRows, err)
	}
	notSelfRows, _, err := f.issues.List(ctx, f.ws, service.IssueListInput{SelfCompleted: "false"})
	if err != nil || len(notSelfRows) != 1 || notSelfRows[0].ID != memberDone.ID {
		t.Fatalf("List(self_completed=false) = %+v, %v", notSelfRows, err)
	}
	var valErr service.ErrValidation
	if _, _, err := f.issues.List(ctx, f.ws, service.IssueListInput{SelfCompleted: "maybe"}); !errors.As(err, &valErr) || valErr.Field != "self_completed" {
		t.Fatalf("invalid self_completed = %v, want ErrValidation on self_completed", err)
	}

	ruleRows, _, err := f.issues.List(ctx, f.ws, service.IssueListInput{
		FilterRules: &service.IssueFilterRules{
			Op:         "and",
			Conditions: []service.IssueFilterRule{{Field: "self_completed", Op: "is", Value: "true"}},
		},
	})
	if err != nil || len(ruleRows) != 1 || ruleRows[0].ID != agentDone.ID {
		t.Fatalf("List(filter_rules self_completed=true) = %+v, %v", ruleRows, err)
	}

	agg, err := f.issues.Aggregate(ctx, f.ws, json.RawMessage(`{"self_completed":true}`), nil, "")
	if err != nil || agg.Total != 1 {
		t.Fatalf("Aggregate(self_completed=true) = %+v, %v", agg, err)
	}

	views := service.NewIssueViewService(f.pool, f.q, statusClock)
	createdView, err := views.Create(ctx, f.ws, f.owner, service.CreateIssueViewInput{
		Name:    "Self completed",
		Layout:  "list",
		Filters: json.RawMessage(`{"self_completed":true}`),
	})
	if err != nil || createdView.Filters.SelfCompleted == nil || !*createdView.Filters.SelfCompleted {
		t.Fatalf("saved view = %+v, %v", createdView, err)
	}
	listedViews, _, err := views.ListWithCounts(ctx, f.ws, f.owner, nil, true)
	if err != nil || len(listedViews) != 1 || listedViews[0].IssueCount == nil || *listedViews[0].IssueCount != 1 {
		t.Fatalf("listed views = %+v, %v", listedViews, err)
	}
}
