package service_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"

	"baton/server/internal/service"
	"baton/server/internal/testutil"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
	"baton/server/pkg/protocol"
)

func TestRunOriginUserPropagationAcrossEnqueuePaths(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	f.issues.Runs = f.runs
	ctx := t.Context()
	ownerCtx := service.WithMemberActor(ctx, f.owner)

	alice := createWorkspaceUser(t, f.q, "origin-alice@example.test")
	testutil.AddWorkspaceMember(t, f.pool, f.ws, alice, service.RoleMember)
	aliceActor := service.Actor{Type: service.ActorMember, ID: alice}
	aliceCtx := service.WithViewer(service.WithMemberActor(ctx, alice), alice, service.RoleMember)

	makeAgent := func(name string) uuid.UUID {
		t.Helper()
		ag, err := f.agents.Create(ctx, f.ws, f.owner, service.AgentInput{
			Name:      new(name),
			RuntimeID: new(pgconv.UUID(f.claim.RuntimeID)),
		})
		if err != nil {
			t.Fatalf("create agent %s: %v", name, err)
		}
		return ag.ID
	}
	agentA := f.agent
	agentB := makeAgent("AgentB")
	agentC := makeAgent("AgentC")

	claimSpecific := func(wantRunID uuid.UUID) protocol.RunExecutionBundle {
		t.Helper()
		for range 16 {
			b, err := f.runs.Claim(ctx, f.ws, f.owner, f.claim)
			if err != nil || b == nil {
				t.Fatalf("claim run %s: bundle=%v err=%v", wantRunID, b, err)
			}
			if b.Run.ID == wantRunID {
				if _, err := f.runs.StartRun(ctx, f.ws, f.owner, b.Run.ID, protocol.StartRunRequest{
					RuntimeID: f.claim.RuntimeID, Generation: b.Run.Generation,
				}); err != nil {
					t.Fatalf("start run %s: %v", b.Run.ID, err)
				}
				return *b
			}
			if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, b.Run.ID, protocol.FinishRunRequest{
				RuntimeID: f.claim.RuntimeID, Generation: b.Run.Generation, Outcome: "completed", FinalText: "skip",
			}); err != nil {
				t.Fatalf("finish other run %s: %v", b.Run.ID, err)
			}
		}
		t.Fatalf("did not claim run %s", wantRunID)
		return protocol.RunExecutionBundle{}
	}

	runCtxFor := func(b protocol.RunExecutionBundle) *service.RunPrincipal {
		t.Helper()
		p, err := f.runs.AuthenticateRunToken(ctx, b.RunToken)
		if err != nil {
			t.Fatalf("authenticate run token for %s: %v", b.Run.ID, err)
		}
		return &p
	}

	queuedRunFor := func(label string, issueID uuid.UUID) db.Run {
		t.Helper()
		rows, err := f.q.ListRuns(ctx, db.ListRunsParams{
			WorkspaceID:  f.ws,
			IssueID:      pgconv.UUID(issueID),
			FilterStatus: "queued",
			PageSize:     10,
		})
		if err != nil || len(rows) != 1 {
			t.Fatalf("%s: expected 1 queued run on %s, got %+v (%v)", label, issueID, rows, err)
		}
		return rows[0]
	}

	assertOrigin := func(label string, runID uuid.UUID, want uuid.UUID) {
		t.Helper()
		row, err := f.q.GetRunInternal(ctx, db.GetRunInternalParams{WorkspaceID: f.ws, ID: runID})
		if err != nil {
			t.Fatalf("%s: load run %s: %v", label, runID, err)
		}
		if want == uuid.Nil {
			if row.OriginUserID.Valid {
				t.Fatalf("%s: run %s origin_user_id = %s, want NULL", label, runID, uuid.UUID(row.OriginUserID.Bytes))
			}
			return
		}
		if !row.OriginUserID.Valid || uuid.UUID(row.OriginUserID.Bytes) != want {
			t.Fatalf("%s: run %s origin_user_id = %v (valid=%t), want %s", label, runID, uuid.UUID(row.OriginUserID.Bytes), row.OriginUserID.Valid, want)
		}
	}

	comments := service.NewCommentService(f.pool, f.q, statusClock, service.CommentHooks{})
	wakeups := service.NewWakeupService(f.pool, f.q, f.runs, statusClock, nil)
	peerAsks := service.NewPeerAskService(f.pool, f.q, f.runs, statusClock)

	// 1. Direct member trigger + 2-hop and 3-hop @mention chain (Alice -> AgentA -> AgentB -> AgentC).
	chainIssue, err := f.issues.Create(aliceCtx, f.ws, aliceActor, service.IssueInput{
		Title:       new("Three-hop chain"),
		StatusKey:   new("in_progress"),
		SetAssignee: true,
		Assignee:    &service.Actor{Type: service.ActorAgent, ID: agentA},
	})
	if err != nil {
		t.Fatal(err)
	}
	runs0, err := f.q.ListLatestRunsForIssues(ctx, db.ListLatestRunsForIssuesParams{WorkspaceID: f.ws, IssueIds: []uuid.UUID{chainIssue.ID}})
	if err != nil || len(runs0) != 1 {
		t.Fatalf("initial run = %+v, %v", runs0, err)
	}
	assertOrigin("direct member assign", runs0[0].ID, alice)

	bHop1 := claimSpecific(runs0[0].ID)
	pHop1 := runCtxFor(bHop1)
	c1, err := comments.CreateWithRouting(
		service.WithRunPrincipal(ctx, *pHop1, bHop1.RunToken),
		f.ws, chainIssue.Identifier,
		service.Actor{Type: service.ActorAgent, ID: agentA},
		service.CreateCommentInput{Body: fmt.Sprintf("[@AgentB](mention://agent/%s) take hop 2", agentB)},
	)
	if err != nil || len(c1.TriggeredRuns) != 1 {
		t.Fatalf("hop 1 -> hop 2 mention: runs=%+v err=%v", c1.TriggeredRuns, err)
	}
	assertOrigin("2-hop mention run", c1.TriggeredRuns[0].ID, alice)
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, bHop1.Run.ID, f.finishRequest("completed", "")); err != nil {
		t.Fatal(err)
	}

	bHop2 := claimSpecific(c1.TriggeredRuns[0].ID)
	pHop2 := runCtxFor(bHop2)
	c2, err := comments.CreateWithRouting(
		service.WithRunPrincipal(ctx, *pHop2, bHop2.RunToken),
		f.ws, chainIssue.Identifier,
		service.Actor{Type: service.ActorAgent, ID: agentB},
		service.CreateCommentInput{Body: fmt.Sprintf("[@AgentC](mention://agent/%s) take hop 3", agentC)},
	)
	if err != nil || len(c2.TriggeredRuns) != 1 {
		t.Fatalf("hop 2 -> hop 3 mention: runs=%+v err=%v", c2.TriggeredRuns, err)
	}
	assertOrigin("3-hop mention run", c2.TriggeredRuns[0].ID, alice)
	bHop3 := claimSpecific(c2.TriggeredRuns[0].ID)
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, bHop3.Run.ID, f.finishRequest("completed", "")); err != nil {
		t.Fatal(err)
	}

	// 2. Peer ask from hop 2 -> target run on AgentA + peer reply resuming AgentB.
	askRes, err := peerAsks.Ask(
		service.WithRunPrincipal(ctx, *pHop2, bHop2.RunToken),
		f.ws, chainIssue.Identifier,
		service.CreatePeerAskInput{TargetAgentID: agentA, Body: "Need quick check"},
	)
	if err != nil || askRes.PeerAsk.TargetRunID == nil {
		t.Fatalf("create peer ask: res=%+v err=%v", askRes, err)
	}
	assertOrigin("peer ask target run", *askRes.PeerAsk.TargetRunID, alice)
	// Finish hop 2 while waiting on peer ask, then answer as AgentA so peer_reply queues for AgentB.
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, bHop2.Run.ID, f.finishRequest("completed", "")); err != nil {
		t.Fatal(err)
	}
	bPeerTarget := claimSpecific(*askRes.PeerAsk.TargetRunID)
	pPeerTarget := runCtxFor(bPeerTarget)
	ansRes, err := peerAsks.Reply(
		service.WithRunPrincipal(ctx, *pPeerTarget, bPeerTarget.RunToken),
		f.ws, chainIssue.Identifier, askRes.PeerAsk.ID,
		service.Actor{Type: service.ActorAgent, ID: agentA},
		service.ReplyPeerAskInput{Body: "Looks good"},
	)
	if err != nil || ansRes.ResumeRunID == nil {
		t.Fatalf("answer peer ask: res=%+v err=%v", ansRes, err)
	}
	assertOrigin("peer reply resume run", *ansRes.ResumeRunID, alice)
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, bPeerTarget.Run.ID, f.finishRequest("completed", "")); err != nil {
		t.Fatal(err)
	}

	// 3. Run-created wakeup (from peer_reply run) and member-created wakeup.
	bResume := claimSpecific(*ansRes.ResumeRunID)
	pResume := runCtxFor(bResume)
	fireAt := statusClock().Add(-time.Minute)
	runWakeup, err := wakeups.CreateForIssue(
		service.WithRunPrincipal(ctx, *pResume, bResume.RunToken),
		f.ws, chainIssue.Identifier,
		service.Actor{Type: service.ActorAgent, ID: agentB},
		service.CreateIssueWakeupInput{FireAt: &fireAt, Prompt: "Follow up from chain run"},
	)
	if err != nil {
		t.Fatalf("create run wakeup: %v", err)
	}
	// Checkpoint continuation from bResume!
	cpRes, err := f.runs.CreateCheckpoint(
		service.WithRunPrincipal(ctx, *pResume, bResume.RunToken),
		f.ws, chainIssue.Identifier,
		service.CreateIssueCheckpointInput{Body: "Checkpoint summary"},
	)
	if err != nil || !cpRes.Continue {
		t.Fatalf("create checkpoint: %+v %v", cpRes, err)
	}
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, bResume.Run.ID, f.finishRequest("completed", "")); err != nil {
		t.Fatal(err)
	}
	contRun := queuedRunFor("checkpoint continuation", chainIssue.ID)
	if contRun.TriggerKind != "checkpoint_continue" {
		t.Fatalf("expected checkpoint_continue run, got %+v", contRun)
	}
	assertOrigin("checkpoint continuation run", contRun.ID, alice)

	// Automatic transient retry of an agent-triggered run!
	bCont := claimSpecific(contRun.ID)
	finRetry, err := f.runs.FinishRun(ctx, f.ws, f.owner, bCont.Run.ID, protocol.FinishRunRequest{
		RuntimeID: f.claim.RuntimeID, Generation: bCont.Run.Generation, Outcome: "failed", FailureKind: "transient", FailureMessage: "network blip",
	})
	if err != nil || finRetry.RetryRunID == nil {
		t.Fatalf("transient retry finish: %+v %v", finRetry, err)
	}
	assertOrigin("automatic transient retry run", *finRetry.RetryRunID, alice)
	bRetry := claimSpecific(*finRetry.RetryRunID)
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, bRetry.Run.ID, f.finishRequest("completed", "")); err != nil {
		t.Fatal(err)
	}

	// Fire the run-created wakeup and verify its origin_user_id is alice.
	wakeups.RunDueOnce(ctx)
	wRows, err := wakeups.ListForIssue(aliceCtx, f.ws, chainIssue.Identifier)
	if err != nil {
		t.Fatal(err)
	}
	var firedRunWakeup *uuid.UUID
	for _, w := range wRows {
		if w.ID == runWakeup.ID {
			firedRunWakeup = w.FiredRunID
		}
	}
	if firedRunWakeup == nil {
		t.Fatalf("expected run wakeup %s to fire, got %+v", runWakeup.ID, wRows)
	}
	assertOrigin("run-created wakeup run", *firedRunWakeup, alice)
	bWoken := claimSpecific(*firedRunWakeup)
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, bWoken.Run.ID, f.finishRequest("completed", "")); err != nil {
		t.Fatal(err)
	}

	// Member-created wakeup -> origin_user_id is alice.
	memWakeup, err := wakeups.CreateForIssue(
		aliceCtx, f.ws, chainIssue.Identifier, aliceActor,
		service.CreateIssueWakeupInput{AgentID: &agentA, FireAt: &fireAt, Prompt: "Member scheduled check"},
	)
	if err != nil {
		t.Fatalf("create member wakeup: %v", err)
	}
	wakeups.RunDueOnce(ctx)
	wRows, err = wakeups.ListForIssue(aliceCtx, f.ws, chainIssue.Identifier)
	if err != nil {
		t.Fatal(err)
	}
	var firedMemWakeup *uuid.UUID
	for _, w := range wRows {
		if w.ID == memWakeup.ID {
			firedMemWakeup = w.FiredRunID
		}
	}
	if firedMemWakeup == nil {
		t.Fatalf("expected member wakeup %s to fire", memWakeup.ID)
	}
	assertOrigin("member-created wakeup run", *firedMemWakeup, alice)
	bMemWoken := claimSpecific(*firedMemWakeup)
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, bMemWoken.Run.ID, f.finishRequest("completed", "")); err != nil {
		t.Fatal(err)
	}

	// 4. CI autofix reported by workspace owner on Alice's issue -> inherits Alice, not owner.
	ciRes, err := f.issues.ReportCIStatus(ownerCtx, f.ws, chainIssue.Identifier, f.actor, service.ReportIssueCIInput{
		Status: "failed", CheckName: "test", Summary: "boom",
	})
	if err != nil || ciRes.TriggeredRunID == nil {
		t.Fatalf("ReportCIStatus: %+v %v", ciRes, err)
	}
	assertOrigin("CI autofix run", *ciRes.TriggeredRunID, alice)
	bCI := claimSpecific(*ciRes.TriggeredRunID)
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, bCI.Run.ID, f.finishRequest("completed", "")); err != nil {
		t.Fatal(err)
	}

	// 5. Workflow handoff: AgentA moves issue into custom workflow step handled by AgentB -> inherits Alice.
	workflows := service.NewWorkflowService(f.pool, f.q, statusClock, f.statuses, service.WorkflowUsage{})
	projects := service.NewProjectService(f.pool, f.q, statusClock, nil)
	wf, err := workflows.Create(ownerCtx, f.ws, f.owner, service.WorkflowInput{
		Name: "Handoff WF",
		Steps: []service.Step{
			{StatusKey: "todo", Handler: service.StepHandler{Type: "agent", ID: &agentA}},
			{StatusKey: "in_progress", Handler: service.StepHandler{Type: "agent", ID: &agentB}},
			{StatusKey: "done", Handler: service.StepHandler{Type: "none"}},
			{StatusKey: "cancelled", Handler: service.StepHandler{Type: "none"}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	proj, err := projects.Create(ownerCtx, f.ws, f.owner, service.ProjectInput{
		Name:       new("WF Project"),
		WorkflowID: &wf.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	wfIssue, err := f.issues.Create(aliceCtx, f.ws, aliceActor, service.IssueInput{
		Title:     new("Workflow task"),
		StatusKey: new("todo"),
		ProjectID: new(pgconv.UUID(proj.ID)),
	})
	if err != nil {
		t.Fatal(err)
	}
	wfRuns0, err := f.q.ListLatestRunsForIssues(ctx, db.ListLatestRunsForIssuesParams{WorkspaceID: f.ws, IssueIds: []uuid.UUID{wfIssue.ID}})
	if err != nil || len(wfRuns0) != 1 {
		t.Fatalf("initial wf run = %+v %v", wfRuns0, err)
	}
	assertOrigin("workflow initial step", wfRuns0[0].ID, alice)
	bWF1 := claimSpecific(wfRuns0[0].ID)
	pWF1 := runCtxFor(bWF1)
	if _, err := f.issues.Move(service.WithRunPrincipal(ctx, *pWF1, bWF1.RunToken), f.ws, wfIssue.Identifier, service.IssueMoveInput{StatusKey: "in_progress"}); err != nil {
		t.Fatalf("workflow handoff move: %v", err)
	}
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, bWF1.Run.ID, f.finishRequest("completed", "")); err != nil {
		t.Fatal(err)
	}
	wfRun1 := queuedRunFor("workflow handoff", wfIssue.ID)
	if wfRun1.AgentID != agentB {
		t.Fatalf("handoff wf run = %+v", wfRun1)
	}
	assertOrigin("workflow handoff run", wfRun1.ID, alice)
	bWF2 := claimSpecific(wfRun1.ID)
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, bWF2.Run.ID, f.finishRequest("completed", "")); err != nil {
		t.Fatal(err)
	}

	// 6. Squad delegation + parent task synthesis (children_completed): Alice assigns squad -> leader creates sub-issue -> worker completes -> parent synthesis wakes with origin_user_id = alice.
	squads := service.NewSquadService(f.pool, f.q, statusClock)
	sq, err := squads.Create(ownerCtx, f.ws, f.owner, service.SquadInput{
		Name:          new("Alpha Squad"),
		LeaderAgentID: &agentA,
		Mode:          new("leader_dispatch"),
		Members: &[]service.SquadMemberInput{
			{MemberType: service.ActorAgent, MemberID: agentA, Role: "leader"},
			{MemberType: service.ActorAgent, MemberID: agentB, Role: "member"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	parentIssue, err := f.issues.Create(aliceCtx, f.ws, aliceActor, service.IssueInput{
		Title:       new("Squad parent"),
		StatusKey:   new("in_progress"),
		SetAssignee: true,
		Assignee:    &service.Actor{Type: service.ActorSquad, ID: sq.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	pRuns0, err := f.q.ListLatestRunsForIssues(ctx, db.ListLatestRunsForIssuesParams{WorkspaceID: f.ws, IssueIds: []uuid.UUID{parentIssue.ID}})
	if err != nil || len(pRuns0) != 1 {
		t.Fatalf("squad parent initial run: %+v %v", pRuns0, err)
	}
	assertOrigin("squad leader initial run", pRuns0[0].ID, alice)
	bLeader := claimSpecific(pRuns0[0].ID)
	pLeader := runCtxFor(bLeader)
	subIssue, err := f.issues.Create(
		service.WithRunPrincipal(ctx, *pLeader, bLeader.RunToken),
		f.ws, service.Actor{Type: service.ActorAgent, ID: agentA},
		service.IssueInput{
			Title:       new("Squad child"),
			StatusKey:   new("in_progress"),
			ParentID:    new(pgconv.UUID(parentIssue.ID)),
			SetAssignee: true,
			Assignee:    &service.Actor{Type: service.ActorAgent, ID: agentB},
		},
	)
	if err != nil {
		t.Fatalf("create squad sub-issue: %v", err)
	}
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, bLeader.Run.ID, f.finishRequest("completed", "")); err != nil {
		t.Fatal(err)
	}
	subRuns, err := f.q.ListLatestRunsForIssues(ctx, db.ListLatestRunsForIssuesParams{WorkspaceID: f.ws, IssueIds: []uuid.UUID{subIssue.ID}})
	if err != nil || len(subRuns) != 1 {
		t.Fatalf("squad sub-issue run: %+v %v", subRuns, err)
	}
	assertOrigin("squad delegated sub-issue run", subRuns[0].ID, alice)
	bWorker := claimSpecific(subRuns[0].ID)
	pWorker := runCtxFor(bWorker)
	if _, err := f.issues.Move(service.WithRunPrincipal(ctx, *pWorker, bWorker.RunToken), f.ws, subIssue.Identifier, service.IssueMoveInput{StatusKey: "done"}); err != nil {
		t.Fatalf("worker complete sub-issue: %v", err)
	}
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, bWorker.Run.ID, f.finishRequest("completed", "")); err != nil {
		t.Fatal(err)
	}
	synthRun := queuedRunFor("parent synthesis", parentIssue.ID)
	if synthRun.TriggerKind != "children_completed" {
		t.Fatalf("expected children_completed run on parent, got %+v", synthRun)
	}
	assertOrigin("parent children_completed synthesis run", synthRun.ID, alice)
	bSynth := claimSpecific(synthRun.ID)
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, bSynth.Run.ID, f.finishRequest("completed", "")); err != nil {
		t.Fatal(err)
	}

	// 7. Held dependency release: Alice creates task waiting on blocker; owner completes blocker -> released run keeps Alice, not owner.
	blocker, err := f.issues.Create(ownerCtx, f.ws, f.actor, service.IssueInput{Title: new("Blocker"), StatusKey: new("todo")})
	if err != nil {
		t.Fatal(err)
	}
	held, err := f.issues.Create(aliceCtx, f.ws, aliceActor, service.IssueInput{
		Title:       new("Held by Alice"),
		StatusKey:   new("todo"),
		DependsOn:   []string{blocker.Identifier},
		SetAssignee: true,
		Assignee:    &service.Actor{Type: service.ActorAgent, ID: agentA},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.issues.Move(ownerCtx, f.ws, blocker.Identifier, service.IssueMoveInput{StatusKey: "done"}); err != nil {
		t.Fatal(err)
	}
	heldRuns, err := f.q.ListLatestRunsForIssues(ctx, db.ListLatestRunsForIssuesParams{WorkspaceID: f.ws, IssueIds: []uuid.UUID{held.ID}})
	if err != nil || len(heldRuns) != 1 {
		t.Fatalf("expected released run on held issue, got %+v %v", heldRuns, err)
	}
	assertOrigin("held dependency release run", heldRuns[0].ID, alice)
	bHeld := claimSpecific(heldRuns[0].ID)
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, bHeld.Run.ID, f.finishRequest("completed", "")); err != nil {
		t.Fatal(err)
	}

	// 8. Route failover (EnqueueFailoverRun) + parallel_review squad synthesis: both inherit Alice.
	routes := []service.FallbackRoute{
		{RuntimeID: f.claim.RuntimeID, Model: "fallback-model", OnErrors: []string{"quota_exceeded"}},
	}
	if _, err := f.agents.Update(ownerCtx, f.ws, agentC, service.AgentInput{FallbackRoutes: &routes}); err != nil {
		t.Fatalf("configure fallback route: %v", err)
	}
	failIssue, err := f.issues.Create(aliceCtx, f.ws, aliceActor, service.IssueInput{
		Title:       new("Failover task"),
		StatusKey:   new("in_progress"),
		SetAssignee: true,
		Assignee:    &service.Actor{Type: service.ActorAgent, ID: agentC},
	})
	if err != nil {
		t.Fatal(err)
	}
	failRun0 := queuedRunFor("failover initial", failIssue.ID)
	bFail0 := claimSpecific(failRun0.ID)
	finFailover, err := f.runs.FinishRun(ctx, f.ws, f.owner, bFail0.Run.ID, protocol.FinishRunRequest{
		RuntimeID: f.claim.RuntimeID, Generation: bFail0.Run.Generation,
		Outcome: "failed", FailureKind: "permanent", FailureCode: "quota_exceeded",
	})
	if err != nil || finFailover.RetryRunID == nil {
		t.Fatalf("trigger failover: %+v %v", finFailover, err)
	}
	assertOrigin("route failover run", *finFailover.RetryRunID, alice)
	bFail1 := claimSpecific(*finFailover.RetryRunID)
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, bFail1.Run.ID, f.finishRequest("completed", "")); err != nil {
		t.Fatal(err)
	}

	parSquad, err := squads.Create(ownerCtx, f.ws, f.owner, service.SquadInput{
		Name:          new("Parallel Squad"),
		LeaderAgentID: &agentA,
		Mode:          new("parallel_review"),
		Members: &[]service.SquadMemberInput{
			{MemberType: service.ActorAgent, MemberID: agentA, Role: "Lead"},
			{MemberType: service.ActorAgent, MemberID: agentB, Role: "Reviewer"},
		},
	})
	if err != nil {
		t.Fatalf("create parallel squad: %v", err)
	}
	parIssue, err := f.issues.Create(aliceCtx, f.ws, aliceActor, service.IssueInput{
		Title:       new("Parallel review task"),
		StatusKey:   new("in_progress"),
		SetAssignee: true,
		Assignee:    &service.Actor{Type: service.ActorSquad, ID: parSquad.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	parWorker := queuedRunFor("parallel squad worker", parIssue.ID)
	assertOrigin("parallel squad worker run", parWorker.ID, alice)
	bParWorker := claimSpecific(parWorker.ID)
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, bParWorker.Run.ID, f.finishRequest("completed", "")); err != nil {
		t.Fatal(err)
	}
	parSynth := queuedRunFor("parallel squad synthesis", parIssue.ID)
	if parSynth.TriggerKind != "squad_synthesis" {
		t.Fatalf("expected squad_synthesis run, got %+v", parSynth)
	}
	assertOrigin("parallel squad synthesis run", parSynth.ID, alice)
	bParSynth := claimSpecific(parSynth.ID)
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, bParSynth.Run.ID, f.finishRequest("completed", "")); err != nil {
		t.Fatal(err)
	}

	// 9. System-triggered run (no origin member) and downstream hop keep origin_user_id = NULL.
	sysIssue, err := f.issues.Create(ctx, f.ws, service.Actor{Type: "system", ID: uuid.New()}, service.IssueInput{
		Title:       new("Scheduled task"),
		StatusKey:   new("in_progress"),
		SetAssignee: true,
		Assignee:    &service.Actor{Type: service.ActorAgent, ID: agentA},
	})
	if err != nil {
		t.Fatal(err)
	}
	sysRuns, err := f.q.ListLatestRunsForIssues(ctx, db.ListLatestRunsForIssuesParams{WorkspaceID: f.ws, IssueIds: []uuid.UUID{sysIssue.ID}})
	if err != nil || len(sysRuns) != 1 {
		t.Fatalf("system initial run: %+v %v", sysRuns, err)
	}
	assertOrigin("system run", sysRuns[0].ID, uuid.Nil)
	bSys := claimSpecific(sysRuns[0].ID)
	pSys := runCtxFor(bSys)
	cSys, err := comments.CreateWithRouting(
		service.WithRunPrincipal(ctx, *pSys, bSys.RunToken),
		f.ws, sysIssue.Identifier,
		service.Actor{Type: service.ActorAgent, ID: agentA},
		service.CreateCommentInput{Body: fmt.Sprintf("[@AgentB](mention://agent/%s) assist", agentB)},
	)
	if err != nil || len(cSys.TriggeredRuns) != 1 {
		t.Fatalf("system downstream mention: %+v %v", cSys.TriggeredRuns, err)
	}
	assertOrigin("system downstream mention run", cSys.TriggeredRuns[0].ID, uuid.Nil)
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, bSys.Run.ID, f.finishRequest("completed", "")); err != nil {
		t.Fatal(err)
	}
	bSys2 := claimSpecific(cSys.TriggeredRuns[0].ID)
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, bSys2.Run.ID, f.finishRequest("completed", "")); err != nil {
		t.Fatal(err)
	}
}
