package service_test

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"baton/server/internal/config"
	"baton/server/internal/service"
	"baton/server/pkg/db/pgconv"
	"baton/server/pkg/protocol"
)

func TestRunClaimIncludesMemberTimezoneForChatIssueAndWakeup(t *testing.T) {
	t.Parallel()
	f := newWakeupRuleFixture(t)
	ctx := f.ctx
	account := service.NewAccountService(f.pool, f.q, config.Config{}, statusClock, nil)

	setTZ := func(tz *string) {
		t.Helper()
		if _, err := account.UpdateProfile(ctx, f.owner, service.UpdateProfileInput{SetTimezone: true, Timezone: tz}); err != nil {
			t.Fatal(err)
		}
	}
	finishClaim := func(b *protocol.RunExecutionBundle) {
		t.Helper()
		if _, err := f.runs.StartRun(ctx, f.ws, f.owner, b.Run.ID, protocol.StartRunRequest{
			RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation,
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, b.Run.ID, protocol.FinishRunRequest{
			RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation, Outcome: "completed",
		}); err != nil {
			t.Fatal(err)
		}
	}
	claimOne := func() *protocol.RunExecutionBundle {
		t.Helper()
		b, err := f.runs.Claim(ctx, f.ws, f.owner, f.claim)
		if err != nil || b == nil {
			t.Fatalf("claim run = %v, %v", b, err)
		}
		return b
	}

	setTZ(new("Asia/Shanghai"))

	// 1. Issue run triggered by the member receives UserTimezone.
	f.seedRun(t, f.issue.ID)
	issueBundle := claimOne()
	if issueBundle.UserTimezone != "Asia/Shanghai" {
		t.Fatalf("issue run UserTimezone = %q, want Asia/Shanghai", issueBundle.UserTimezone)
	}
	finishClaim(issueBundle)

	// 2. Chat turn sent by the member receives UserTimezone.
	chats, chat := newRunChat(t, f.runFixture)
	if _, err := chats.SendMessage(ctx, f.ws, f.owner, chat.ID, service.SendChatMessageInput{Body: "Schedule a daily digest"}); err != nil {
		t.Fatal(err)
	}
	chatBundle := claimOne()
	if chatBundle.UserTimezone != "Asia/Shanghai" {
		t.Fatalf("chat turn UserTimezone = %q, want Asia/Shanghai", chatBundle.UserTimezone)
	}
	finishClaim(chatBundle)

	// 3. Member-owned issue wakeup receives UserTimezone when fired.
	fireAt := f.now.Add(5 * time.Minute)
	if _, err := f.wakeups.CreateForIssue(ctx, f.ws, f.issue.Identifier, f.actor, service.CreateIssueWakeupInput{
		AgentID: &f.agent,
		Prompt:  "Check status",
		FireAt:  &fireAt,
	}); err != nil {
		t.Fatal(err)
	}
	f.now = fireAt.Add(time.Second)
	f.wakeups.RunDueOnce(ctx)
	issueWakeupBundle := claimOne()
	if issueWakeupBundle.UserTimezone != "Asia/Shanghai" {
		t.Fatalf("member issue wakeup UserTimezone = %q, want Asia/Shanghai", issueWakeupBundle.UserTimezone)
	}
	finishClaim(issueWakeupBundle)

	// 4. Chat wakeup created by a member-originated Chief of Staff run receives the member's UserTimezone.
	chief, err := f.agents.EnsureChiefOfStaff(ctx, f.ws, f.owner)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.agents.Update(ctx, f.ws, chief.ID, service.AgentInput{RuntimeID: new(pgconv.UUID(f.claim.RuntimeID))}); err != nil {
		t.Fatal(err)
	}
	chiefChat, err := chats.Create(ctx, f.ws, f.owner, service.CreateChatInput{AgentID: chief.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := chats.SendMessage(ctx, f.ws, f.owner, chiefChat.ID, service.SendChatMessageInput{Body: "Remind me"}); err != nil {
		t.Fatal(err)
	}
	sourceBundle := claimOne()
	chiefPrincipal, err := f.runs.AuthenticateRunToken(ctx, sourceBundle.RunToken)
	if err != nil {
		t.Fatal(err)
	}
	chiefRunCtx := service.WithRunPrincipal(ctx, chiefPrincipal, sourceBundle.RunToken)
	chatFireAt := f.now.Add(5 * time.Minute)
	if _, err := f.wakeups.CreateForChat(chiefRunCtx, f.ws, chiefChat.ID, service.Actor{Type: service.ActorAgent, ID: chief.ID}, service.CreateChatWakeupInput{
		Prompt: "Send reminder",
		FireAt: &chatFireAt,
	}); err != nil {
		t.Fatal(err)
	}
	finishClaim(sourceBundle)
	f.now = chatFireAt.Add(time.Second)
	f.wakeups.RunDueOnce(ctx)
	chatWakeupBundle := claimOne()
	if chatWakeupBundle.UserTimezone != "Asia/Shanghai" {
		t.Fatalf("member-originated chief chat wakeup UserTimezone = %q, want Asia/Shanghai", chatWakeupBundle.UserTimezone)
	}
	finishClaim(chatWakeupBundle)

	// 5. Clearing the member's timezone omits UserTimezone on subsequent runs.
	setTZ(nil)
	f.seedRun(t, f.issue.ID)
	clearedBundle := claimOne()
	if clearedBundle.UserTimezone != "" {
		t.Fatalf("cleared UserTimezone = %q, want empty", clearedBundle.UserTimezone)
	}
	finishClaim(clearedBundle)

	// 6. Agent-triggered run has empty UserTimezone even when the workspace owner has one set.
	setTZ(new("Europe/London"))
	var agentRunID uuid.UUID
	if err := f.pool.QueryRow(ctx, `
		INSERT INTO runs (workspace_id, issue_id, agent_id, trigger_kind, triggered_by_type, triggered_by_id, status, created_at, updated_at)
		VALUES ($1, $2, $3, 'mention', 'agent', $3, 'queued', $4, $4) RETURNING id`,
		f.ws, f.issue.ID, f.agent, statusClock()).Scan(&agentRunID); err != nil {
		t.Fatal(err)
	}
	agentBundle := claimOne()
	if agentBundle.Run.ID != agentRunID || agentBundle.UserTimezone != "" {
		t.Fatalf("agent-triggered run %s UserTimezone = %q, want empty", agentBundle.Run.ID, agentBundle.UserTimezone)
	}
}

func TestChiefWakeupDefaultsToOriginatingMemberTimezone(t *testing.T) {
	t.Parallel()
	f := newWakeupRuleFixture(t)
	ctx := f.ctx
	// statusNow is 2026-11-27 10:00:00 UTC (18:00 Asia/Shanghai), so the next 09:00 in Asia/Shanghai
	// is 2026-11-28 01:00:00 UTC, whereas 09:00 UTC would be 2026-11-28 09:00:00 UTC.
	end := f.now.Add(48 * time.Hour)

	account := service.NewAccountService(f.pool, f.q, config.Config{}, statusClock, nil)
	if _, err := account.UpdateProfile(ctx, f.owner, service.UpdateProfileInput{
		SetTimezone: true, Timezone: new("Asia/Shanghai"),
	}); err != nil {
		t.Fatal(err)
	}

	chief, err := f.agents.EnsureChiefOfStaff(ctx, f.ws, f.owner)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.agents.Update(ctx, f.ws, chief.ID, service.AgentInput{RuntimeID: new(pgconv.UUID(f.claim.RuntimeID))}); err != nil {
		t.Fatal(err)
	}
	chats := service.NewChatService(f.pool, f.q, func() time.Time { return f.now }, f.runs)
	chiefChat, err := chats.Create(ctx, f.ws, f.owner, service.CreateChatInput{AgentID: chief.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := chats.SendMessage(ctx, f.ws, f.owner, chiefChat.ID, service.SendChatMessageInput{Body: "Set up daily 09:00 digest"}); err != nil {
		t.Fatal(err)
	}
	bundle, err := f.runs.Claim(ctx, f.ws, f.owner, f.claim)
	if err != nil || bundle == nil {
		t.Fatalf("claim chief run = %v, %v", bundle, err)
	}
	principal, err := f.runs.AuthenticateRunToken(ctx, bundle.RunToken)
	if err != nil {
		t.Fatal(err)
	}
	chiefCtx := service.WithRunPrincipal(ctx, principal, bundle.RunToken)
	chiefActor := service.Actor{Type: service.ActorAgent, ID: chief.ID}

	// 1. Member-originated chief chat wakeup without time_zone defaults to member's Asia/Shanghai.
	wChat, err := f.wakeups.CreateForChat(chiefCtx, f.ws, chiefChat.ID, chiefActor, service.CreateChatWakeupInput{
		Prompt:    "Daily digest",
		FireAt:    &end,
		Condition: &service.WakeupConditionInput{Type: "periodic", DailyTime: "09:00"},
	})
	if err != nil {
		t.Fatal(err)
	}
	wantShanghai := time.Date(2026, 11, 28, 1, 0, 0, 0, time.UTC)
	if wChat.Condition == nil || wChat.Condition.TimeZone != "Asia/Shanghai" {
		t.Fatalf("chief chat wakeup time_zone = %+v, want Asia/Shanghai", wChat.Condition)
	}
	if wChat.NextFireAt == nil || !wChat.NextFireAt.Equal(wantShanghai) {
		t.Fatalf("chief chat wakeup next_fire_at = %v, want %v (09:00 Asia/Shanghai)", wChat.NextFireAt, wantShanghai)
	}

	// 2. Member-originated chief issue wakeup without time_zone also defaults to member's Asia/Shanghai.
	wIssue, err := f.wakeups.CreateForIssue(chiefCtx, f.ws, f.issue.Identifier, chiefActor, service.CreateIssueWakeupInput{
		AgentID:   &f.agent,
		Prompt:    "Daily issue check",
		FireAt:    &end,
		Condition: &service.WakeupConditionInput{Type: "periodic", DailyTime: "09:00"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if wIssue.Condition == nil || wIssue.Condition.TimeZone != "Asia/Shanghai" {
		t.Fatalf("chief issue wakeup time_zone = %+v, want Asia/Shanghai", wIssue.Condition)
	}

	// 3. Explicit time_zone overrides member's profile timezone.
	wExplicit, err := f.wakeups.CreateForChat(chiefCtx, f.ws, chiefChat.ID, chiefActor, service.CreateChatWakeupInput{
		Prompt:    "NY digest",
		FireAt:    &end,
		Condition: &service.WakeupConditionInput{Type: "periodic", DailyTime: "09:00", TimeZone: "America/New_York"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if wExplicit.Condition == nil || wExplicit.Condition.TimeZone != "America/New_York" {
		t.Fatalf("explicit time_zone = %+v, want America/New_York", wExplicit.Condition)
	}

	// 4. Non-chief run without time_zone defaults to UTC.
	f.seedRun(t, f.issue.ID)
	workerBundle, err := f.runs.Claim(ctx, f.ws, f.owner, f.claim)
	if err != nil || workerBundle == nil {
		t.Fatalf("claim worker run = %v, %v", workerBundle, err)
	}
	workerPrincipal, err := f.runs.AuthenticateRunToken(ctx, workerBundle.RunToken)
	if err != nil {
		t.Fatal(err)
	}
	workerCtx := service.WithRunPrincipal(ctx, workerPrincipal, workerBundle.RunToken)
	wWorker, err := f.wakeups.CreateForIssue(workerCtx, f.ws, f.issue.Identifier, service.Actor{Type: service.ActorAgent, ID: f.agent}, service.CreateIssueWakeupInput{
		AgentID:   &f.agent,
		Prompt:    "Worker check",
		FireAt:    &end,
		Condition: &service.WakeupConditionInput{Type: "periodic", DailyTime: "10:00"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if wWorker.Condition == nil || wWorker.Condition.TimeZone != "UTC" {
		t.Fatalf("non-chief wakeup time_zone = %+v, want UTC", wWorker.Condition)
	}

	// 5. When the member's timezone is unset, chief run falls back to UTC.
	if _, err := account.UpdateProfile(ctx, f.owner, service.UpdateProfileInput{SetTimezone: true, Timezone: nil}); err != nil {
		t.Fatal(err)
	}
	wFallback, err := f.wakeups.CreateForChat(chiefCtx, f.ws, chiefChat.ID, chiefActor, service.CreateChatWakeupInput{
		Prompt:    "Fallback digest",
		FireAt:    &end,
		Condition: &service.WakeupConditionInput{Type: "periodic", DailyTime: "11:00"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if wFallback.Condition == nil || wFallback.Condition.TimeZone != "UTC" {
		t.Fatalf("chief wakeup with unset member timezone = %+v, want UTC", wFallback.Condition)
	}
}
