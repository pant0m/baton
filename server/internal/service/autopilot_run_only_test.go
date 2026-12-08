package service_test

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"baton/server/internal/service"
	"baton/server/internal/testutil"
	"baton/server/pkg/db/pgconv"
	"baton/server/pkg/protocol"
)

func TestRunOnlyAutopilotValidationAndModeSwitching(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	now := statusNow
	clock := func() time.Time { return now }

	apSvc := service.NewAutopilotService(f.pool, f.q, f.issues, clock, nil)
	apSvc.Runs = f.runs
	ownerCtx := service.WithMemberActor(t.Context(), f.owner)

	// Invalid execution_mode rejected with validation error on execution_mode.
	_, err := apSvc.Create(ownerCtx, f.ws, f.owner, service.CreateAutopilotInput{
		Name:           "Bad Mode",
		ExecutionMode:  "bogus",
		TriggerKind:    "schedule",
		CronExpression: "0 9 * * *",
		AssigneeType:   service.ActorAgent,
		AssigneeID:     &f.agent,
	})
	var valErr service.ErrValidation
	if !errors.As(err, &valErr) || valErr.Field != "execution_mode" {
		t.Fatalf("invalid execution_mode err = %v, want ErrValidation(execution_mode)", err)
	}

	// run_only without assignee rejected on assignee_id.
	_, err = apSvc.Create(ownerCtx, f.ws, f.owner, service.CreateAutopilotInput{
		Name:           "Missing Agent",
		ExecutionMode:  service.AutopilotExecutionModeRunOnly,
		TriggerKind:    "schedule",
		CronExpression: "0 9 * * *",
	})
	if !errors.As(err, &valErr) || valErr.Field != "assignee_id" {
		t.Fatalf("missing agent err = %v, want ErrValidation(assignee_id)", err)
	}

	// run_only with member assignee rejected on assignee_type.
	_, err = apSvc.Create(ownerCtx, f.ws, f.owner, service.CreateAutopilotInput{
		Name:           "Member Target",
		ExecutionMode:  service.AutopilotExecutionModeRunOnly,
		TriggerKind:    "schedule",
		CronExpression: "0 9 * * *",
		AssigneeType:   service.ActorMember,
		AssigneeID:     &f.owner,
	})
	if !errors.As(err, &valErr) || valErr.Field != "assignee_type" {
		t.Fatalf("member assignee err = %v, want ErrValidation(assignee_type)", err)
	}

	// run_only with squad assignee rejected on assignee_type.
	squadSvc := service.NewSquadService(f.pool, f.q, clock)
	sq, err := squadSvc.Create(ownerCtx, f.ws, f.owner, service.SquadInput{
		Name:          new("Alpha Squad"),
		Mode:          new("leader_dispatch"),
		LeaderAgentID: &f.agent,
		Members:       new([]service.SquadMemberInput{{MemberType: service.ActorAgent, MemberID: f.agent, Role: "Lead"}}),
	})
	if err != nil {
		t.Fatalf("create squad: %v", err)
	}
	_, err = apSvc.Create(ownerCtx, f.ws, f.owner, service.CreateAutopilotInput{
		Name:           "Squad Target",
		ExecutionMode:  service.AutopilotExecutionModeRunOnly,
		TriggerKind:    "schedule",
		CronExpression: "0 9 * * *",
		AssigneeType:   service.ActorSquad,
		AssigneeID:     &sq.ID,
	})
	if !errors.As(err, &valErr) || valErr.Field != "assignee_type" {
		t.Fatalf("squad assignee err = %v, want ErrValidation(assignee_type)", err)
	}

	// run_only with private agent rejected on assignee_id.
	agentSvc := service.NewAgentService(f.pool, f.q, clock)
	privAgent, err := agentSvc.Create(ownerCtx, f.ws, f.owner, service.AgentInput{
		Name:       new("Private Bot"),
		Visibility: new(service.AgentVisibilityPrivate),
	})
	if err != nil {
		t.Fatalf("create private agent: %v", err)
	}
	_, err = apSvc.Create(ownerCtx, f.ws, f.owner, service.CreateAutopilotInput{
		Name:           "Private Agent Target",
		ExecutionMode:  service.AutopilotExecutionModeRunOnly,
		TriggerKind:    "schedule",
		CronExpression: "0 9 * * *",
		AssigneeType:   service.ActorAgent,
		AssigneeID:     &privAgent.ID,
	})
	if !errors.As(err, &valErr) || valErr.Field != "assignee_id" {
		t.Fatalf("private agent err = %v, want ErrValidation(assignee_id)", err)
	}

	// Default execution_mode is create_issue, and switching create_issue <-> run_only preserves issue_title_template.
	ap, err := apSvc.Create(ownerCtx, f.ws, f.owner, service.CreateAutopilotInput{
		Name:                     "Switchable Autopilot",
		TriggerKind:              "schedule",
		CronExpression:           "0 9 * * *",
		AssigneeType:             service.ActorAgent,
		AssigneeID:               &f.agent,
		IssueTitleTemplate:       "Daily Check {{date}}",
		IssueDescriptionTemplate: "Inspect open pull requests.",
	})
	if err != nil {
		t.Fatalf("create default autopilot: %v", err)
	}
	if ap.ExecutionMode != service.AutopilotExecutionModeCreateIssue || ap.RunChatID != nil {
		t.Fatalf("created = %+v, want create_issue and nil run_chat_id", ap)
	}

	// Invalid execution_mode on Update rejected (including empty string).
	if _, err := apSvc.Update(ownerCtx, f.ws, ap.ID, service.UpdateAutopilotInput{ExecutionMode: new("")}); !errors.As(err, &valErr) || valErr.Field != "execution_mode" {
		t.Fatalf("empty execution_mode update err = %v, want ErrValidation(execution_mode)", err)
	}
	if _, err := apSvc.Update(ownerCtx, f.ws, ap.ID, service.UpdateAutopilotInput{ExecutionMode: new("invalid")}); !errors.As(err, &valErr) || valErr.Field != "execution_mode" {
		t.Fatalf("invalid execution_mode update err = %v, want ErrValidation(execution_mode)", err)
	}

	// Switch to run_only -> succeeds and preserves issue_title_template.
	switched, err := apSvc.Update(ownerCtx, f.ws, ap.ID, service.UpdateAutopilotInput{
		ExecutionMode: new(service.AutopilotExecutionModeRunOnly),
	})
	if err != nil {
		t.Fatalf("switch to run_only: %v", err)
	}
	if switched.ExecutionMode != service.AutopilotExecutionModeRunOnly || switched.IssueTitleTemplate != "Daily Check {{date}}" {
		t.Fatalf("switched = %+v", switched)
	}

	// Switch back to create_issue -> succeeds.
	back, err := apSvc.Update(ownerCtx, f.ws, ap.ID, service.UpdateAutopilotInput{
		ExecutionMode: new(service.AutopilotExecutionModeCreateIssue),
	})
	if err != nil || back.ExecutionMode != service.AutopilotExecutionModeCreateIssue {
		t.Fatalf("switch back = %+v, %v", back, err)
	}
}

