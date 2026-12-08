package service_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/google/uuid"

	"baton/server/internal/service"
	"baton/server/internal/testutil"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
	"baton/server/pkg/protocol"
)

func TestChainedRunVisibilityFollowsOriginMemberInServices(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := t.Context()
	f.issues.Runs = f.runs

	alice := createWorkspaceUser(t, f.q, "alice-vis@example.test")
	bob := createWorkspaceUser(t, f.q, "bob-vis@example.test")
	testutil.AddWorkspaceMember(t, f.pool, f.ws, alice, service.RoleMember)
	testutil.AddWorkspaceMember(t, f.pool, f.ws, bob, service.RoleMember)

	ownerCtx := service.WithViewer(service.WithMemberActor(ctx, f.owner), f.owner, service.RoleOwner)
	aliceCtx := service.WithViewer(service.WithMemberActor(ctx, alice), alice, service.RoleMember)
	bobCtx := service.WithViewer(service.WithMemberActor(ctx, bob), bob, service.RoleMember)
	aliceActor := service.Actor{Type: service.ActorMember, ID: alice}
	bobActor := service.Actor{Type: service.ActorMember, ID: bob}

	createBoundAgent := func(creatorCtxUser uuid.UUID, role, name, visibility string, shared []uuid.UUID) uuid.UUID {
		t.Helper()
		c := service.WithViewer(service.WithMemberActor(ctx, creatorCtxUser), creatorCtxUser, role)
		in := service.AgentInput{
			Name:       &name,
			RuntimeID:  new(pgconv.UUID(f.claim.RuntimeID)),
			Visibility: &visibility,
		}
		if shared != nil {
			in.SharedUserIDs = &shared
		}
		ag, err := f.agents.Create(c, f.ws, creatorCtxUser, in)
		if err != nil {
			t.Fatalf("create agent %s: %v", name, err)
		}
		return ag.ID
	}

	agentA := f.agent
	agentB := createBoundAgent(f.owner, service.RoleOwner, "AgentB", service.AgentVisibilityWorkspace, nil)
	agentC := createBoundAgent(f.owner, service.RoleOwner, "AgentC", service.AgentVisibilityWorkspace, nil)
	alicePrivateAgent := createBoundAgent(alice, service.RoleMember, "AlicePrivate", service.AgentVisibilityPrivate, nil)
	bobPrivateAgent := createBoundAgent(bob, service.RoleMember, "BobPrivate", service.AgentVisibilityPrivate, nil)
	aliceSharedAgent := createBoundAgent(f.owner, service.RoleOwner, "AliceShared", service.AgentVisibilityMembers, []uuid.UUID{alice})
	bobSharedAgent := createBoundAgent(f.owner, service.RoleOwner, "BobShared", service.AgentVisibilityMembers, []uuid.UUID{bob})

	claimSpecific := func(wantRunID uuid.UUID) (protocol.RunExecutionBundle, service.RunPrincipal) {
		t.Helper()
		b, err := f.runs.Claim(ctx, f.ws, f.owner, f.claim)
		if err != nil || b == nil || b.Run.ID != wantRunID {
			t.Fatalf("claim run %s: got %+v (%v)", wantRunID, b, err)
		}
		if _, err := f.runs.StartRun(ctx, f.ws, f.owner, b.Run.ID, protocol.StartRunRequest{
			RuntimeID: f.claim.RuntimeID, Generation: b.Run.Generation,
		}); err != nil {
			t.Fatalf("start run %s: %v", b.Run.ID, err)
		}
		p, err := f.runs.AuthenticateRunToken(ctx, b.RunToken)
		if err != nil {
			t.Fatalf("authenticate run %s: %v", b.Run.ID, err)
		}
		return *b, p
	}

	projects := service.NewProjectService(f.pool, f.q, statusClock, nil)
	docs := service.NewDocService(f.pool, f.q, nil, nil, statusClock)
	comments := service.NewCommentService(f.pool, f.q, statusClock, service.CommentHooks{})
	peerAsks := service.NewPeerAskService(f.pool, f.q, f.runs, statusClock)

	alicePriv, err := projects.Create(aliceCtx, f.ws, alice, service.ProjectInput{Name: new("Alice Secret"), Visibility: new(service.ProjectVisibilityPrivate)})
	if err != nil {
		t.Fatal(err)
	}
	bobPriv, err := projects.Create(bobCtx, f.ws, bob, service.ProjectInput{Name: new("Bob Secret"), Visibility: new(service.ProjectVisibilityPrivate)})
	if err != nil {
		t.Fatal(err)
	}
	pubProj, err := projects.Create(ownerCtx, f.ws, f.owner, service.ProjectInput{Name: new("Workspace Public"), Visibility: new(service.ProjectVisibilityWorkspace)})
	if err != nil {
		t.Fatal(err)
	}

	aliceSecretIssue, err := f.issues.Create(aliceCtx, f.ws, aliceActor, service.IssueInput{
		Title: new("Alice private task"), ProjectID: new(pgconv.UUID(alicePriv.ID)),
	})
	if err != nil {
		t.Fatal(err)
	}
	bobSecretIssue, err := f.issues.Create(bobCtx, f.ws, bobActor, service.IssueInput{
		Title: new("Bob private task"), ProjectID: new(pgconv.UUID(bobPriv.ID)),
	})
	if err != nil {
		t.Fatal(err)
	}
	aliceDoc, err := docs.Create(aliceCtx, f.ws, aliceActor, service.CreateDocInput{Title: "Alice doc", ProjectID: &alicePriv.ID})
	if err != nil {
		t.Fatal(err)
	}
	bobDoc, err := docs.Create(bobCtx, f.ws, bobActor, service.CreateDocInput{Title: "Bob doc", ProjectID: &bobPriv.ID})
	if err != nil {
		t.Fatal(err)
	}

	// Build a 3-hop chain started by Alice on a public project issue: Alice -> AgentA -> AgentB -> AgentC.
	chainIssue, err := f.issues.Create(aliceCtx, f.ws, aliceActor, service.IssueInput{
		Title:       new("Public chain task"),
		StatusKey:   new("in_progress"),
		ProjectID:   new(pgconv.UUID(pubProj.ID)),
		SetAssignee: true,
		Assignee:    &service.Actor{Type: service.ActorAgent, ID: agentA},
	})
	if err != nil {
		t.Fatal(err)
	}
	r0, err := f.q.ListRuns(ctx, db.ListRunsParams{WorkspaceID: f.ws, IssueID: pgconv.UUID(chainIssue.ID), FilterStatus: "queued", PageSize: 5})
	if err != nil || len(r0) != 1 {
		t.Fatalf("hop 1 queued: %+v %v", r0, err)
	}
	b1, p1 := claimSpecific(r0[0].ID)
	c1, err := comments.CreateWithRouting(
		service.WithRunPrincipal(ctx, p1, b1.RunToken),
		f.ws, chainIssue.Identifier, service.Actor{Type: service.ActorAgent, ID: agentA},
		service.CreateCommentInput{Body: fmt.Sprintf("[@AgentB](mention://agent/%s) hop 2", agentB)},
	)
	if err != nil || len(c1.TriggeredRuns) != 1 {
		t.Fatalf("hop 1 -> 2: %+v %v", c1.TriggeredRuns, err)
	}
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, b1.Run.ID, f.finishRequest("completed", "")); err != nil {
		t.Fatal(err)
	}

	b2, p2 := claimSpecific(c1.TriggeredRuns[0].ID)
	hop2Ctx := service.WithRunPrincipal(ctx, p2, b2.RunToken)

	// Hop 2 sees Alice's private project, issue, and doc, and gets NotFound for Bob's.
	if _, err := projects.Get(hop2Ctx, f.ws, alicePriv.ID); err != nil {
		t.Fatalf("hop 2 read Alice private project: %v", err)
	}
	if _, err := projects.Get(hop2Ctx, f.ws, bobPriv.ID); !errors.Is(err, service.ErrProjectNotFound) {
		t.Fatalf("hop 2 read Bob private project = %v, want ErrProjectNotFound", err)
	}
	if _, err := f.issues.Get(hop2Ctx, f.ws, aliceSecretIssue.Identifier); err != nil {
		t.Fatalf("hop 2 read Alice private issue: %v", err)
	}
	if _, err := f.issues.Get(hop2Ctx, f.ws, bobSecretIssue.Identifier); !errors.Is(err, service.ErrIssueNotFound) {
		t.Fatalf("hop 2 read Bob private issue = %v, want ErrIssueNotFound", err)
	}
	if _, err := docs.Get(hop2Ctx, f.ws, aliceDoc.ID); err != nil {
		t.Fatalf("hop 2 read Alice private doc: %v", err)
	}
	if _, err := docs.Get(hop2Ctx, f.ws, bobDoc.ID); !errors.Is(err, service.ErrDocNotFound) {
		t.Fatalf("hop 2 read Bob private doc = %v, want ErrDocNotFound", err)
	}

	// Peer ask on hop 2: disallowed to Bob's private/shared agents, allowed to Alice's private/shared agents.
	for _, deniedAgent := range []uuid.UUID{bobPrivateAgent, bobSharedAgent} {
		if _, err := peerAsks.Ask(hop2Ctx, f.ws, chainIssue.Identifier, service.CreatePeerAskInput{
			TargetAgentID: deniedAgent, Body: "Can you help?",
		}); err == nil {
			t.Fatalf("hop 2 peer ask to inaccessible agent %s succeeded, want validation refusal", deniedAgent)
		}
	}
	for _, allowedAgent := range []uuid.UUID{alicePrivateAgent, aliceSharedAgent} {
		res, err := peerAsks.Ask(hop2Ctx, f.ws, chainIssue.Identifier, service.CreatePeerAskInput{
			TargetAgentID: allowedAgent, Body: "Check this for Alice",
		})
		if err != nil || res.PeerAsk.TargetRunID == nil {
			t.Fatalf("hop 2 peer ask to accessible agent %s: %+v %v", allowedAgent, res, err)
		}
		targetBundle, _ := claimSpecific(*res.PeerAsk.TargetRunID)
		if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, targetBundle.Run.ID, protocol.FinishRunRequest{
			RuntimeID: f.claim.RuntimeID, Generation: targetBundle.Run.Generation, Outcome: "completed", FinalText: "done",
		}); err != nil {
			t.Fatal(err)
		}
	}

	// Hop 2 -> Hop 3 mention, then test completion reviewer fallback on Hop 3 (without walking chain).
	c2, err := comments.CreateWithRouting(
		hop2Ctx, f.ws, chainIssue.Identifier, service.Actor{Type: service.ActorAgent, ID: agentB},
		service.CreateCommentInput{Body: fmt.Sprintf("[@AgentC](mention://agent/%s) hop 3", agentC)},
	)
	if err != nil || len(c2.TriggeredRuns) != 1 {
		t.Fatalf("hop 2 -> 3: %+v %v", c2.TriggeredRuns, err)
	}
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, b2.Run.ID, f.finishRequest("completed", "")); err != nil {
		t.Fatal(err)
	}
	// Clear any peer_reply run queued on agentB before claiming hop 3.
	if rem, _ := f.q.ListRuns(ctx, db.ListRunsParams{WorkspaceID: f.ws, IssueID: pgconv.UUID(chainIssue.ID), FilterStatus: "queued", PageSize: 10}); len(rem) > 0 {
		for _, r := range rem {
			if r.ID != c2.TriggeredRuns[0].ID {
				if _, err := f.runs.CancelRun(ownerCtx, f.ws, r.ID); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	b3, p3 := claimSpecific(c2.TriggeredRuns[0].ID)
	hop3Ctx := service.WithRunPrincipal(ctx, p3, b3.RunToken)

	// Enable "reviewed" completion policy so Hop 3 closing an agent-created issue resolves Alice via stored origin_user_id.
	wsSvc := service.NewWorkspaceService(f.pool, f.q, statusClock)
	if _, err := wsSvc.Update(ownerCtx, f.ws, f.actor, service.UpdateWorkspaceInput{AgentIssueCompletion: new(service.AgentIssueCompletionReviewed)}); err != nil {
		t.Fatal(err)
	}
	// Clear owner_id, assign agentC, and set creator_type='agent' on chainIssue so reviewer fallback reaches step 3 (origin member = alice).
	if _, err := f.pool.Exec(ctx, `UPDATE issues SET owner_id = NULL, creator_type = 'agent', creator_id = $1, assignee_type = 'agent', assignee_id = $2 WHERE id = $3`, agentA, agentC, chainIssue.ID); err != nil {
		t.Fatal(err)
	}
	moved, err := f.issues.Move(hop3Ctx, f.ws, chainIssue.Identifier, service.IssueMoveInput{StatusKey: "done"})
	if err != nil {
		t.Fatalf("hop 3 completion move: %v", err)
	}
	if moved.CompletionReview == nil || moved.CompletionReview.Reviewer.ID != alice {
		t.Fatalf("hop 3 completion reviewer = %+v, want alice (%s)", moved.CompletionReview, alice)
	}
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, b3.Run.ID, f.finishRequest("completed", "")); err != nil {
		t.Fatal(err)
	}
	if _, err := wsSvc.Update(ownerCtx, f.ws, f.actor, service.UpdateWorkspaceInput{AgentIssueCompletion: new(service.AgentIssueCompletionAllowed)}); err != nil {
		t.Fatal(err)
	}

	// Bound issue & bound project exemption: squad leader bound to an issue in Private Project P1 keeps access after Alice is removed from P1.
	sharedPriv, err := projects.Create(ownerCtx, f.ws, f.owner, service.ProjectInput{Name: new("Shared Secret"), Visibility: new(service.ProjectVisibilityPrivate)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := projects.AddMember(ownerCtx, f.ws, sharedPriv.ID, f.owner, service.RoleOwner, service.AddProjectMemberInput{UserID: alice, Role: service.ProjectRoleMember}); err != nil {
		t.Fatal(err)
	}
	siblingSecretIssue, err := f.issues.Create(ownerCtx, f.ws, f.actor, service.IssueInput{
		Title: new("Unrelated sibling in Shared Secret"), ProjectID: new(pgconv.UUID(sharedPriv.ID)),
	})
	if err != nil {
		t.Fatal(err)
	}
	squads := service.NewSquadService(f.pool, f.q, statusClock)
	sq, err := squads.Create(ownerCtx, f.ws, f.owner, service.SquadInput{
		Name:          new("Bound Squad"),
		LeaderAgentID: &agentA,
		Mode:          new("leader_dispatch"),
		Members: &[]service.SquadMemberInput{
			{MemberType: service.ActorAgent, MemberID: agentA, Role: "Lead"},
			{MemberType: service.ActorAgent, MemberID: agentB, Role: "Worker"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	boundIssue, err := f.issues.Create(aliceCtx, f.ws, aliceActor, service.IssueInput{
		Title:       new("Alice bound task"),
		StatusKey:   new("in_progress"),
		ProjectID:   new(pgconv.UUID(sharedPriv.ID)),
		SetAssignee: true,
		Assignee:    &service.Actor{Type: service.ActorSquad, ID: sq.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	bRuns, err := f.q.ListRuns(ctx, db.ListRunsParams{WorkspaceID: f.ws, IssueID: pgconv.UUID(boundIssue.ID), FilterStatus: "queued", PageSize: 5})
	if err != nil || len(bRuns) != 1 {
		t.Fatalf("bound squad run: %+v %v", bRuns, err)
	}
	// Remove Alice from sharedPriv BEFORE authenticating/running!
	if err := projects.RemoveMember(ownerCtx, f.ws, sharedPriv.ID, alice, f.owner, service.RoleOwner); err != nil {
		t.Fatal(err)
	}
	bBound, pBound := claimSpecific(bRuns[0].ID)
	boundCtx := service.WithRunPrincipal(ctx, pBound, bBound.RunToken)

	// Bound issue and its project remain readable and writable; other private projects and sibling issues do not.
	if _, err := f.issues.Get(boundCtx, f.ws, boundIssue.Identifier); err != nil {
		t.Fatalf("bound run read own issue after origin lost project access: %v", err)
	}
	if _, err := f.issues.Update(boundCtx, f.ws, boundIssue.Identifier, service.IssueInput{Description: new("Updated while bound")}); err != nil {
		t.Fatalf("bound run update own issue: %v", err)
	}
	if _, err := projects.Get(boundCtx, f.ws, sharedPriv.ID); err != nil {
		t.Fatalf("bound run read own issue's project: %v", err)
	}
	listedProjects, _, err := projects.List(boundCtx, f.ws)
	if err != nil {
		t.Fatalf("bound run list projects: %v", err)
	}
	var sawBoundProj, sawBobProj bool
	for _, item := range listedProjects {
		if item.ID == sharedPriv.ID {
			sawBoundProj = true
		}
		if item.ID == bobPriv.ID {
			sawBobProj = true
		}
	}
	if !sawBoundProj || sawBobProj {
		t.Fatalf("bound run project list: sawBound=%t sawBob=%t", sawBoundProj, sawBobProj)
	}
	// Squad leader can still create and read a direct sub-issue under boundIssue in sharedPriv!
	subIssue, err := f.issues.Create(boundCtx, f.ws, service.Actor{Type: service.ActorAgent, ID: agentA}, service.IssueInput{
		Title:       new("Bound sub-issue"),
		StatusKey:   new("todo"),
		ParentID:    new(pgconv.UUID(boundIssue.ID)),
		SetAssignee: true,
		Assignee:    &service.Actor{Type: service.ActorAgent, ID: agentB},
	})
	if err != nil {
		t.Fatalf("bound squad leader create sub-issue in bound project: %v", err)
	}
	if _, err := f.issues.Get(boundCtx, f.ws, subIssue.Identifier); err != nil {
		t.Fatalf("bound squad leader read own sub-issue: %v", err)
	}
	// Unrelated sibling issue in sharedPriv and Bob's private project remain hidden!
	if _, err := f.issues.Get(boundCtx, f.ws, siblingSecretIssue.Identifier); !errors.Is(err, service.ErrIssueNotFound) {
		t.Fatalf("bound run read unrelated sibling issue = %v, want ErrIssueNotFound", err)
	}
	if _, err := projects.Get(boundCtx, f.ws, bobPriv.ID); !errors.Is(err, service.ErrProjectNotFound) {
		t.Fatalf("bound run read other private project = %v, want ErrProjectNotFound", err)
	}
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, bBound.Run.ID, f.finishRequest("completed", "")); err != nil {
		t.Fatal(err)
	}
	// Cancel queued subIssue worker run so our runtime stays clean for the no-origin check below.
	if subRem, _ := f.q.ListRuns(ctx, db.ListRunsParams{WorkspaceID: f.ws, IssueID: pgconv.UUID(subIssue.ID), FilterStatus: "queued", PageSize: 5}); len(subRem) > 0 {
		for _, r := range subRem {
			if _, err := f.runs.CancelRun(ownerCtx, f.ws, r.ID); err != nil {
				t.Fatal(err)
			}
		}
	}

	// Run with NO origin member (origin_user_id IS NULL): keeps existing workspace-wide project/issue behaviour and public-only doc/agent behaviour.
	sysIssue, err := f.issues.Create(ctx, f.ws, service.Actor{Type: "system", ID: uuid.New()}, service.IssueInput{
		Title:       new("System scheduled task"),
		StatusKey:   new("in_progress"),
		ProjectID:   new(pgconv.UUID(pubProj.ID)),
		SetAssignee: true,
		Assignee:    &service.Actor{Type: service.ActorAgent, ID: agentA},
	})
	if err != nil {
		t.Fatal(err)
	}
	sysQueued, err := f.q.ListRuns(ctx, db.ListRunsParams{WorkspaceID: f.ws, IssueID: pgconv.UUID(sysIssue.ID), FilterStatus: "queued", PageSize: 5})
	if err != nil || len(sysQueued) != 1 {
		t.Fatalf("system queued run: %+v %v", sysQueued, err)
	}
	bSys, pSys := claimSpecific(sysQueued[0].ID)
	sysCtx := service.WithRunPrincipal(ctx, pSys, bSys.RunToken)
	if _, err := projects.Get(sysCtx, f.ws, bobPriv.ID); err != nil {
		t.Fatalf("no-origin run read project = %v, want unchanged workspace-wide access", err)
	}
	if _, err := docs.Get(sysCtx, f.ws, bobDoc.ID); !errors.Is(err, service.ErrDocNotFound) {
		t.Fatalf("no-origin run read private doc = %v, want ErrDocNotFound", err)
	}
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, bSys.Run.ID, f.finishRequest("completed", "")); err != nil {
		t.Fatal(err)
	}
}
