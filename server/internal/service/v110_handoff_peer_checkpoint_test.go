package service_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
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

type v110Clock struct {
	mu  sync.Mutex
	now time.Time
}

func newV110Clock() *v110Clock {
	return &v110Clock{now: statusNow}
}

func (c *v110Clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *v110Clock) Advance(d time.Duration) time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
	return c.now
}

func registerTestRuntime(t *testing.T, svc *service.RuntimeService, wsID, ownerID uuid.UUID, machineID, cliKind string) service.Runtime {
	t.Helper()
	res, err := svc.Register(t.Context(), wsID, ownerID, service.RegisterRuntimesInput{
		MachineID:    machineID,
		MachineName:  machineID,
		BootID:       uuid.New(),
		DaemonSecret: "secret-" + machineID,
		Runtimes: []service.RegisterRuntimeInput{{
			CLIKind:        cliKind,
			CLIVersion:     "1.0",
			MaxConcurrency: new(int32(4)),
		}},
	})
	if err != nil || len(res.Runtimes) != 1 {
		t.Fatalf("register runtime %s: %v", machineID, err)
	}
	return res.Runtimes[0]
}

func TestPerHarnessChatSwitchingSerializationAndDeltaSync(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	ctx := t.Context()
	q := db.New(f.pool)
	clk := newV110Clock()
	publisher := &testutil.RecordingPublisher{}

	runtimeSvc := service.NewRuntimeService(f.pool, q, clk.Now)
	rt1 := registerTestRuntime(t, runtimeSvc, f.ws, f.owner, "machine-a", "test-harness-a")
	rt2 := registerTestRuntime(t, runtimeSvc, f.ws, f.owner, "machine-b", "test-harness-b")

	agentSvc := service.NewAgentService(f.pool, q, clk.Now)
	agent, err := agentSvc.Create(ctx, f.ws, f.owner, service.AgentInput{
		Name:      new("Baton"),
		RuntimeID: new(pgconv.UUID(rt1.ID)),
	})
	if err != nil {
		t.Fatalf("create Baton: %v", err)
	}
	switchRuntime := func(runtimeID uuid.UUID) {
		t.Helper()
		if _, err := agentSvc.Update(ctx, f.ws, agent.ID, service.AgentInput{RuntimeID: new(pgconv.UUID(runtimeID))}); err != nil {
			t.Fatal(err)
		}
	}

	runs := service.NewRunService(f.pool, q, clk.Now)
	runs.SetPublisher(publisher)
	chats := service.NewChatService(f.pool, q, clk.Now, runs)
	chats.SetPublisher(publisher)
	wakeups := service.NewWakeupService(f.pool, q, runs, clk.Now, nil)
	wakeups.SetPublisher(publisher)

	teammate := createWorkspaceUser(t, q, "chat-teammate@example.com")
	testutil.AddWorkspaceMember(t, f.pool, f.ws, teammate, service.RoleMember)

	chat, err := chats.Create(ctx, f.ws, f.owner, service.CreateChatInput{
		AgentID:    agent.ID,
		Title:      "Architecture & Implementation Handoff",
		Visibility: service.ChatVisibilityWorkspace,
	})
	if err != nil {
		t.Fatalf("create shared chat: %v", err)
	}

	if _, err := chats.Update(ctx, f.ws, teammate, chat.ID, service.UpdateChatInput{Title: new("Hijack")}); !errors.Is(err, service.ErrChatForbidden) {
		t.Fatalf("teammate title update = %v, want ErrChatForbidden", err)
	}

	clk.Advance(time.Second)
	turn1, err := chats.SendMessage(ctx, f.ws, f.owner, chat.ID, service.SendChatMessageInput{
		Body: "Design the multi-agent chat handoff schema",
	})
	if err != nil || turn1.Run == nil || turn1.Run.AgentID != agent.ID {
		t.Fatalf("send turn 1 = %+v, %v", turn1, err)
	}
	bundle1, err := runs.Claim(ctx, f.ws, f.owner, protocol.ClaimRequest{RuntimeID: rt1.ID, Generation: rt1.Generation})
	if err != nil || bundle1 == nil {
		t.Fatalf("claim turn 1 = %v, %v", bundle1, err)
	}
	if bundle1.Chat.SessionSynced || bundle1.Run.SessionID != "" {
		t.Fatalf("expected cold session on turn 1, got synced=%v session=%q", bundle1.Chat.SessionSynced, bundle1.Run.SessionID)
	}
	if _, err := runs.StartRun(ctx, f.ws, f.owner, bundle1.Run.ID, protocol.StartRunRequest{RuntimeID: rt1.ID, Generation: rt1.Generation, Steerable: true}); err != nil {
		t.Fatalf("start turn 1: %v", err)
	}
	clk.Advance(time.Second)
	if _, err := runs.FinishRun(ctx, f.ws, f.owner, bundle1.Run.ID, protocol.FinishRunRequest{
		RuntimeID:  rt1.ID,
		Generation: rt1.Generation,
		Outcome:    "completed",
		SessionID:  "codex-s1",
		FinalText:  "Use composite primary key (chat_id, agent_id, runtime_id) with synced_turn_seq.",
	}); err != nil {
		t.Fatalf("finish turn 1: %v", err)
	}

	switchRuntime(rt2.ID)
	clk.Advance(time.Second)
	turn2, err := chats.SendMessage(ctx, f.ws, f.owner, chat.ID, service.SendChatMessageInput{
		Body: "Implement the SQL migration based on Architect's plan",
	})
	if err != nil || turn2.Run == nil || turn2.Run.AgentID != agent.ID {
		t.Fatalf("send turn 2 to second harness = %+v, %v", turn2, err)
	}
	detailAfterSwitch, err := chats.Get(ctx, f.ws, f.owner, chat.ID, service.ChatGetInput{})
	if err != nil || detailAfterSwitch.Chat.AgentID != agent.ID {
		t.Fatalf("chat default agent after turn 2 = %v, %v; want %v", detailAfterSwitch.Chat.AgentID, err, agent.ID)
	}

	bundle2, err := runs.Claim(ctx, f.ws, f.owner, protocol.ClaimRequest{RuntimeID: rt2.ID, Generation: rt2.Generation})
	if err != nil || bundle2 == nil {
		t.Fatalf("claim turn 2 = %v, %v", bundle2, err)
	}
	if bundle2.Chat.SessionSynced || len(bundle2.Chat.History) != 2 {
		t.Fatalf("expected full history (2 msgs) for cold second harness, got synced=%v history=%d", bundle2.Chat.SessionSynced, len(bundle2.Chat.History))
	}
	if _, err := runs.StartRun(ctx, f.ws, f.owner, bundle2.Run.ID, protocol.StartRunRequest{RuntimeID: rt2.ID, Generation: rt2.Generation, Steerable: true}); err != nil {
		t.Fatalf("start turn 2: %v", err)
	}

	_, err = chats.SendMessage(ctx, f.ws, f.owner, chat.ID, service.SendChatMessageInput{
		Body: "Ambiguous busy send",
	})
	var busyErr *service.BusyRunError
	if !errors.As(err, &busyErr) || len(busyErr.BusyRecipients) != 1 || busyErr.BusyRecipients[0].AgentID != agent.ID {
		t.Fatalf("busy error recipients = %+v, %v; want second harness (%v)", busyErr, err, agent.ID)
	}

	clk.Advance(time.Second)
	steered, err := chats.SendMessage(ctx, f.ws, f.owner, chat.ID, service.SendChatMessageInput{
		Body:        "Also add an index on expires_at",
		BusyAction:  "steer",
		TargetRunID: &bundle2.Run.ID,
	})
	if err != nil || steered.RunInput == nil {
		t.Fatalf("steer second harness = %+v, %v", steered, err)
	}

	switchRuntime(rt1.ID)
	clk.Advance(time.Second)
	turn3, err := chats.SendMessage(ctx, f.ws, f.owner, chat.ID, service.SendChatMessageInput{
		Body:       "Review Implementer's migration",
		BusyAction: "queue",
	})
	if err != nil || turn3.Run == nil || turn3.Run.AgentID != agent.ID {
		t.Fatalf("queue turn 3 for Baton = %+v, %v", turn3, err)
	}

	blockedClaim, err := runs.Claim(ctx, f.ws, f.owner, protocol.ClaimRequest{RuntimeID: rt1.ID, Generation: rt1.Generation})
	if err != nil || blockedClaim != nil {
		t.Fatalf("expected per-chat serialization to block rt1 claim while rt2 active, got %v, %v", blockedClaim, err)
	}

	clk.Advance(time.Second)
	if _, err := runs.FinishRun(ctx, f.ws, f.owner, bundle2.Run.ID, protocol.FinishRunRequest{
		RuntimeID:  rt2.ID,
		Generation: rt2.Generation,
		Outcome:    "completed",
		SessionID:  "claude-s1",
		FinalText:  "Migration implemented with expires_at index.",
	}); err != nil {
		t.Fatalf("finish turn 2 after responder switch: %v", err)
	}

	bundle3, err := runs.Claim(ctx, f.ws, f.owner, protocol.ClaimRequest{RuntimeID: rt1.ID, Generation: rt1.Generation})
	if err != nil || bundle3 == nil {
		t.Fatalf("claim turn 3 = %v, %v", bundle3, err)
	}
	if bundle3.Run.SessionID != "codex-s1" || !bundle3.Chat.SessionSynced {
		t.Fatalf("turn 3 session = %q synced=%v, want codex-s1 & true", bundle3.Run.SessionID, bundle3.Chat.SessionSynced)
	}

	if len(bundle3.Chat.Delta) != 3 {
		t.Fatalf("turn 3 delta len = %d (%+v), want 3", len(bundle3.Chat.Delta), bundle3.Chat.Delta)
	}
	if bundle3.Chat.Delta[0].Body != "Implement the SQL migration based on Architect's plan" || bundle3.Chat.Delta[0].Steered {
		t.Fatalf("delta[0] = %+v", bundle3.Chat.Delta[0])
	}
	if bundle3.Chat.Delta[1].Role != "assistant" || bundle3.Chat.Delta[1].AuthorName != "Baton" || bundle3.Chat.Delta[1].Body != "Migration implemented with expires_at index." {
		t.Fatalf("delta[1] (second harness reply) = %+v", bundle3.Chat.Delta[1])
	}
	if bundle3.Chat.Delta[2].Body != "Also add an index on expires_at" || !bundle3.Chat.Delta[2].Steered {
		t.Fatalf("delta[2] (steer) = %+v", bundle3.Chat.Delta[2])
	}

	if _, err := runs.StartRun(ctx, f.ws, f.owner, bundle3.Run.ID, protocol.StartRunRequest{RuntimeID: rt1.ID, Generation: rt1.Generation}); err != nil {
		t.Fatal(err)
	}
	clk.Advance(time.Second)
	if _, err := runs.FinishRun(ctx, f.ws, f.owner, bundle3.Run.ID, protocol.FinishRunRequest{
		RuntimeID:  rt1.ID,
		Generation: rt1.Generation,
		Outcome:    "completed",
		SessionID:  "codex-s1",
		FinalText:  "Reviewed: ship it.",
	}); err != nil {
		t.Fatalf("finish turn 3: %v", err)
	}

	switchRuntime(rt2.ID)
	clk.Advance(time.Second)
	turn4, err := chats.SendMessage(ctx, f.ws, f.owner, chat.ID, service.SendChatMessageInput{
		Body: "Run migration benchmark",
	})
	if err != nil {
		t.Fatal(err)
	}
	bundle4, err := runs.Claim(ctx, f.ws, f.owner, protocol.ClaimRequest{RuntimeID: rt2.ID, Generation: rt2.Generation})
	if err != nil || bundle4 == nil || bundle4.Run.ID != turn4.Run.ID {
		t.Fatalf("claim turn 4 = %v, %v", bundle4, err)
	}
	if !bundle4.Chat.SessionSynced || len(bundle4.Chat.Delta) != 2 {
		t.Fatalf("second harness turn 4 synced=%v delta=%+v, want synced=true & 2 delta items", bundle4.Chat.SessionSynced, bundle4.Chat.Delta)
	}
	if _, err := runs.StartRun(ctx, f.ws, f.owner, bundle4.Run.ID, protocol.StartRunRequest{RuntimeID: rt2.ID, Generation: rt2.Generation}); err != nil {
		t.Fatal(err)
	}
	clk.Advance(time.Second)
	if _, err := runs.FinishRun(ctx, f.ws, f.owner, bundle4.Run.ID, protocol.FinishRunRequest{
		RuntimeID:      rt2.ID,
		Generation:     rt2.Generation,
		Outcome:        "failed",
		FailureKind:    "permanent",
		FailureMessage: "benchmark crashed",
	}); err != nil {
		t.Fatalf("finish failed turn 4: %v", err)
	}

	s1, err := q.GetAgentChatSession(ctx, db.GetAgentChatSessionParams{
		WorkspaceID: f.ws,
		ChatID:      chat.ID,
		AgentID:     agent.ID,
		RuntimeID:   rt1.ID,
	})
	if err != nil || s1.SessionID != "codex-s1" {
		t.Fatalf("Baton session after second harness failure = %+v, %v; want codex-s1", s1, err)
	}
	if _, err := q.GetAgentChatSession(ctx, db.GetAgentChatSessionParams{
		WorkspaceID: f.ws,
		ChatID:      chat.ID,
		AgentID:     agent.ID,
		RuntimeID:   rt2.ID,
	}); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("expected second harness session deleted after failure, got err=%v", err)
	}

	switchRuntime(rt1.ID)
	ownerCtx := service.WithMemberActor(ctx, f.owner)
	if _, err := wakeups.CreateForChat(ownerCtx, f.ws, chat.ID, service.Actor{Type: service.ActorMember, ID: f.owner}, service.CreateChatWakeupInput{
		AgentID: new(uuid.New()), DelayMinutes: new(5), Prompt: "Change responder",
	}); err == nil {
		t.Fatal("accepted wakeup for a different chat agent")
	}
	wakeup, err := wakeups.CreateForChat(ownerCtx, f.ws, chat.ID, service.Actor{Type: service.ActorMember, ID: f.owner}, service.CreateChatWakeupInput{
		DelayMinutes: new(5),
		Prompt:       "Check deployment metrics",
	})
	if err != nil || wakeup.AgentID != agent.ID {
		t.Fatalf("create chat wakeup for Baton = %+v, %v", wakeup, err)
	}
	clk.Advance(6 * time.Minute)
	wakeups.RunDueOnce(ctx)
	bundleWake, err := runs.Claim(ctx, f.ws, f.owner, protocol.ClaimRequest{RuntimeID: rt1.ID, Generation: rt1.Generation})
	if err != nil || bundleWake == nil || bundleWake.Run.AgentID != agent.ID {
		t.Fatalf("claim chat wakeup run for Baton = %v, %v", bundleWake, err)
	}
}