func TestRunOnlyAutopilotLifecycleQueueNotificationAndRecreate(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	var mu sync.Mutex
	now := time.Date(2026, 4, 1, 9, 59, 0, 0, time.UTC)
	clock := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		mu.Lock()
		now = now.Add(d)
		mu.Unlock()
	}

	publisher := &testutil.RecordingPublisher{}
	f.runs.SetPublisher(publisher)
	chats := service.NewChatService(f.pool, f.q, clock, f.runs)
	chats.SetPublisher(publisher)
	apSvc := service.NewAutopilotService(f.pool, f.q, f.issues, clock, nil)
	apSvc.Runs = f.runs
	apSvc.SetPublisher(publisher)

	queuedWakes := 0
	f.runs.OnRunQueued = func(wsID, rtID uuid.UUID) {
		if wsID == f.ws && rtID == f.claim.RuntimeID {
			queuedWakes++
		}
	}

	ownerCtx := service.WithMemberActor(t.Context(), f.owner)
	otherMember := createWorkspaceUser(t, f.q, "other-member@example.test")
	testutil.AddWorkspaceMember(t, f.pool, f.ws, otherMember, service.RoleAdmin)

	projSvc := service.NewProjectService(f.pool, f.q, clock, nil)
	proj, err := projSvc.Create(ownerCtx, f.ws, f.owner, service.ProjectInput{Name: new("Observability")})
	if err != nil {
		t.Fatalf("create project: %v", err)
	}

	ap, err := apSvc.Create(ownerCtx, f.ws, f.owner, service.CreateAutopilotInput{
		Name:                     "Hourly Health Digest",
		Description:              "Fallback description",
		ExecutionMode:            service.AutopilotExecutionModeRunOnly,
		TriggerKind:              "schedule",
		CronExpression:           "0 * * * *",
		Timezone:                 "UTC",
		ProjectID:                &proj.ID,
		AssigneeType:             service.ActorAgent,
		AssigneeID:               &f.agent,
		IssueDescriptionTemplate: "Check service health on {{date}} for {{autopilot.name}}.",
	})
	if err != nil {
		t.Fatalf("create run_only autopilot: %v", err)
	}

	// 1. Fire on schedule -> creates dedicated chat, automated message, queued chat run; NO board issue created.
	advance(2 * time.Minute) // 10:01 UTC, within 5m catchup window
	apSvc.RunDueOnce(t.Context())

	issuesBefore, _, err := f.issues.List(ownerCtx, f.ws, service.IssueListInput{})
	if err != nil || len(issuesBefore) != 0 {
		t.Fatalf("expected zero board issues for run_only autopilot, got %d, %v", len(issuesBefore), err)
	}
	runs, err := apSvc.ListRuns(ownerCtx, f.ws, ap.ID, 10)
	if err != nil || len(runs) != 1 {
		t.Fatalf("autopilot runs after first fire = %+v, %v", runs, err)
	}
	first := runs[0]
	if first.Status != "completed" || first.IssueID != nil || first.IssueIdentifier != "" || first.ChatID == nil || first.RunID == nil {
		t.Fatalf("first run = %+v, want completed with chat_id+run_id and no issue", first)
	}
	var appUser uuid.UUID
	if err := f.pool.QueryRow(t.Context(), `SELECT app_user_id FROM runs WHERE workspace_id=$1 AND id=$2`, f.ws, *first.RunID).Scan(&appUser); err != nil || appUser != f.owner {
		t.Fatalf("scheduled app account owner: %v", err)
	}
	if queuedWakes != 1 {
		t.Fatalf("OnRunQueued count = %d, want 1", queuedWakes)
	}

	reloadedAP, err := apSvc.Get(ownerCtx, f.ws, ap.ID)
	if err != nil || reloadedAP.RunChatID == nil || *reloadedAP.RunChatID != *first.ChatID {
		t.Fatalf("autopilot run_chat_id = %v, want %v (err=%v)", reloadedAP.RunChatID, first.ChatID, err)
	}

	// Verify dedicated chat properties and privacy.
	chatDetail, err := chats.Get(ownerCtx, f.ws, f.owner, *first.ChatID, service.ChatGetInput{})
	if err != nil {
		t.Fatalf("get dedicated chat as creator: %v", err)
	}
	if chatDetail.Chat.Title != "Hourly Health Digest" || chatDetail.Chat.Visibility != service.ChatVisibilityPrivate ||
		chatDetail.Chat.OwnerUserID != f.owner || chatDetail.Chat.AgentID != f.agent || chatDetail.Chat.TitleIsAutomatic {
		t.Fatalf("unexpected dedicated chat: %+v", chatDetail.Chat)
	}
	if len(chatDetail.Messages) != 1 {
		t.Fatalf("expected 1 automated message, got %d", len(chatDetail.Messages))
	}
	msg1 := chatDetail.Messages[0]
	if msg1.Role != "user" || msg1.AuthorType != service.ActorAutopilot || msg1.AuthorID != ap.ID {
		t.Fatalf("automated message attribution = role:%q author_type:%q author_id:%s, want user/autopilot/%s", msg1.Role, msg1.AuthorType, msg1.AuthorID, ap.ID)
	}
	if msg1.Body != "Check service health on 2026-04-01 for Hourly Health Digest." {
		t.Fatalf("automated message body = %q", msg1.Body)
	}
	// Another admin cannot access creator's dedicated private chat.
	if _, err := chats.Get(service.WithMemberActor(t.Context(), otherMember), f.ws, otherMember, *first.ChatID, service.ChatGetInput{}); !errors.Is(err, service.ErrChatNotFound) {
		t.Fatalf("other admin get private autopilot chat err = %v, want ErrChatNotFound", err)
	}
	// History API resolves autopilot author name clearly.
	historyPage, err := chats.ListMessages(ownerCtx, f.ws, f.owner, *first.ChatID, service.ChatGetInput{})
	if err != nil || len(historyPage.Messages) != 1 || historyPage.Messages[0].AuthorType != service.ActorAutopilot || historyPage.Messages[0].AuthorName != "Autopilot: Hourly Health Digest" {
		t.Fatalf("chat history page = %+v, %v", historyPage, err)
	}

	// 2. Claim turn 1 and fire again while turn 1 is active -> queues turn 2 in SAME chat, does NOT start parallel turn!
	bundle1, err := f.runs.Claim(t.Context(), f.ws, f.owner, f.claim)
	if err != nil || bundle1 == nil {
		t.Fatalf("claim turn 1 = %+v, %v", bundle1, err)
	}
	if bundle1.Run.ID != *first.RunID || bundle1.Run.TriggerKind != "autopilot" || bundle1.Chat == nil || bundle1.Chat.ID != *first.ChatID {
		t.Fatalf("unexpected bundle1: run=%+v chat=%+v", bundle1.Run, bundle1.Chat)
	}
	hasProjectCtx := false
	for _, item := range bundle1.Chat.ContextItems {
		if item.Kind == "project" && item.ID == proj.ID.String() {
			hasProjectCtx = true
		}
	}
	if !hasProjectCtx {
		t.Fatalf("expected project context item %s in bundle1, got %+v", proj.ID, bundle1.Chat.ContextItems)
	}
	if _, err := f.runs.StartRun(t.Context(), f.ws, f.owner, bundle1.Run.ID, protocol.StartRunRequest{RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation}); err != nil {
		t.Fatalf("start turn 1: %v", err)
	}

	advance(time.Minute)
	second, err := apSvc.TriggerManual(ownerCtx, f.ws, ap.ID, nil)
	if err != nil {
		t.Fatalf("second manual trigger while active: %v", err)
	}
	if second.Status != "completed" || second.ChatID == nil || *second.ChatID != *first.ChatID || second.RunID == nil || *second.RunID == *first.RunID {
		t.Fatalf("second trigger = %+v, want reused chat %s and new run", second, *first.ChatID)
	}
	// Attempting to claim while turn 1 is still running returns nil (no parallel turn in chat!).
	parallel, err := f.runs.Claim(t.Context(), f.ws, f.owner, f.claim)
	if err != nil || parallel != nil {
		t.Fatalf("parallel claim while chat busy = %+v, %v, want nil", parallel, err)
	}

	// 3. Finish turn 1 -> creator gets chat unread + realtime notification, and turn 2 becomes claimable!
	_ = publisher.Drain()
	advance(time.Minute)
	if _, err := f.runs.FinishRun(t.Context(), f.ws, f.owner, bundle1.Run.ID, protocol.FinishRunRequest{
		RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation, Outcome: "completed", FinalText: "All systems green.",
	}); err != nil {
		t.Fatalf("finish turn 1: %v", err)
	}

	summary, err := chats.Summary(ownerCtx, f.ws, f.owner)
	if err != nil || summary.UnreadCount != 1 {
		t.Fatalf("creator chat summary after finish = %+v, %v, want unread_count=1", summary, err)
	}
	listedChats, _, err := chats.List(ownerCtx, f.ws, f.owner, service.ChatListInput{})
	if err != nil || len(listedChats) != 1 || !listedChats[0].Unread {
		t.Fatalf("creator chat list = %+v, %v, want 1 unread chat", listedChats, err)
	}
	afterFinishDetail, err := chats.Get(ownerCtx, f.ws, f.owner, *first.ChatID, service.ChatGetInput{})
	if err != nil || afterFinishDetail.UnreadMessageID == nil {
		t.Fatalf("creator chat detail unread_message_id = %v, %v", afterFinishDetail.UnreadMessageID, err)
	}
	var sawRunChanged, sawMsgChanged bool
	for _, ev := range publisher.Drain() {
		if ev.Type == service.EventRunChanged && ev.UserID != nil && *ev.UserID == f.owner {
			if rc, ok := ev.Value.(service.RunChanged); ok && rc.ID == bundle1.Run.ID && rc.Status == "completed" && !rc.Silent {
				sawRunChanged = true
			}
		}
		if ev.Type == service.EventChatMessageChanged && ev.UserID != nil && *ev.UserID == f.owner {
			sawMsgChanged = true
		}
	}
	if !sawRunChanged || !sawMsgChanged {
		t.Fatalf("expected creator-scoped run:changed and chat_message:changed after finish, sawRun=%t sawMsg=%t", sawRunChanged, sawMsgChanged)
	}

	// Turn 2 is now claimable, and its history attributes turn 1 to the autopilot!
	bundle2, err := f.runs.Claim(t.Context(), f.ws, f.owner, f.claim)
	if err != nil || bundle2 == nil || bundle2.Run.ID != *second.RunID {
		t.Fatalf("claim queued turn 2 = %+v, %v, want %s", bundle2, err, *second.RunID)
	}
	if len(bundle2.Chat.History) < 1 || bundle2.Chat.History[0].AuthorName != "Autopilot: Hourly Health Digest" {
		t.Fatalf("bundle2 history author = %+v, want Autopilot: Hourly Health Digest", bundle2.Chat.History)
	}
	if _, err := f.runs.FinishRun(t.Context(), f.ws, f.owner, bundle2.Run.ID, protocol.FinishRunRequest{
		RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation, Outcome: "completed", FinalText: "Second check green.",
	}); err != nil {
		t.Fatalf("finish turn 2: %v", err)
	}

	// 4. Delete dedicated chat -> next fire recreates a fresh chat and updates run_chat_id.
	if err := chats.Delete(ownerCtx, f.ws, f.owner, *first.ChatID); err != nil {
		t.Fatalf("delete dedicated chat: %v", err)
	}
	advance(time.Minute)
	third, err := apSvc.TriggerManual(ownerCtx, f.ws, ap.ID, nil)
	if err != nil {
		t.Fatalf("trigger after delete: %v", err)
	}
	if third.Status != "completed" || third.ChatID == nil || *third.ChatID == *first.ChatID || third.RunID == nil {
		t.Fatalf("third trigger = %+v, want newly created chat != %s", third, *first.ChatID)
	}
	reloadedAP, err = apSvc.Get(ownerCtx, f.ws, ap.ID)
	if err != nil || reloadedAP.RunChatID == nil || *reloadedAP.RunChatID != *third.ChatID {
		t.Fatalf("reloaded run_chat_id after recreate = %v, want %v", reloadedAP.RunChatID, third.ChatID)
	}

	// Stopping an unanswered autopilot turn does NOT restore automated prompt into creator's draft recovery.
	stopRes, err := chats.StopRun(ownerCtx, f.ws, f.owner, *third.ChatID, *third.RunID)
	if err != nil {
		t.Fatalf("stop autopilot turn: %v", err)
	}
	if stopRes.RestoredDraft != nil {
		t.Fatalf("expected nil restored draft when stopping autopilot turn, got %q", *stopRes.RestoredDraft)
	}

	// 5. Archiving the dedicated chat causes next fire to create a new active dedicated chat.
	if _, err := chats.Archive(ownerCtx, f.ws, f.owner, *third.ChatID); err != nil {
		t.Fatalf("archive chat: %v", err)
	}
	advance(time.Minute)
	fourth, err := apSvc.TriggerManual(ownerCtx, f.ws, ap.ID, nil)
	if err != nil || fourth.Status != "completed" || fourth.ChatID == nil || *fourth.ChatID == *third.ChatID {
		t.Fatalf("fourth trigger after archive = %+v, %v", fourth, err)
	}
}

