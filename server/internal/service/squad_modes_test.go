package service_test

import (
	"testing"

	"github.com/google/uuid"

	"baton/server/internal/service"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
	"baton/server/pkg/protocol"
)

type multiAgentSquadFixture struct {
	workflowFixture
	q        *db.Queries
	runtimes *service.RuntimeService
	agents   *service.AgentService
	squads   *service.SquadService
	issues   *service.IssueService
	comments *service.CommentService
	runs     *service.RunService
	actor    service.Actor
	runtime  service.Runtime
}

func newMultiAgentSquadFixture(t *testing.T) multiAgentSquadFixture {
	t.Helper()
	f := newWorkflowFixture(t)
	ctx := t.Context()
	q := db.New(f.pool)
	runtimes := service.NewRuntimeService(f.pool, q, statusClock)
	regInput := runtimeInput()
	regInput.Runtimes[0].MaxConcurrency = new(int32(8))
	reg, err := runtimes.Register(ctx, f.ws, f.owner, regInput)
	if err != nil {
		t.Fatal(err)
	}
	rt := reg.Runtimes[0]
	runs := service.NewRunService(f.pool, q, statusClock)
	f.Runs = runs
	agents := service.NewAgentService(f.pool, q, statusClock)
	agents.Runs = runs
	squads := service.NewSquadService(f.pool, q, statusClock)
	squads.Runs = runs
	issues := service.NewIssueService(f.pool, q, statusClock, f.statuses, &service.IssueDeleteHooks{RunService: runs})
	comments := service.NewCommentService(f.pool, q, statusClock, service.CommentHooks{})
	comments.Runs = runs
	return multiAgentSquadFixture{
		workflowFixture: f,
		q:               q,
		runtimes:        runtimes,
		agents:          agents,
		squads:          squads,
		issues:          issues,
		comments:        comments,
		runs:            runs,
		actor:           service.Actor{Type: service.ActorMember, ID: f.owner},
		runtime:         rt,
	}
}