func TestV110IssueActivitySeqAndDeltaSync(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	ctx := t.Context()
	q := db.New(f.pool)
	clk := newV110Clock()

	runtimeSvc := service.NewRuntimeService(f.pool, q, clk.Now)
	rt1 := registerTestRuntime(t, runtimeSvc, f.ws, f.owner, "issue-machine-a", "test-harness-a")
	agentSvc := service.NewAgentService(f.pool, q, clk.Now)
	agent1, err := agentSvc.Create(ctx, f.ws, f.owner, service.AgentInput{
		Name:      new("BackendEng"),
		RuntimeID: new(pgconv.UUID(rt1.ID)),
	})
	if err != nil {
		t.Fatal(err)
	}

	runs := service.NewRunService(f.pool, q, clk.Now)
	statuses := service.NewStatusService(f.pool, q, clk.Now, service.StatusUsage{})
	issues := service.NewIssueService(f.pool, q, clk.Now, statuses, &service.IssueDeleteHooks{RunService: runs})
	comments := service.NewCommentService(f.pool, q, clk.Now, service.CommentHooks{})
	comments.Runs = runs

	ownerActor := service.Actor{Type: service.ActorMember, ID: f.owner}
	ownerCtx := service.WithMemberActor(ctx, f.owner)
	agentAssignee := service.Actor{Type: service.ActorAgent, ID: agent1.ID}

	issue, err := issues.Create(ownerCtx, f.ws, ownerActor, service.IssueInput{
		Title:              new("Implement delta sync"),
		Description:        new("Initial spec v1"),
		AcceptanceCriteria: new("Must pass tests"),
		StatusKey:          new("todo"),
		Assignee:           &agentAssignee,
		SetAssignee:        true,
	})
	if err != nil {
		t.Fatalf("create issue: %v", err)
	}

	// Run 1 claims cold session, posts a self-authored comment, and finishes with session "issue-codex-s1".
	bundle1, err := runs.Claim(ctx, f.ws, f.owner, protocol.ClaimRequest{RuntimeID: rt1.ID, Generation: rt1.Generation})
	if err != nil || bundle1 == nil {
		t.Fatalf("claim run 1 = %v, %v", bundle1, err)
	}
	if bundle1.Issue.SessionSynced {
		t.Fatal("expected cold issue session on run 1")
	}
	if _, err := runs.StartRun(ctx, f.ws, f.owner, bundle1.Run.ID, protocol.StartRunRequest{RuntimeID: rt1.ID, Generation: rt1.Generation}); err != nil {
		t.Fatal(err)
	}
	principal1, err := runs.AuthenticateRunToken(ctx, bundle1.RunToken)
	if err != nil {
		t.Fatal(err)
	}
	run1Ctx := service.WithRunPrincipal(ctx, principal1, bundle1.RunToken)
	if _, err := comments.Create(run1Ctx, f.ws, issue.Identifier, service.Actor{Type: service.ActorAgent, ID: agent1.ID}, service.CreateCommentInput{
		Body: "Self-authored progress update during run 1",
	}); err != nil {
		t.Fatalf("create self comment: %v", err)
	}
	clk.Advance(time.Second)
	if _, err := runs.FinishRun(ctx, f.ws, f.owner, bundle1.Run.ID, protocol.FinishRunRequest{
		RuntimeID:  rt1.ID,
		Generation: rt1.Generation,
		Outcome:    "completed",
		SessionID:  "issue-codex-s1",
		FinalText:  "Initial pass complete",
	}); err != nil {
		t.Fatalf("finish run 1: %v", err)
	}

	// Between Run 1 and Run 2:
	// 1. Update issue description (triggers DescriptionChanged) and check PreviousStatusKey.
	clk.Advance(time.Second)
	curIssue, err := issues.Get(ownerCtx, f.ws, issue.Identifier)
	if err != nil {
		t.Fatal(err)
	}
	rev := curIssue.Revision
	if _, err := issues.Update(ownerCtx, f.ws, issue.Identifier, service.IssueInput{
		Description: new("Updated spec v2 with edge cases"),
		Revision:    &rev,
	}); err != nil {
		t.Fatalf("update description: %v", err)
	}
	if curIssue.StatusKey != "in_progress" {
		if _, err := issues.Move(ownerCtx, f.ws, issue.Identifier, service.IssueMoveInput{StatusKey: "in_progress"}); err != nil {
			t.Fatalf("move issue: %v", err)
		}
	}

	// 2. Hand off the issue temporarily to ReviewerBot and post a comment to ReviewerBot so it is NOT bundled into BackendEng's run_inputs!
	rt2 := registerTestRuntime(t, runtimeSvc, f.ws, f.owner, "issue-machine-b", "test-harness-b")
	if _, err := agentSvc.Update(ctx, f.ws, agent1.ID, service.AgentInput{RuntimeID: new(pgconv.UUID(rt2.ID))}); err != nil {
		t.Fatal(err)
	}
	if _, err := comments.Create(ownerCtx, f.ws, issue.Identifier, ownerActor, service.CreateCommentInput{Body: "Review on second harness"}); err != nil {
		t.Fatal(err)
	}
	review, err := runs.Claim(ctx, f.ws, f.owner, protocol.ClaimRequest{RuntimeID: rt2.ID, Generation: rt2.Generation})
	if err != nil || review == nil || review.Run.SessionID != "" || review.Issue.SessionSynced {
		t.Fatalf("cold issue claim on second harness = %+v, %v", review, err)
	}
	if _, err := runs.StartRun(ctx, f.ws, f.owner, review.Run.ID, protocol.StartRunRequest{RuntimeID: rt2.ID, Generation: rt2.Generation}); err != nil {
		t.Fatal(err)
	}
	principal, err := runs.AuthenticateRunToken(ctx, review.RunToken)
	if err != nil {
		t.Fatal(err)
	}
	reviewCtx := service.WithRunPrincipal(ctx, principal, review.RunToken)
	progress, err := comments.Create(reviewCtx, f.ws, issue.Identifier, agentAssignee, service.CreateCommentInput{Body: "Second harness progress"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := runs.FinishRun(ctx, f.ws, f.owner, review.Run.ID, protocol.FinishRunRequest{
		RuntimeID: rt2.ID, Generation: rt2.Generation, Outcome: "completed", SessionID: "issue-claude-s1", FinalText: "Review complete",
	}); err != nil {
		t.Fatal(err)
	}
	for runtimeID, want := range map[uuid.UUID]string{rt1.ID: "issue-codex-s1", rt2.ID: "issue-claude-s1"} {
		session, err := q.GetAgentIssueSession(ctx, db.GetAgentIssueSessionParams{WorkspaceID: f.ws, AgentID: agent1.ID, IssueID: issue.ID, RuntimeID: runtimeID})
		if err != nil || session.SessionID != want {
			t.Fatalf("runtime %s: issue session %+v, %v", runtimeID, session, err)
		}
	}
	if _, err := agentSvc.Update(ctx, f.ws, agent1.ID, service.AgentInput{RuntimeID: new(pgconv.UUID(rt1.ID))}); err != nil {
		t.Fatal(err)
	}
	agent2, err := agentSvc.Create(ctx, f.ws, f.owner, service.AgentInput{
		Name:      new("ReviewerBot"),
		RuntimeID: new(pgconv.UUID(rt2.ID)),
	})
	if err != nil {
		t.Fatal(err)
	}
	reviewerAssignee := service.Actor{Type: service.ActorAgent, ID: agent2.ID}
	if _, err := issues.Update(ownerCtx, f.ws, issue.Identifier, service.IssueInput{
		Assignee:    &reviewerAssignee,
		SetAssignee: true,
	}); err != nil {
		t.Fatalf("reassign to ReviewerBot: %v", err)
	}
	clk.Advance(time.Second)
	sideComment, err := comments.Create(ownerCtx, f.ws, issue.Identifier, ownerActor, service.CreateCommentInput{
		Body: "Side discussion while ReviewerBot owns issue: remember 64 KiB cap",
	})
	if err != nil {
		t.Fatalf("create side comment: %v", err)
	}

	// 3. Reassign back to BackendEng (enqueues Run 2) and post a trigger comment (coalesced into Run 2's bundle.Inputs).
	clk.Advance(time.Second)
	if _, err := issues.Update(ownerCtx, f.ws, issue.Identifier, service.IssueInput{
		Assignee:    &agentAssignee,
		SetAssignee: true,
	}); err != nil {
		t.Fatalf("reassign back to BackendEng: %v", err)
	}
	clk.Advance(time.Second)
	triggerComment, err := comments.Create(ownerCtx, f.ws, issue.Identifier, ownerActor, service.CreateCommentInput{
		Body: "Please handle the v2 spec",
	})
	if err != nil {
		t.Fatalf("create trigger comment: %v", err)
	}

	bundle2, err := runs.Claim(ctx, f.ws, f.owner, protocol.ClaimRequest{RuntimeID: rt1.ID, Generation: rt1.Generation})
	if err != nil || bundle2 == nil {
		t.Fatalf("claim run 2 = %v, %v", bundle2, err)
	}
	if bundle2.Run.SessionID != "issue-codex-s1" || !bundle2.Issue.SessionSynced {
		t.Fatalf("run 2 session = %q synced=%v", bundle2.Run.SessionID, bundle2.Issue.SessionSynced)
	}
	if !bundle2.Issue.DescriptionChanged {
		t.Fatal("expected DescriptionChanged = true after description edit")
	}
	if !slices.ContainsFunc(bundle2.Issue.DeltaComments, func(dc protocol.IssueDeltaComment) bool {
		return dc.IssueSeq == progress.IssueSeq && dc.Body == progress.Body
	}) {
		t.Fatalf("returning harness missing progress: %+v", bundle2.Issue.DeltaComments)
	}
	// DeltaComments MUST contain sideComment, MUST NOT contain self-authored comment, and MUST NOT duplicate triggerComment!
	var deltaBodies []string
	for _, dc := range bundle2.Issue.DeltaComments {
		deltaBodies = append(deltaBodies, dc.Body)
		if dc.IssueSeq == triggerComment.IssueSeq || strings.Contains(dc.Body, "Please handle the v2 spec") {
			t.Fatalf("DeltaComments duplicated bundled trigger comment: %+v", dc)
		}
		if strings.Contains(dc.Body, "Self-authored") {
			t.Fatalf("DeltaComments leaked agent's own comment: %+v", dc)
		}
	}
	if !slices.ContainsFunc(bundle2.Issue.DeltaComments, func(dc protocol.IssueDeltaComment) bool {
		return dc.IssueSeq == sideComment.IssueSeq && strings.Contains(dc.Body, "remember 64 KiB cap")
	}) {
		t.Fatalf("DeltaComments missing sideComment (%v): got %+v (bodies=%v)", sideComment.ID, bundle2.Issue.DeltaComments, deltaBodies)
	}
	if _, err := runs.StartRun(ctx, f.ws, f.owner, bundle2.Run.ID, protocol.StartRunRequest{RuntimeID: rt1.ID, Generation: rt1.Generation}); err != nil {
		t.Fatal(err)
	}
	if _, err := runs.FinishRun(ctx, f.ws, f.owner, bundle2.Run.ID, protocol.FinishRunRequest{
		RuntimeID: rt1.ID, Generation: rt1.Generation, Outcome: "failed", FailureKind: "permanent",
	}); err != nil {
		t.Fatal(err)
	}
	key := db.GetAgentIssueSessionParams{WorkspaceID: f.ws, AgentID: agent1.ID, IssueID: issue.ID, RuntimeID: rt1.ID}
	if _, err := q.GetAgentIssueSession(ctx, key); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("failed runtime still has issue session: %v", err)
	}
	key.RuntimeID = rt2.ID
	if session, err := q.GetAgentIssueSession(ctx, key); err != nil || session.SessionID != "issue-claude-s1" {
		t.Fatalf("second runtime lost its issue session: %+v, %v", session, err)
	}
}

func TestV110PeerAskReplyLifecycleGuardrailsAndHooks(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	ctx := t.Context()
	q := db.New(f.pool)
	clk := newV110Clock()
	publisher := &testutil.RecordingPublisher{}

	runtimeSvc := service.NewRuntimeService(f.pool, q, clk.Now)
	rt1 := registerTestRuntime(t, runtimeSvc, f.ws, f.owner, "peer-rt-1", "test-harness-1")
	rt2 := registerTestRuntime(t, runtimeSvc, f.ws, f.owner, "peer-rt-2", "test-harness-2")
	rt3 := registerTestRuntime(t, runtimeSvc, f.ws, f.owner, "peer-rt-3", "test-harness-3")
	rt4 := registerTestRuntime(t, runtimeSvc, f.ws, f.owner, "peer-rt-4", "test-harness-4")
	rt5 := registerTestRuntime(t, runtimeSvc, f.ws, f.owner, "peer-rt-5", "test-harness-5")

	agentSvc := service.NewAgentService(f.pool, q, clk.Now)
	createBot := func(name string, rtID uuid.UUID) service.AgentResponse {
		a, err := agentSvc.Create(ctx, f.ws, f.owner, service.AgentInput{
			Name:      new(name),
			RuntimeID: new(pgconv.UUID(rtID)),
		})
		if err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		return a
	}
	botA := createBot("Alpha", rt1.ID)
	botB := createBot("Bravo", rt2.ID)
	botC := createBot("Charlie", rt3.ID)
	botD := createBot("DeltaBot", rt4.ID)
	botE := createBot("Echo", rt5.ID)

	runs := service.NewRunService(f.pool, q, clk.Now)
	runs.SetPublisher(publisher)
	agentSvc.Runs = runs
	agentSvc.SetPublisher(publisher)
	runtimeSvc.Runs = runs

	peerAsks := service.NewPeerAskService(f.pool, q, runs, clk.Now)
	peerAsks.SetPublisher(publisher)

	statuses := service.NewStatusService(f.pool, q, clk.Now, service.StatusUsage{})
	issues := service.NewIssueService(f.pool, q, clk.Now, statuses, &service.IssueDeleteHooks{RunService: runs})
	issues.SetPublisher(publisher)
	comments := service.NewCommentService(f.pool, q, clk.Now, service.CommentHooks{})
	comments.Runs = runs
	comments.SetPublisher(publisher)

	ownerActor := service.Actor{Type: service.ActorMember, ID: f.owner}
	ownerCtx := service.WithMemberActor(ctx, f.owner)
	alphaAssignee := service.Actor{Type: service.ActorAgent, ID: botA.ID}

	issue, err := issues.Create(ownerCtx, f.ws, ownerActor, service.IssueInput{
		Title:       new("Cooperative Peer Mailbox Verification"),
		StatusKey:   new("in_progress"),
		Assignee:    &alphaAssignee,
		SetAssignee: true,
	})
	if err != nil {
		t.Fatalf("create issue: %v", err)
	}

	claimAndStart := func(rt service.Runtime) (*protocol.RunExecutionBundle, context.Context) {
		t.Helper()
		b, cErr := runs.Claim(ctx, f.ws, f.owner, protocol.ClaimRequest{RuntimeID: rt.ID, Generation: rt.Generation})
		if cErr != nil || b == nil {
			t.Fatalf("claim on %v = %v, %v", rt.ID, b, cErr)
		}
		if _, sErr := runs.StartRun(ctx, f.ws, f.owner, b.Run.ID, protocol.StartRunRequest{RuntimeID: rt.ID, Generation: rt.Generation}); sErr != nil {
			t.Fatalf("start run %v: %v", b.Run.ID, sErr)
		}
		p, aErr := runs.AuthenticateRunToken(ctx, b.RunToken)
		if aErr != nil {
			t.Fatalf("authenticate run token: %v", aErr)
		}
		return b, service.WithRunPrincipal(ctx, p, b.RunToken)
	}

	// 1. Alpha claims initial run and asks Bravo (with idempotency, self-ask, and duplicate pending checks).
	bundleA1, ctxA1 := claimAndStart(rt1)

	if _, err := peerAsks.Ask(ownerCtx, f.ws, issue.Identifier, service.CreatePeerAskInput{
		TargetAgentID: botB.ID,
		Body:          "Human cannot call Ask",
	}); !errors.Is(err, service.ErrRunForbidden) {
		t.Fatalf("member Ask = %v, want ErrRunForbidden", err)
	}
	if _, err := peerAsks.Ask(ctxA1, f.ws, issue.Identifier, service.CreatePeerAskInput{
		TargetAgentID: botA.ID,
		Body:          "Ask myself?",
	}); err == nil {
		t.Fatal("expected self-ask validation failure")
	}

	askAB, err := peerAsks.Ask(ctxA1, f.ws, issue.Identifier, service.CreatePeerAskInput{
		TargetAgentID: botB.ID,
		Body:          "What is the exact payload format for billing webhooks?",
		ClientOpID:    "op-alpha-bravo-1",
	})
	if err != nil || askAB.Replayed || askAB.PeerAsk.Depth != 0 || askAB.PeerAsk.Status != "pending" {
		t.Fatalf("Alpha->Bravo ask = %+v, %v", askAB, err)
	}
	// Issue ownership MUST remain with Alpha!
	gotIssue, err := issues.Get(ownerCtx, f.ws, issue.Identifier)
	if err != nil || gotIssue.AssigneeID != pgconv.UUID(botA.ID) {
		t.Fatalf("issue assignee changed during peer ask: %+v, %v", gotIssue.AssigneeID, err)
	}

	// Idempotent replay with identical ClientOpID.
	replayAB, err := peerAsks.Ask(ctxA1, f.ws, issue.Identifier, service.CreatePeerAskInput{
		TargetAgentID: botB.ID,
		Body:          "What is the exact payload format for billing webhooks?",
		ClientOpID:    "op-alpha-bravo-1",
	})
	if err != nil || !replayAB.Replayed || replayAB.PeerAsk.ID != askAB.PeerAsk.ID {
		t.Fatalf("replay Ask = %+v, %v", replayAB, err)
	}
	// Conflicting body on same ClientOpID.
	if _, err := peerAsks.Ask(ctxA1, f.ws, issue.Identifier, service.CreatePeerAskInput{
		TargetAgentID: botB.ID,
		Body:          "Different question",
		ClientOpID:    "op-alpha-bravo-1",
	}); !errors.Is(err, service.ErrClientOpConflict) {
		t.Fatalf("conflicting client_op_id = %v, want ErrClientOpConflict", err)
	}
	// Duplicate pending pair (Alpha -> Bravo) rejected.
	if _, err := peerAsks.Ask(ctxA1, f.ws, issue.Identifier, service.CreatePeerAskInput{
		TargetAgentID: botB.ID,
		Body:          "Second concurrent question to Bravo",
	}); !errors.Is(err, service.ErrPeerAskDuplicatePending) {
		t.Fatalf("duplicate pending pair = %v, want ErrPeerAskDuplicatePending", err)
	}

	// Alpha wraps up turn 1 while waiting on Bravo.
	clk.Advance(time.Second)
	if _, err := runs.FinishRun(ctx, f.ws, f.owner, bundleA1.Run.ID, protocol.FinishRunRequest{
		RuntimeID:  rt1.ID,
		Generation: rt1.Generation,
		Outcome:    "completed",
		SessionID:  "sess-alpha",
		FinalText:  "Waiting for Bravo's webhook spec.",
	}); err != nil {
		t.Fatalf("finish Alpha run 1: %v", err)
	}

	// 2. Bravo claims peer_ask run, verifies PeerContext(kind="ask"), cycle rejection, and depth cap (0 -> 1 -> 2 -> reject 3).
	bundleB1, ctxB1 := claimAndStart(rt2)
	if bundleB1.Issue.PeerContext == nil || bundleB1.Issue.PeerContext.Kind != "ask" ||
		bundleB1.Issue.PeerContext.AskID != askAB.PeerAsk.ID || bundleB1.Issue.PeerContext.AskerAgentName != "Alpha" ||
		!strings.Contains(bundleB1.Issue.PeerContext.QuestionBody, "billing webhooks") {
		t.Fatalf("Bravo PeerContext = %+v", bundleB1.Issue.PeerContext)
	}

	// Direct cycle: Bravo -> Alpha MUST return ErrPeerAskCycle (409)!
	if _, err := peerAsks.Ask(ctxB1, f.ws, issue.Identifier, service.CreatePeerAskInput{
		TargetAgentID: botA.ID,
		Body:          "Wait, Alpha, what version are you using?",
	}); !errors.Is(err, service.ErrPeerAskCycle) {
		t.Fatalf("Bravo->Alpha cycle = %v, want ErrPeerAskCycle", err)
	}

	// Depth 1: Bravo -> Charlie succeeds.
	askBC, err := peerAsks.Ask(ctxB1, f.ws, issue.Identifier, service.CreatePeerAskInput{
		TargetAgentID: botC.ID,
		Body:          "Charlie, confirm HMAC header name?",
	})
	if err != nil || askBC.PeerAsk.Depth != 1 || askBC.PeerAsk.ParentAskID == nil || *askBC.PeerAsk.ParentAskID != askAB.PeerAsk.ID {
		t.Fatalf("Bravo->Charlie depth 1 = %+v, %v", askBC, err)
	}

	// Transitive cycle: Charlie -> Alpha MUST ALSO return ErrPeerAskCycle!
	bundleC1, ctxC1 := claimAndStart(rt3)
	if _, err := peerAsks.Ask(ctxC1, f.ws, issue.Identifier, service.CreatePeerAskInput{
		TargetAgentID: botA.ID,
		Body:          "Transitive cycle back to Alpha",
	}); !errors.Is(err, service.ErrPeerAskCycle) {
		t.Fatalf("Charlie->Alpha transitive cycle = %v, want ErrPeerAskCycle", err)
	}

	// Depth 2: Charlie -> DeltaBot succeeds.
	askCD, err := peerAsks.Ask(ctxC1, f.ws, issue.Identifier, service.CreatePeerAskInput{
		TargetAgentID: botD.ID,
		Body:          "DeltaBot, verify signature prefix?",
	})
	if err != nil || askCD.PeerAsk.Depth != 2 {
		t.Fatalf("Charlie->DeltaBot depth 2 = %+v, %v", askCD, err)
	}

	// Depth 3: DeltaBot -> Echo MUST be rejected with ErrValidation{Field: "depth"}!
	bundleD1, ctxD1 := claimAndStart(rt4)
	_, err = peerAsks.Ask(ctxD1, f.ws, issue.Identifier, service.CreatePeerAskInput{
		TargetAgentID: botE.ID,
		Body:          "Exceed max depth 2",
	})
	var depthErr service.ErrValidation
	if !errors.As(err, &depthErr) || depthErr.Field != "depth" {
		t.Fatalf("DeltaBot->Echo depth 3 = %v, want ErrValidation on depth", err)
	}

	// Run-principal Cancel MUST be forbidden.
	if _, err := peerAsks.Cancel(ctxD1, f.ws, issue.Identifier, askCD.PeerAsk.ID, service.Actor{Type: service.ActorAgent, ID: botD.ID}); !errors.Is(err, service.ErrRunForbidden) {
		t.Fatalf("agent Cancel = %v, want ErrRunForbidden", err)
	}

	// Finish DeltaBot with FinalText WITHOUT explicit Reply -> tests FinishRun auto_final_text resolution + comment materialization!
	clk.Advance(time.Second)
	if _, err := runs.FinishRun(ctx, f.ws, f.owner, bundleD1.Run.ID, protocol.FinishRunRequest{
		RuntimeID:  rt4.ID,
		Generation: rt4.Generation,
		Outcome:    "completed",
		FinalText:  "Signature prefix is sha256=.",
	}); err != nil {
		t.Fatalf("finish DeltaBot auto_final_text: %v", err)
	}
	// Finish Charlie's initial run so Charlie can claim the auto-woken peer_reply run.
	if _, err := runs.FinishRun(ctx, f.ws, f.owner, bundleC1.Run.ID, protocol.FinishRunRequest{
		RuntimeID:  rt3.ID,
		Generation: rt3.Generation,
		Outcome:    "completed",
		FinalText:  "Waiting on DeltaBot",
	}); err != nil {
		t.Fatal(err)
	}
	// Verify askCD is answered via auto_final_text, reply comment materialized, and Charlie's peer_reply run has PeerContext!
	asksList, err := peerAsks.List(ownerCtx, f.ws, issue.Identifier)
	if err != nil {
		t.Fatal(err)
	}
	var gotCD service.PeerAsk
	for _, item := range asksList {
		if item.ID == askCD.PeerAsk.ID {
			gotCD = item
		}
	}
	if gotCD.Status != "answered" || gotCD.Resolution != "auto_final_text" || gotCD.ReplyCommentID == nil || gotCD.ReplyBody != "Signature prefix is sha256=." || gotCD.ResumeState != "enqueued" {
		t.Fatalf("auto_final_text askCD = %+v", gotCD)
	}
	bundleC2, ctxC2 := claimAndStart(rt3)
	if bundleC2.Issue.PeerContext == nil || bundleC2.Issue.PeerContext.Kind != "reply" || bundleC2.Issue.PeerContext.Resolution != "auto_final_text" || bundleC2.Issue.PeerContext.ReplyBody != "Signature prefix is sha256=." {
		t.Fatalf("Charlie peer_reply PeerContext = %+v", bundleC2.Issue.PeerContext)
	}
	// Charlie explicitly replies to Bravo via peerAsks.Reply!
	repliedBC, err := peerAsks.Reply(ctxC2, f.ws, issue.Identifier, askBC.PeerAsk.ID, service.Actor{Type: service.ActorAgent, ID: botC.ID}, service.ReplyPeerAskInput{
		Body: "Header is X-Billing-Signature with sha256= prefix.",
	})
	if err != nil || repliedBC.Status != "answered" || repliedBC.Resolution != "agent_reply" {
		t.Fatalf("Charlie reply to Bravo = %+v, %v", repliedBC, err)
	}
	if _, err := runs.FinishRun(ctx, f.ws, f.owner, bundleC2.Run.ID, protocol.FinishRunRequest{
		RuntimeID: rt3.ID, Generation: rt3.Generation, Outcome: "completed", FinalText: "Replied to Bravo",
	}); err != nil {
		t.Fatal(err)
	}

	// Bravo replies to Alpha via peerAsks.Reply, waking Alpha!
	repliedAB, err := peerAsks.Reply(ctxB1, f.ws, issue.Identifier, askAB.PeerAsk.ID, service.Actor{Type: service.ActorAgent, ID: botB.ID}, service.ReplyPeerAskInput{
		Body: "Webhook uses JSON {event_id, amount_cents} signed with X-Billing-Signature.",
	})
	if err != nil || repliedAB.Status != "answered" || repliedAB.Resolution != "agent_reply" || repliedAB.ResumeState != "enqueued" || repliedAB.ResumeRunID == nil {
		t.Fatalf("Bravo reply to Alpha = %+v, %v", repliedAB, err)
	}
	if _, err := runs.FinishRun(ctx, f.ws, f.owner, bundleB1.Run.ID, protocol.FinishRunRequest{
		RuntimeID: rt2.ID, Generation: rt2.Generation, Outcome: "completed", FinalText: "Answered Alpha",
	}); err != nil {
		t.Fatal(err)
	}
	// Drain Bravo's woken peer_reply run (from Charlie's reply while Bravo was running).
	if drainB, _ := runs.Claim(ctx, f.ws, f.owner, protocol.ClaimRequest{RuntimeID: rt2.ID, Generation: rt2.Generation}); drainB != nil {
		_, _ = runs.StartRun(ctx, f.ws, f.owner, drainB.Run.ID, protocol.StartRunRequest{RuntimeID: rt2.ID, Generation: rt2.Generation})
		_, _ = runs.FinishRun(ctx, f.ws, f.owner, drainB.Run.ID, protocol.FinishRunRequest{RuntimeID: rt2.ID, Generation: rt2.Generation, Outcome: "completed", FinalText: "Done"})
	}

	// Alpha claims its woken peer_reply run!
	bundleA2, ctxA2 := claimAndStart(rt1)
	if bundleA2.Run.TriggerKind != "peer_reply" || bundleA2.Issue.PeerContext == nil ||
		bundleA2.Issue.PeerContext.Kind != "reply" || bundleA2.Issue.PeerContext.TargetAgentName != "Bravo" ||
		!strings.Contains(bundleA2.Issue.PeerContext.ReplyBody, "amount_cents") {
		t.Fatalf("Alpha woken peer_reply bundle = %+v / PeerContext=%+v", bundleA2.Run, bundleA2.Issue.PeerContext)
	}

	// 3. Normal human comment reply hook + per-run cap (3 asks per run) + expiry + Cancel + Comment.Delete + Agent.Archive + Issue.Delete!
	// Ask #1 in run A2 (for human reply test):
	askHuman, err := peerAsks.Ask(ctxA2, f.ws, issue.Identifier, service.CreatePeerAskInput{
		TargetAgentID: botB.ID,
		Body:          "Should failed webhooks retry 5 times?",
	})
	if err != nil {
		t.Fatalf("askHuman: %v", err)
	}
	// Ask #2 in run A2 (for expiry + stale target run cancellation test, TTL=60s):
	askExpire, err := peerAsks.Ask(ctxA2, f.ws, issue.Identifier, service.CreatePeerAskInput{
		TargetAgentID: botC.ID,
		Body:          "Short TTL question",
		TTLSeconds:    new(60),
	})
	if err != nil {
		t.Fatalf("askExpire: %v", err)
	}
	// Ask #3 in run A2 (for Agent.Archive hook test):
	askArchive, err := peerAsks.Ask(ctxA2, f.ws, issue.Identifier, service.CreatePeerAskInput{
		TargetAgentID: botE.ID,
		Body:          "Question to Echo before Echo is archived",
	})
	if err != nil {
		t.Fatalf("askArchive: %v", err)
	}
	// Ask #4 in SAME run A2 MUST hit per-run cap (max 3 peer asks per run)!
	_, err = peerAsks.Ask(ctxA2, f.ws, issue.Identifier, service.CreatePeerAskInput{
		TargetAgentID: botD.ID,
		Body:          "4th ask in same run should fail",
	})
	var capErr service.ErrValidation
	if !errors.As(err, &capErr) || !strings.Contains(capErr.Message, "3 peer asks") {
		t.Fatalf("4th ask in run = %v, want max 3 peer asks validation error", err)
	}

	// Finish A2 so Alpha is idle for subsequent wakeups.
	if _, err := runs.FinishRun(ctx, f.ws, f.owner, bundleA2.Run.ID, protocol.FinishRunRequest{
		RuntimeID: rt1.ID, Generation: rt1.Generation, Outcome: "completed", FinalText: "Waiting on 3 questions",
	}); err != nil {
		t.Fatal(err)
	}

	// Human replies via normal Comment.Create (NOT peerAsks.Reply) -> automatically resolves askHuman as human_reply!
	clk.Advance(time.Second)
	if _, err := comments.Create(ownerCtx, f.ws, issue.Identifier, ownerActor, service.CreateCommentInput{
		ReplyToID: &askHuman.PeerAsk.AskCommentID,
		Body:      "Yes, retry 5 times with exponential backoff.",
	}); err != nil {
		t.Fatalf("human normal comment reply: %v", err)
	}
	afterHuman, err := peerAsks.List(ownerCtx, f.ws, issue.Identifier)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range afterHuman {
		if item.ID == askHuman.PeerAsk.ID {
			if item.Status != "answered" || item.Resolution != "human_reply" || item.ResumeState != "enqueued" {
				t.Fatalf("human reply resolution = %+v", item)
			}
		}
	}

	// Advance clock past 60s TTL and run WakePeerAskers -> expires askExpire, and Charlie's stale peer_ask run is skipped on Claim!
	clk.Advance(2 * time.Minute)
	if err := runs.WakePeerAskers(ctx, f.ws, issue.ID); err != nil {
		t.Fatalf("WakePeerAskers expiry: %v", err)
	}
	staleClaimC, err := runs.Claim(ctx, f.ws, f.owner, protocol.ClaimRequest{RuntimeID: rt3.ID, Generation: rt3.Generation})
	if err != nil || staleClaimC != nil {
		t.Fatalf("expected stale expired peer_ask run for Charlie to be skipped/cancelled on Claim, got %v, %v", staleClaimC, err)
	}

	// Archive Echo -> fails askArchive with target_archived!
	if _, err := agentSvc.Archive(ctx, f.ws, botE.ID); err != nil {
		t.Fatalf("archive Echo: %v", err)
	}
	afterArchive, err := peerAsks.List(ownerCtx, f.ws, issue.Identifier)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range afterArchive {
		if item.ID == askExpire.PeerAsk.ID {
			if item.Status != "expired" || item.Resolution != "expired" || item.ResumeState != "enqueued" {
				t.Fatalf("expired ask resolution = %+v", item)
			}
		}
		if item.ID == askArchive.PeerAsk.ID {
			if item.Status != "failed" || item.Resolution != "target_archived" || item.ResumeState != "enqueued" {
				t.Fatalf("archived target resolution = %+v", item)
			}
		}
	}

	// Test Member Cancel + Comment.Delete hooks on a new run A3:
	_, ctxA3 := claimAndStart(rt1)
	askCancel, err := peerAsks.Ask(ctxA3, f.ws, issue.Identifier, service.CreatePeerAskInput{
		TargetAgentID: botC.ID,
		Body:          "Question to cancel by member",
	})
	if err != nil {
		t.Fatal(err)
	}
	askDelComment, err := peerAsks.Ask(ctxA3, f.ws, issue.Identifier, service.CreatePeerAskInput{
		TargetAgentID: botD.ID,
		Body:          "Question whose comment will be deleted",
	})
	if err != nil {
		t.Fatal(err)
	}
	cancelledRow, err := peerAsks.Cancel(ownerCtx, f.ws, issue.Identifier, askCancel.PeerAsk.ID, ownerActor)
	if err != nil || cancelledRow.Status != "cancelled" || cancelledRow.Resolution != "cancelled_by_member" {
		t.Fatalf("member Cancel = %+v, %v", cancelledRow, err)
	}
	if err := comments.Delete(ownerCtx, f.ws, askDelComment.PeerAsk.AskCommentID, ownerActor, service.RoleOwner); err != nil {
		t.Fatalf("delete ask comment: %v", err)
	}
	afterDelComment, err := peerAsks.List(ownerCtx, f.ws, issue.Identifier)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range afterDelComment {
		if item.ID == askDelComment.PeerAsk.ID {
			if item.Status != "cancelled" || item.Resolution != "ask_deleted" {
				t.Fatalf("comment delete resolution = %+v", item)
			}
		}
	}

	// Finally, delete the issue and verify DeleteIssuePeerAsks cleans up every peer_ask row in canonical lock order!
	if err := issues.Delete(ownerCtx, f.ws, issue.Identifier, ownerActor, service.RoleOwner); err != nil {
		t.Fatalf("delete issue with peer asks: %v", err)
	}
	var remaining int64
	if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM peer_asks WHERE workspace_id = $1 AND issue_id = $2`, f.ws, issue.ID).Scan(&remaining); err != nil || remaining != 0 {
		t.Fatalf("remaining peer_asks after issue delete = %d, %v; want 0", remaining, err)
	}
}

func TestV110HeartbeatTokenSlidingRenewalAndCheckpointContinuations(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	ctx := t.Context()
	q := db.New(f.pool)
	clk := newV110Clock()
	publisher := &testutil.RecordingPublisher{}

	runtimeSvc := service.NewRuntimeService(f.pool, q, clk.Now)
	rt1 := registerTestRuntime(t, runtimeSvc, f.ws, f.owner, "longrun-rt", "test-harness-long")
	agentSvc := service.NewAgentService(f.pool, q, clk.Now)
	bot, err := agentSvc.Create(ctx, f.ws, f.owner, service.AgentInput{
		Name:      new("MarathonRunner"),
		RuntimeID: new(pgconv.UUID(rt1.ID)),
	})
	if err != nil {
		t.Fatal(err)
	}

	runs := service.NewRunService(f.pool, q, clk.Now)
	runs.SetPublisher(publisher)
	statuses := service.NewStatusService(f.pool, q, clk.Now, service.StatusUsage{})
	issues := service.NewIssueService(f.pool, q, clk.Now, statuses, &service.IssueDeleteHooks{RunService: runs})

	ownerActor := service.Actor{Type: service.ActorMember, ID: f.owner}
	ownerCtx := service.WithMemberActor(ctx, f.owner)
	botAssignee := service.Actor{Type: service.ActorAgent, ID: bot.ID}

	issue, err := issues.Create(ownerCtx, f.ws, ownerActor, service.IssueInput{
		Title:       new("Multi-hour refactoring with checkpoints"),
		StatusKey:   new("in_progress"),
		Assignee:    &botAssignee,
		SetAssignee: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Claim Run 0 (initial 4h token expiry) and verify HeartbeatRun slides expiry past 4h!
	b0, err := runs.Claim(ctx, f.ws, f.owner, protocol.ClaimRequest{RuntimeID: rt1.ID, Generation: rt1.Generation})
	if err != nil || b0 == nil {
		t.Fatalf("claim b0 = %v, %v", b0, err)
	}
	if _, err := runs.StartRun(ctx, f.ws, f.owner, b0.Run.ID, protocol.StartRunRequest{RuntimeID: rt1.ID, Generation: rt1.Generation}); err != nil {
		t.Fatal(err)
	}
	// Advance 3h30m and heartbeat -> extends token to t0 + 7h30m.
	clk.Advance(3*time.Hour + 30*time.Minute)
	if _, err := runs.HeartbeatRun(ctx, f.ws, f.owner, b0.Run.ID, protocol.RunHeartbeatRequest{RuntimeID: rt1.ID, Generation: rt1.Generation}); err != nil {
		t.Fatalf("heartbeat at +3h30m: %v", err)
	}
	// Advance another 1h (+4h30m total, past original 4h expiry!) -> token MUST still authenticate!
	clk.Advance(time.Hour)
	principal0, err := runs.AuthenticateRunToken(ctx, b0.RunToken)
	if err != nil {
		t.Fatalf("expected heartbeat-renewed run token to remain valid at +4h30m, got: %v", err)
	}
	ctx0 := service.WithRunPrincipal(ctx, principal0, b0.RunToken)

	// Record a warm session mid-run, then call CreateCheckpoint(Continue: true, FreshSession: true).
	if err := runs.UpdateSession(ctx, f.ws, f.owner, b0.Run.ID, protocol.SessionUpdateRequest{
		RuntimeID:  rt1.ID,
		Generation: rt1.Generation,
		SessionID:  "stale-bloated-session-0",
	}); err != nil {
		t.Fatalf("update session: %v", err)
	}

	otherRuntime := uuid.New()
	if err := q.UpsertAgentIssueSession(ctx, db.UpsertAgentIssueSessionParams{
		WorkspaceID: f.ws, AgentID: bot.ID, IssueID: issue.ID, RuntimeID: otherRuntime,
		SessionID: "prior-harness", UpdatedAt: clk.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	cp1, err := issues.CreateCheckpoint(ctx0, f.ws, issue.Identifier, service.CreateIssueCheckpointInput{
		Body:         "Completed Phase A (AST parser); next: Phase B (typechecker)",
		Continue:     new(true),
		FreshSession: new(true),
	})
	if err != nil || !cp1.Continue || !cp1.FreshSession || cp1.NextHop != 1 || cp1.CommentID == uuid.Nil {
		t.Fatalf("CreateCheckpoint hop 0->1 = %+v, %v", cp1, err)
	}

	// Finish Run 0 -> wipes agent_issue_sessions (because FreshSession=true) and auto-enqueues hop 1!
	clk.Advance(time.Second)
	if _, err := runs.FinishRun(ctx, f.ws, f.owner, b0.Run.ID, protocol.FinishRunRequest{
		RuntimeID:  rt1.ID,
		Generation: rt1.Generation,
		Outcome:    "completed",
		SessionID:  "stale-bloated-session-0",
		FinalText:  "Wrapping up hop 0 at checkpoint.",
	}); err != nil {
		t.Fatalf("finish run 0: %v", err)
	}
	for _, runtimeID := range []uuid.UUID{rt1.ID, otherRuntime} {
		if _, err := q.GetAgentIssueSession(ctx, db.GetAgentIssueSessionParams{
			WorkspaceID: f.ws, AgentID: bot.ID, IssueID: issue.ID, RuntimeID: runtimeID,
		}); !errors.Is(err, pgx.ErrNoRows) {
			t.Fatalf("fresh checkpoint left session on %s: %v", runtimeID, err)
		}
	}

	// 2. Claim Continuation Hop 1 -> verify fresh session + ContinuationSummary + ContinuationHop == 1!
	b1, err := runs.Claim(ctx, f.ws, f.owner, protocol.ClaimRequest{RuntimeID: rt1.ID, Generation: rt1.Generation})
	if err != nil || b1 == nil {
		t.Fatalf("claim continuation hop 1 = %v, %v", b1, err)
	}
	if b1.Run.TriggerKind != "checkpoint_continue" || b1.Run.SessionID != "" || b1.Issue.SessionSynced {
		t.Fatalf("hop 1 bundle session state = kind=%q sess=%q synced=%v", b1.Run.TriggerKind, b1.Run.SessionID, b1.Issue.SessionSynced)
	}
	if b1.Issue.ContinuationHop != 1 || b1.Issue.ContinuationSummary != "Completed Phase A (AST parser); next: Phase B (typechecker)" {
		t.Fatalf("hop 1 continuation fields = hop=%d summary=%q", b1.Issue.ContinuationHop, b1.Issue.ContinuationSummary)
	}
	var appUser uuid.UUID
	if err := f.pool.QueryRow(ctx, `SELECT app_user_id FROM runs WHERE workspace_id=$1 AND id=$2`, f.ws, b1.Run.ID).Scan(&appUser); err != nil || appUser != f.owner {
		t.Fatalf("continuation lost the personal app member: %v %v", appUser, err)
	}
	if _, err := runs.StartRun(ctx, f.ws, f.owner, b1.Run.ID, protocol.StartRunRequest{RuntimeID: rt1.ID, Generation: rt1.Generation}); err != nil {
		t.Fatal(err)
	}
	p1, err := runs.AuthenticateRunToken(ctx, b1.RunToken)
	if err != nil {
		t.Fatal(err)
	}
	ctx1 := service.WithRunPrincipal(ctx, p1, b1.RunToken)

	// Test FreshSession=false preserves native session across continuation hop 1 -> 2!
	cp2, err := issues.CreateCheckpoint(ctx1, f.ws, issue.Identifier, service.CreateIssueCheckpointInput{
		Body:         "Completed Phase B; keeping session warm for Phase C",
		Continue:     new(true),
		FreshSession: new(false),
	})
	if err != nil || !cp2.Continue || cp2.FreshSession || cp2.NextHop != 2 {
		t.Fatalf("CreateCheckpoint hop 1->2 = %+v, %v", cp2, err)
	}
	clk.Advance(time.Second)
	if _, err := runs.FinishRun(ctx, f.ws, f.owner, b1.Run.ID, protocol.FinishRunRequest{
		RuntimeID:  rt1.ID,
		Generation: rt1.Generation,
		Outcome:    "completed",
		SessionID:  "warm-session-hop-1",
		FinalText:  "Continuing in warm session",
	}); err != nil {
		t.Fatal(err)
	}

	b2, err := runs.Claim(ctx, f.ws, f.owner, protocol.ClaimRequest{RuntimeID: rt1.ID, Generation: rt1.Generation})
	if err != nil || b2 == nil {
		t.Fatalf("claim hop 2 = %v, %v", b2, err)
	}
	if b2.Run.SessionID != "warm-session-hop-1" || b2.Issue.ContinuationHop != 2 {
		t.Fatalf("hop 2 warm session = %q hop=%d", b2.Run.SessionID, b2.Issue.ContinuationHop)
	}
	if _, err := runs.StartRun(ctx, f.ws, f.owner, b2.Run.ID, protocol.StartRunRequest{RuntimeID: rt1.ID, Generation: rt1.Generation}); err != nil {
		t.Fatal(err)
	}

	// 3. Enforce 10-hop cap: advance continuation_hop to 10 and verify Continue=true is rejected while Continue=false succeeds!
	if _, err := f.pool.Exec(ctx, `UPDATE runs SET continuation_hop = 10 WHERE id = $1`, b2.Run.ID); err != nil {
		t.Fatal(err)
	}
	p2, err := runs.AuthenticateRunToken(ctx, b2.RunToken)
	if err != nil {
		t.Fatal(err)
	}
	ctx2 := service.WithRunPrincipal(ctx, p2, b2.RunToken)
	_, err = issues.CreateCheckpoint(ctx2, f.ws, issue.Identifier, service.CreateIssueCheckpointInput{
		Body:     "Attempt hop 11",
		Continue: new(true),
	})
	var hopErr service.ErrValidation
	if !errors.As(err, &hopErr) || hopErr.Field != "continue" {
		t.Fatalf("hop 11 checkpoint err = %v, want ErrValidation on continue", err)
	}
	// Continue=false at hop 10 still records milestone comment cleanly!
	cpNoCont, err := issues.CreateCheckpoint(ctx2, f.ws, issue.Identifier, service.CreateIssueCheckpointInput{
		Body:     "Final milestone recorded without auto-continuation",
		Continue: new(false),
	})
	if err != nil || cpNoCont.Continue || cpNoCont.CommentID == uuid.Nil {
		t.Fatalf("checkpoint Continue=false at hop 10 = %+v, %v", cpNoCont, err)
	}
}