func TestRunOnlyAutopilotGuardsPausedAndArchivedAgent(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	now := time.Date(2026, 4, 1, 9, 59, 0, 0, time.UTC)
	clock := func() time.Time { return now }

	apSvc := service.NewAutopilotService(f.pool, f.q, f.issues, clock, nil)
	apSvc.Runs = f.runs
	ownerCtx := service.WithMemberActor(t.Context(), f.owner)

	// Paused run-only webhook autopilot is rejected.
	hook, err := apSvc.Create(ownerCtx, f.ws, f.owner, service.CreateAutopilotInput{
		Name:                     "Paused Hook",
		ExecutionMode:            service.AutopilotExecutionModeRunOnly,
		TriggerKind:              "webhook",
		Enabled:                  new(false),
		AssigneeType:             service.ActorAgent,
		AssigneeID:               &f.agent,
		IssueDescriptionTemplate: "Handle webhook {{payload.event}}",
	})
	if err != nil {
		t.Fatalf("create paused hook: %v", err)
	}
	if _, err := apSvc.TriggerWebhook(t.Context(), hook.WebhookToken, map[string]any{"event": "deploy"}); !errors.Is(err, service.ErrAutopilotWebhookInvalid) {
		t.Fatalf("paused webhook err = %v, want ErrAutopilotWebhookInvalid", err)
	}

	// Enable webhook -> fires cleanly in chat.
	if _, err := apSvc.Update(ownerCtx, f.ws, hook.ID, service.UpdateAutopilotInput{Enabled: new(true)}); err != nil {
		t.Fatalf("enable hook: %v", err)
	}
	okRun, err := apSvc.TriggerWebhook(t.Context(), hook.WebhookToken, map[string]any{"event": "deploy"})
	if err != nil || okRun.Status != "completed" || okRun.ChatID == nil || okRun.RunID == nil {
		t.Fatalf("enabled webhook run = %+v, %v", okRun, err)
	}

	var hasPersonalIdentity bool
	if err := f.pool.QueryRow(t.Context(), `SELECT app_user_id IS NOT NULL FROM runs WHERE workspace_id=$1 AND id=$2`, f.ws, *okRun.RunID).Scan(&hasPersonalIdentity); err != nil || hasPersonalIdentity {
		t.Fatalf("webhook run acquired a personal app identity: %v", err)
	}

	// Agent bound to autopilot cannot be switched to private.
	agentSvc := service.NewAgentService(f.pool, f.q, clock)
	agentSvc.Runs = f.runs
	if _, err := agentSvc.Update(ownerCtx, f.ws, f.agent, service.AgentInput{Visibility: new(service.AgentVisibilityPrivate)}); err == nil {
		t.Fatal("expected switching autopilot-bound agent to private to fail")
	}

	// Archiving the target agent causes subsequent fire to record a failed autopilot_run with no chat/run target.
	if _, err := agentSvc.Archive(ownerCtx, f.ws, f.agent); err != nil {
		t.Fatalf("archive agent: %v", err)
	}
	failedRun, err := apSvc.TriggerManual(ownerCtx, f.ws, hook.ID, nil)
	if err != nil {
		t.Fatalf("trigger with archived agent returned error: %v", err)
	}
	if failedRun.Status != "failed" || failedRun.ChatID != nil || failedRun.RunID != nil || !strings.Contains(strings.ToLower(failedRun.ErrorMessage), "archived") {
		t.Fatalf("failed run with archived agent = %+v", failedRun)
	}
}