func (f multiAgentSquadFixture) createBoundAgent(t *testing.T, name string) service.AgentResponse {
	t.Helper()
	a, err := f.agents.Create(t.Context(), f.ws, f.owner, service.AgentInput{
		Name:      &name,
		RuntimeID: new(pgconv.UUID(f.runtime.ID)),
	})
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func (f multiAgentSquadFixture) claimByRunID(t *testing.T, wantRunID uuid.UUID) *protocol.RunExecutionBundle {
	t.Helper()
	// Claim candidates up to 8 and return the requested one (or fail if not claimed).
	var others []*protocol.RunExecutionBundle
	_ = others
	b, err := f.runs.Claim(t.Context(), f.ws, f.owner, protocol.ClaimRequest{
		RuntimeID:  f.runtime.ID,
		Generation: f.runtime.Generation,
	})
	if err != nil || b == nil {
		t.Fatalf("Claim() = %v, %v", b, err)
	}
	if wantRunID != uuid.Nil && b.Run.ID != wantRunID {
		t.Fatalf("Claim() got run %s, want %s", b.Run.ID, wantRunID)
	}
	return b
}

func TestSquadParallelReviewFanoutAndSynthesis(t *testing.T) {
	t.Parallel()
	f := newMultiAgentSquadFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)

	leader := f.createBoundAgent(t, "Synthesizer Lead")
	rev1 := f.createBoundAgent(t, "Security Reviewer")
	rev2 := f.createBoundAgent(t, "Performance Reviewer")

	mode := "parallel_review"
	squad, err := f.squads.Create(ctx, f.ws, f.owner, service.SquadInput{
		Name:          new("Architecture Council"),
		Mode:          &mode,
		LeaderAgentID: &leader.ID,
		Members: &[]service.SquadMemberInput{
			{MemberType: service.ActorAgent, MemberID: leader.ID, Role: "Lead"},
			{MemberType: service.ActorAgent, MemberID: rev1.ID, Role: "Security"},
			{MemberType: service.ActorAgent, MemberID: rev2.ID, Role: "Performance"},
		},
	})
	if err != nil {
		t.Fatalf("create parallel_review squad: %v", err)
	}

	status := "in_progress"
	issue, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
		Title:       new("Review database sharding RFC"),
		StatusKey:   &status,
		SetAssignee: true,
		Assignee:    &service.Actor{Type: service.ActorSquad, ID: squad.ID},
	})
	if err != nil {
		t.Fatalf("create issue assigned to parallel_review squad: %v", err)
	}

	// Verify 2 squad_parallel runs were enqueued for rev1 & rev2, plus 2 parallel_fanout handoffs!
	queued, _, err := f.runs.List(ctx, f.ws, service.RunListInput{IssueRef: issue.Identifier})
	if err != nil || len(queued) != 2 {
		t.Fatalf("queued runs = %v, %v, want 2 parallel reviewer runs", queued, err)
	}
	seenAgents := map[uuid.UUID]bool{}
	for _, r := range queued {
		if r.TriggerKind != "squad_parallel" || r.SquadID.Bytes != squad.ID {
			t.Fatalf("unexpected run %+v", r)
		}
		seenAgents[r.AgentID] = true
	}
	if !seenAgents[rev1.ID] || !seenAgents[rev2.ID] {
		t.Fatalf("parallel runs agents = %v, want rev1 and rev2", seenAgents)
	}

	handoffs, err := f.q.ListSquadHandoffs(ctx, db.ListSquadHandoffsParams{WorkspaceID: f.ws, IssueID: issue.ID, PageSize: 20})
	if err != nil || len(handoffs) != 2 {
		t.Fatalf("fanout handoffs = %v, %v, want 2", handoffs, err)
	}
	for _, h := range handoffs {
		if h.Outcome != "parallel_fanout" || h.FromAgentID != leader.ID {
			t.Fatalf("unexpected fanout handoff %+v", h)
		}
	}

	// Claim both parallel runs simultaneously.
	b1 := f.claimByRunID(t, uuid.Nil)
	b2 := f.claimByRunID(t, uuid.Nil)

	// Reviewer 1 posts a structured review comment without @-mentions: must NOT prematurely trigger leader_return!
	p1, err := f.runs.AuthenticateRunToken(ctx, b1.RunToken)
	if err != nil {
		t.Fatal(err)
	}
	r1Ctx := service.WithRunPrincipal(ctx, p1, b1.RunToken)
	commentRes, err := f.comments.CreateWithRouting(r1Ctx, f.ws, issue.Identifier,
		service.Actor{Type: service.ActorAgent, ID: b1.Run.AgentID},
		service.CreateCommentInput{Body: "## Security Review\nLGTM with minor TLS check."})
	if err != nil {
		t.Fatalf("reviewer 1 comment: %v", err)
	}
	if len(commentRes.TriggeredRuns) != 0 {
		t.Fatalf("parallel reviewer comment prematurely triggered runs: %+v", commentRes.TriggeredRuns)
	}

	// Reviewer 1 finishes completed while Reviewer 2 is still active -> NO synthesis run yet!
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, b1.Run.ID, protocol.FinishRunRequest{
		RuntimeID: f.runtime.ID, Generation: f.runtime.Generation, Outcome: "completed",
	}); err != nil {
		t.Fatalf("finish reviewer 1: %v", err)
	}
	allRuns, _, err := f.runs.List(ctx, f.ws, service.RunListInput{IssueRef: issue.Identifier})
	if err != nil || len(allRuns) != 2 {
		t.Fatalf("runs after first reviewer finished = %d, want still 2", len(allRuns))
	}

	// Reviewer 2 finishes (even with permanent failure, e.g. budget exceeded) -> CountUnfinishedSquadParallelRuns == 0 -> enqueues squad_synthesis for leader!
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, b2.Run.ID, protocol.FinishRunRequest{
		RuntimeID: f.runtime.ID, Generation: f.runtime.Generation, Outcome: "failed", FailureKind: "permanent", FailureCode: "run_budget_exceeded",
	}); err != nil {
		t.Fatalf("finish reviewer 2: %v", err)
	}

	queuedSynth, _, err := f.runs.List(ctx, f.ws, service.RunListInput{IssueRef: issue.Identifier, Status: "queued"})
	if err != nil || len(queuedSynth) != 1 {
		t.Fatalf("queued runs after parallel reviewers finished = %v, %v, want 1 synthesis run", queuedSynth, err)
	}
	synthRun := queuedSynth[0]
	if synthRun.TriggerKind != "squad_synthesis" || synthRun.AgentID != leader.ID || synthRun.Status != "queued" {
		t.Fatalf("synthesis run = %+v, want queued squad_synthesis for leader", synthRun)
	}

	handoffs, err = f.q.ListSquadHandoffs(ctx, db.ListSquadHandoffsParams{WorkspaceID: f.ws, IssueID: issue.ID, PageSize: 20})
	if err != nil {
		t.Fatal(err)
	}
	foundSynthesisHandoff := false
	for _, h := range handoffs {
		if h.Outcome == "parallel_synthesis" && h.ToID == leader.ID && h.RunID.Bytes == synthRun.ID {
			foundSynthesisHandoff = true
		}
	}
	if !foundSynthesisHandoff {
		t.Fatalf("expected parallel_synthesis handoff in %+v", handoffs)
	}
}