func TestRunOnlyAutopilotConcurrentFiresAndAgentSwitchAndStopEditRejection(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	now := time.Date(2026, 4, 2, 10, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }

	chats := service.NewChatService(f.pool, f.q, clock, f.runs)
	apSvc := service.NewAutopilotService(f.pool, f.q, f.issues, clock, nil)
	apSvc.Runs = f.runs
	ownerCtx := service.WithMemberActor(t.Context(), f.owner)

	ap, err := apSvc.Create(ownerCtx, f.ws, f.owner, service.CreateAutopilotInput{
		Name:                     "Concurrent Digest",
		ExecutionMode:            service.AutopilotExecutionModeRunOnly,
		TriggerKind:              "webhook",
		AssigneeType:             service.ActorAgent,
		AssigneeID:               &f.agent,
		IssueDescriptionTemplate: "Digest run {{payload.seq}}",
	})
	if err != nil {
		t.Fatalf("create autopilot: %v", err)
	}

	// Concurrent triggers when run_chat_id is NULL must serialize and share ONE dedicated chat.
	var wg sync.WaitGroup
	results := make([]service.AutopilotRunView, 2)
	errs := make([]error, 2)
	for i := range 2 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			results[idx], errs[idx] = apSvc.TriggerManual(ownerCtx, f.ws, ap.ID, map[string]any{"seq": idx + 1})
		}(i)
	}
	wg.Wait()
	for i := range 2 {
		if errs[i] != nil || results[i].Status != "completed" || results[i].ChatID == nil || results[i].RunID == nil {
			t.Fatalf("concurrent fire %d = %+v, %v", i, results[i], errs[i])
		}
	}
	if *results[0].ChatID != *results[1].ChatID {
		t.Fatalf("concurrent fires created two chats: %s vs %s", *results[0].ChatID, *results[1].ChatID)
	}

	// Attempting queued_action=edit on a queued autopilot turn is rejected with validation error.
	_, err = chats.StopRun(ownerCtx, f.ws, f.owner, *results[0].ChatID, *results[0].RunID, service.StopChatRunOptions{QueuedAction: "edit"})
	var valErr service.ErrValidation
	if !errors.As(err, &valErr) || valErr.Field != "queued_action" {
		t.Fatalf("edit queued autopilot turn err = %v, want ErrValidation(queued_action)", err)
	}

	// Switching target agent clears run_chat_id and creates a new dedicated chat with the new agent on next fire.
	secondAgent, err := service.NewAgentService(f.pool, f.q, clock).Create(ownerCtx, f.ws, f.owner, service.AgentInput{
		Name: new("Second Runner"),
	})
	if err != nil {
		t.Fatalf("create second agent: %v", err)
	}
	updated, err := apSvc.Update(ownerCtx, f.ws, ap.ID, service.UpdateAutopilotInput{
		AssigneeType: new(service.ActorAgent),
		AssigneeID:   new(pgconv.UUID(secondAgent.ID)),
	})
	if err != nil || updated.RunChatID != nil {
		t.Fatalf("update agent = %+v, %v (expected run_chat_id cleared)", updated, err)
	}
	nextFire, err := apSvc.TriggerManual(ownerCtx, f.ws, ap.ID, map[string]any{"seq": 3})
	if err != nil || nextFire.ChatID == nil || *nextFire.ChatID == *results[0].ChatID {
		t.Fatalf("fire after agent switch = %+v, %v", nextFire, err)
	}
	newChat, err := chats.Get(ownerCtx, f.ws, f.owner, *nextFire.ChatID, service.ChatGetInput{})
	if err != nil || newChat.Chat.AgentID != secondAgent.ID {
		t.Fatalf("new chat agent = %+v, %v, want %s", newChat.Chat, err, secondAgent.ID)
	}
}