func TestSquadParallelReviewFallbackWhenNoMembers(t *testing.T) {
	t.Parallel()
	f := newMultiAgentSquadFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)

	leader := f.createBoundAgent(t, "Solo Lead")
	mode := "parallel_review"
	squad, err := f.squads.Create(ctx, f.ws, f.owner, service.SquadInput{
		Name:          new("Solo Parallel Squad"),
		Mode:          &mode,
		LeaderAgentID: &leader.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	status := "todo"
	issue, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
		Title:       new("Fallback test"),
		StatusKey:   &status,
		SetAssignee: true,
		Assignee:    &service.Actor{Type: service.ActorSquad, ID: squad.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	runs, _, err := f.runs.List(ctx, f.ws, service.RunListInput{IssueRef: issue.Identifier})
	if err != nil || len(runs) != 1 || runs[0].AgentID != leader.ID || runs[0].TriggerKind != "assign" {
		t.Fatalf("solo parallel_review fallback runs = %+v, %v", runs, err)
	}
}

func TestSquadMakerCheckerFullLoop(t *testing.T) {
	t.Parallel()
	f := newMultiAgentSquadFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)

	review, err := f.statuses.Create(ctx, f.ws, service.CreateStatusInput{
		Name: "QA Review", Category: "started", Color: "#3366FF",
	})
	if err != nil {
		t.Fatal(err)
	}
	f.addDefaultStep(t, review.Key)

	checker := f.createBoundAgent(t, "Checker Reviewer")
	maker := f.createBoundAgent(t, "Maker Builder")
	backup := f.createBoundAgent(t, "Secondary Builder")

	mode := "maker_checker"
	squad, err := f.squads.Create(ctx, f.ws, f.owner, service.SquadInput{
		Name:          new("Verified Engineering"),
		Mode:          &mode,
		LeaderAgentID: &checker.ID,
		Members: &[]service.SquadMemberInput{
			{MemberType: service.ActorAgent, MemberID: checker.ID, Role: "Checker"},
			{MemberType: service.ActorAgent, MemberID: maker.ID, Role: "Primary Maker"},
			{MemberType: service.ActorAgent, MemberID: backup.ID, Role: "Backup"},
		},
	})
	if err != nil {
		t.Fatalf("create maker_checker squad: %v", err)
	}

	status := "in_progress"
	issue, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
		Title:       new("Implement rate limiter"),
		StatusKey:   &status,
		SetAssignee: true,
		Assignee:    &service.Actor{Type: service.ActorSquad, ID: squad.ID},
	})
	if err != nil {
		t.Fatalf("create issue assigned to maker_checker squad: %v", err)
	}

	// Step 1: Initial trigger dispatches Maker (first active non-leader by position) with trigger_kind = "squad_dispatch".
	runs, _, err := f.runs.List(ctx, f.ws, service.RunListInput{IssueRef: issue.Identifier})
	if err != nil || len(runs) != 1 || runs[0].AgentID != maker.ID || runs[0].TriggerKind != "squad_dispatch" {
		t.Fatalf("initial maker_checker run = %+v, %v, want Maker with squad_dispatch", runs, err)
	}

	// Step 2: Maker claims, posts implementation summary without @-mentions, and finishes completed -> Checker auto-enqueued with squad_review!
	makerBundle := f.claimByRunID(t, runs[0].ID)
	makerPrincipal, err := f.runs.AuthenticateRunToken(ctx, makerBundle.RunToken)
	if err != nil {
		t.Fatal(err)
	}
	makerCtx := service.WithRunPrincipal(ctx, makerPrincipal, makerBundle.RunToken)
	if _, err := f.comments.CreateWithRouting(makerCtx, f.ws, issue.Identifier,
		service.Actor{Type: service.ActorAgent, ID: maker.ID},
		service.CreateCommentInput{Body: "Implemented token-bucket rate limiter and unit tests."}); err != nil {
		t.Fatalf("maker summary comment: %v", err)
	}
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, makerBundle.Run.ID, protocol.FinishRunRequest{
		RuntimeID: f.runtime.ID, Generation: f.runtime.Generation, Outcome: "completed",
	}); err != nil {
		t.Fatalf("finish maker run 1: %v", err)
	}

	runs, _, err = f.runs.List(ctx, f.ws, service.RunListInput{IssueRef: issue.Identifier, Status: "queued"})
	if err != nil || len(runs) != 1 || runs[0].AgentID != checker.ID || runs[0].TriggerKind != "squad_review" {
		t.Fatalf("expected queued Checker squad_review run, got %+v, %v", runs, err)
	}

	// Step 3: Checker claims squad_review, finds an edge case, @-mentions Maker -> dispatches Maker and records maker_checker_return!
	checkerBundle := f.claimByRunID(t, runs[0].ID)
	checkerPrincipal, err := f.runs.AuthenticateRunToken(ctx, checkerBundle.RunToken)
	if err != nil {
		t.Fatal(err)
	}
	checkerCtx := service.WithRunPrincipal(ctx, checkerPrincipal, checkerBundle.RunToken)
	returnComment, err := f.comments.CreateWithRouting(checkerCtx, f.ws, issue.Identifier,
		service.Actor{Type: service.ActorAgent, ID: checker.ID},
		service.CreateCommentInput{Body: "Please handle burst=0 in " + mentionRunTarget("agent", maker.ID)})
	if err != nil {
		t.Fatalf("checker return comment: %v", err)
	}
	if len(returnComment.TriggeredRuns) != 1 || returnComment.TriggeredRuns[0].AgentID != maker.ID || returnComment.TriggeredRuns[0].TriggerKind != "squad_dispatch" {
		t.Fatalf("checker mention routing = %+v", returnComment.TriggeredRuns)
	}
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, checkerBundle.Run.ID, protocol.FinishRunRequest{
		RuntimeID: f.runtime.ID, Generation: f.runtime.Generation, Outcome: "completed",
	}); err != nil {
		t.Fatal(err)
	}

	// Step 4: Maker fixes burst=0, finishes completed -> Checker gets second squad_review -> Checker approves and moves issue to in_review -> records maker_checker_pass!
	makerBundle2 := f.claimByRunID(t, returnComment.TriggeredRuns[0].ID)
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, makerBundle2.Run.ID, protocol.FinishRunRequest{
		RuntimeID: f.runtime.ID, Generation: f.runtime.Generation, Outcome: "completed",
	}); err != nil {
		t.Fatal(err)
	}

	runs, _, err = f.runs.List(ctx, f.ws, service.RunListInput{IssueRef: issue.Identifier, Status: "queued"})
	if err != nil || len(runs) != 1 || runs[0].AgentID != checker.ID || runs[0].TriggerKind != "squad_review" {
		t.Fatalf("expected second Checker squad_review run, got %+v, %v", runs, err)
	}
	checkerBundle2 := f.claimByRunID(t, runs[0].ID)
	checkerPrincipal2, err := f.runs.AuthenticateRunToken(ctx, checkerBundle2.RunToken)
	if err != nil {
		t.Fatal(err)
	}
	checkerCtx2 := service.WithRunPrincipal(ctx, checkerPrincipal2, checkerBundle2.RunToken)
	if _, err := f.issues.Move(checkerCtx2, f.ws, issue.Identifier, service.IssueMoveInput{StatusKey: "qa_review"}); err != nil {
		t.Fatalf("checker move issue to qa_review: %v", err)
	}
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, checkerBundle2.Run.ID, protocol.FinishRunRequest{
		RuntimeID: f.runtime.ID, Generation: f.runtime.Generation, Outcome: "completed",
	}); err != nil {
		t.Fatal(err)
	}

	handoffs, err := f.q.ListSquadHandoffs(ctx, db.ListSquadHandoffsParams{WorkspaceID: f.ws, IssueID: issue.ID, PageSize: 20})
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, h := range handoffs {
		counts[h.Outcome]++
	}
	if counts["maker_checker_review"] != 2 || counts["maker_checker_return"] != 1 || counts["maker_checker_pass"] != 1 {
		t.Fatalf("maker_checker handoff outcomes = %v, want 2 review, 1 return, 1 pass", counts)
	}
}
