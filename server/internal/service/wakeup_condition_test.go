package service_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"baton/server/internal/service"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

func TestWakeupConditions(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	now := statusNow
	clock := func() time.Time { return now }
	ctx := service.WithMemberActor(t.Context(), f.owner)
	chats := service.NewChatService(f.pool, f.q, clock, f.runs)
	wakeups := service.NewWakeupService(f.pool, f.q, f.runs, clock, nil)
	issues := service.NewIssueService(f.pool, f.q, clock, service.NewStatusService(f.pool, f.q, clock, service.StatusUsage{}), nil)
	issue, err := issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Watched issue")})
	if err != nil {
		t.Fatal(err)
	}
	child, err := issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Watched child")})
	if err != nil {
		t.Fatal(err)
	}
	chat, err := chats.Create(ctx, f.ws, f.owner, service.CreateChatInput{AgentID: f.agent, Title: "Condition wakeups"})
	if err != nil {
		t.Fatal(err)
	}
	exec := func(t *testing.T, query string, args ...any) {
		t.Helper()
		if _, err := f.pool.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	load := func(t *testing.T, id uuid.UUID) service.Wakeup {
		t.Helper()
		rows, err := wakeups.ListForChat(ctx, f.ws, chat.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range rows {
			if row.ID == id {
				return row
			}
		}
		t.Fatalf("wakeup %s missing", id)
		return service.Wakeup{}
	}
	create := func(t *testing.T, condition service.WakeupConditionInput) service.Wakeup {
		t.Helper()
		row, err := wakeups.CreateForChat(ctx, f.ws, chat.ID, f.actor, service.CreateChatWakeupInput{Prompt: "Report the result", Condition: &condition})
		if err != nil {
			t.Fatal(err)
		}
		return row
	}
	run, err := chats.SendMessage(ctx, f.ws, f.owner, chat.ID, service.SendChatMessageInput{Body: "Initial request"})
	if err != nil {
		t.Fatal(err)
	}
	pr := uuid.New()
	exec(t, "INSERT INTO issue_pull_requests (id,workspace_id,issue_id,provider,url) VALUES ($1,$2,$3,'github','https://github.com/example/repo/pull/1')", pr, f.ws, issue.ID)
	for _, tc := range []struct {
		name    string
		input   service.WakeupConditionInput
		satisfy func(*testing.T)
	}{
		{"issue_status", service.WakeupConditionInput{Issue: issue.Identifier, Statuses: []string{"done"}}, func(t *testing.T) {
			exec(t, "UPDATE issues SET status_key='done' WHERE workspace_id=$1 AND id=$2", f.ws, issue.ID)
		}},
		{"children_done", service.WakeupConditionInput{Issue: issue.Identifier}, func(t *testing.T) {
			exec(t, "UPDATE issues SET status_key='cancelled' WHERE workspace_id=$1 AND id=$2", f.ws, child.ID)
		}},
		{"pull_request", service.WakeupConditionInput{Issue: issue.Identifier, PRStates: []string{"merged"}}, func(t *testing.T) {
			exec(t, "UPDATE issue_pull_requests SET state='merged' WHERE workspace_id=$1 AND id=$2", f.ws, pr)
		}},
		{"run_finished", service.WakeupConditionInput{RunID: new(run.Run.ID.String())}, func(t *testing.T) {
			exec(t, "UPDATE runs SET status='completed' WHERE workspace_id=$1 AND id=$2", f.ws, run.Run.ID)
		}},
		{"review_decided", service.WakeupConditionInput{Issue: issue.Identifier}, func(t *testing.T) {
			now = now.Add(time.Second)
			exec(t, `INSERT INTO issue_activities (workspace_id,issue_id,actor_type,actor_id,action,details,created_at)
				VALUES ($1,$2,'member',$3,'review_returned','{}',$4)`, f.ws, issue.ID, f.owner, now)
		}},
		{"member_comment", service.WakeupConditionInput{Issue: issue.Identifier, MemberID: new(f.owner.String())}, func(t *testing.T) {
			now = now.Add(time.Second)
			exec(t, "INSERT INTO comments (workspace_id,issue_id,author_type,author_id,body,created_at,updated_at) VALUES ($1,$2,'member',$3,'Ready',$4,$4)", f.ws, issue.ID, f.owner, now)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.input.Type = tc.name
			w := create(t, tc.input)
			if tc.name == "review_decided" {
				now = now.Add(time.Second)
				exec(t, `INSERT INTO issue_activities (workspace_id,issue_id,actor_type,actor_id,action,details,created_at)
					VALUES ($1,$2,'agent',$3,'review_cancelled','{}',$4)`, f.ws, issue.ID, f.agent, now)
			}
			if tc.name == "member_comment" {
				peer := addPhase3Member(t, f, "other-commenter@example.com", "member")
				const insert = "INSERT INTO comments (workspace_id,issue_id,author_type,author_id,body,created_at,updated_at) VALUES ($1,$2,$3,$4,'Ignore',$5,$5)"
				exec(t, insert, f.ws, issue.ID, "member", f.owner, now.Add(-time.Second))
				exec(t, insert, f.ws, issue.ID, "agent", f.agent, now.Add(time.Second))
				exec(t, insert, f.ws, issue.ID, "member", peer, now.Add(time.Second))
				now = now.Add(time.Second)
			}
			if w.Kind != "condition" || !w.FireAt.Equal(w.CreatedAt.Add(24*time.Hour)) || w.Condition.Statuses == nil || w.Condition.PRStates == nil {
				t.Fatalf("unexpected condition wakeup %+v", w)
			}
			wakeups.RunDueOnce(ctx)
			if got := load(t, w.ID); got.Status != "pending" {
				t.Fatalf("before condition: %+v", got)
			}
			if tc.name == "children_done" {
				exec(t, "UPDATE issues SET parent_id=$3 WHERE workspace_id=$1 AND id=$2", f.ws, child.ID, issue.ID)
				wakeups.RunDueOnce(ctx)
				if got := load(t, w.ID); got.Status != "pending" {
					t.Fatalf("before sub-issue is done: %+v", got)
				}
			}
			tc.satisfy(t)
			wakeups.RunDueOnce(ctx)
			if got := load(t, w.ID); got.Status != "fired" || got.FiredReason != "condition_met" || got.Observed == "" {
				t.Fatalf("after condition: %+v", got)
			}
		})
	}
	w := create(t, service.WakeupConditionInput{Type: "issue_status", Issue: issue.Identifier, Statuses: []string{"todo"}})
	now = now.Add(24 * time.Hour)
	wakeups.RunDueOnce(ctx)
	if got := load(t, w.ID); got.FiredReason != "deadline" || !strings.Contains(got.Observed, "done") {
		t.Fatalf("deadline wakeup: %+v", got)
	}
	detail, err := chats.Get(ctx, f.ws, f.owner, chat.ID, service.ChatGetInput{})
	if err != nil {
		t.Fatal(err)
	}
	for _, msg := range detail.Messages {
		if msg.WakeupID.Valid && msg.WakeupID.Bytes == w.ID && strings.Contains(msg.Body, "deadline") && strings.Contains(msg.Body, "Report the result") {
			return
		}
	}
	t.Fatal("structured wakeup message missing")
}

func TestWakeupConditionFailureRetryAndArchive(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	clock := func() time.Time { return statusNow }
	ctx := service.WithMemberActor(t.Context(), f.owner)
	chats := service.NewChatService(f.pool, f.q, clock, f.runs)
	wakeups := service.NewWakeupService(f.pool, f.q, f.runs, clock, nil)
	issues := service.NewIssueService(f.pool, f.q, clock, service.NewStatusService(f.pool, f.q, clock, service.StatusUsage{}), nil)
	issue, err := issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Watched issue")})
	if err != nil {
		t.Fatal(err)
	}
	chat, err := chats.Create(ctx, f.ws, f.owner, service.CreateChatInput{AgentID: f.agent, Title: "Condition wakeups"})
	if err != nil {
		t.Fatal(err)
	}
	for _, in := range []service.CreateChatWakeupInput{
		{Prompt: "Report", DelayMinutes: new(30*24*60 + 1)},
		{Prompt: "Report", DelayMinutes: new(7*24*60 + 1), Condition: &service.WakeupConditionInput{Type: "children_done", Issue: issue.Identifier}},
	} {
		var validation service.ErrValidation
		if _, err := wakeups.CreateForChat(ctx, f.ws, chat.ID, f.actor, in); !errors.As(err, &validation) || validation.Field != "delay_minutes" {
			t.Fatalf("expected horizon validation, got %v", err)
		}
	}
	w, err := wakeups.CreateForChat(ctx, f.ws, chat.ID, f.actor, service.CreateChatWakeupInput{
		Prompt: "Report", Condition: &service.WakeupConditionInput{Type: "children_done", Issue: issue.Identifier},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := issues.Delete(ctx, f.ws, issue.Identifier, f.actor, service.RoleOwner); err != nil {
		t.Fatal(err)
	}
	wakeups.RunDueOnce(ctx)
	rows, err := wakeups.ListForChat(ctx, f.ws, chat.ID)
	if err != nil || len(rows) != 1 || rows[0].Status != "failed" || !strings.Contains(rows[0].FailureReason, "deleted") {
		t.Fatalf("expected failed watch: %+v %v", rows, err)
	}
	retried, err := wakeups.Update(ctx, f.ws, w.ID, f.actor, service.UpdateWakeupInput{Status: new("pending"), DelayMinutes: new(60)})
	if err != nil || retried.Status != "pending" || retried.FailureReason != "" {
		t.Fatalf("expected pending retry: %+v %v", retried, err)
	}
	if _, err := chats.Archive(ctx, f.ws, f.owner, chat.ID); err != nil {
		t.Fatal(err)
	}
	rows, err = wakeups.ListForChat(ctx, f.ws, chat.ID)
	if err != nil || len(rows) != 1 || rows[0].Status != "cancelled" || rows[0].FailureReason != "chat archived" {
		t.Fatalf("expected archive cancellation: %+v %v", rows, err)
	}
}

func TestWakeupCreatorQuota(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	chats := service.NewChatService(f.pool, f.q, statusClock, f.runs)
	wakeups := service.NewWakeupService(f.pool, f.q, f.runs, statusClock, nil)
	in := service.CreateChatWakeupInput{Prompt: "Report", DelayMinutes: new(30 * 24 * 60)}
	issue := f.createRunIssue(t, "todo")
	for range 10 {
		if _, err := wakeups.CreateForIssue(ctx, f.ws, issue.Identifier, f.actor, service.CreateIssueWakeupInput{
			Prompt: in.Prompt, DelayMinutes: in.DelayMinutes, AgentID: &f.agent,
		}); err != nil {
			t.Fatal(err)
		}
	}
	for range 4 {
		chat, err := chats.Create(ctx, f.ws, f.owner, service.CreateChatInput{AgentID: f.agent})
		if err != nil {
			t.Fatal(err)
		}
		for range 10 {
			if _, err := wakeups.CreateForChat(ctx, f.ws, chat.ID, f.actor, in); err != nil {
				t.Fatal(err)
			}
		}
	}
	shared, err := chats.Create(ctx, f.ws, f.owner, service.CreateChatInput{AgentID: f.agent, Visibility: service.ChatVisibilityWorkspace})
	if err != nil {
		t.Fatal(err)
	}
	var validation service.ErrValidation
	if _, err := wakeups.CreateForChat(ctx, f.ws, shared.ID, f.actor, in); !errors.As(err, &validation) || validation.Field != "wakeups" || !strings.Contains(validation.Message, "50") {
		t.Fatalf("51st pending wakeup: %v", err)
	}
	peer := addPhase3Member(t, f, "wakeup-quota@example.com", "member")
	if _, err := wakeups.CreateForChat(service.WithMemberActor(ctx, peer), f.ws, shared.ID, service.Actor{Type: service.ActorMember, ID: peer}, in); err != nil {
		t.Fatalf("a second creator should have a separate quota: %v", err)
	}
}

func TestWakeupConditionRechecksIssueAndRunVisibility(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	wakeups := service.NewWakeupService(f.pool, f.q, f.runs, statusClock, nil)
	chats := service.NewChatService(f.pool, f.q, statusClock, f.runs)
	projects := service.NewProjectService(f.pool, f.q, statusClock, nil)
	project, err := projects.Create(t.Context(), f.ws, f.owner, service.ProjectInput{Name: new("Watched project")})
	if err != nil {
		t.Fatal(err)
	}
	issue, err := f.issues.Create(t.Context(), f.ws, f.actor, service.IssueInput{Title: new("Watched issue"), ProjectID: new(pgconv.UUID(project.ID))})
	if err != nil {
		t.Fatal(err)
	}
	runID := f.seedRun(t, issue.ID)
	peer := addPhase3Member(t, f, "wakeup-reader@example.com", "member")
	ctx := service.WithMemberActor(t.Context(), peer)
	actor := service.Actor{Type: service.ActorMember, ID: peer}
	chat, err := chats.Create(ctx, f.ws, peer, service.CreateChatInput{AgentID: f.agent})
	if err != nil {
		t.Fatal(err)
	}
	inputs := []service.CreateChatWakeupInput{
		{Prompt: "Report issue", Condition: &service.WakeupConditionInput{Type: "issue_status", Issue: issue.Identifier, Statuses: []string{"done"}}},
		{Prompt: "Report run", Condition: &service.WakeupConditionInput{Type: "run_finished", RunID: new(runID.String())}},
	}
	for _, in := range inputs {
		if _, err := wakeups.CreateForChat(ctx, f.ws, chat.ID, actor, in); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.pool.Exec(ctx, "UPDATE projects SET visibility='private' WHERE workspace_id=$1 AND id=$2", f.ws, project.ID); err != nil {
		t.Fatal(err)
	}
	for i, field := range []string{"condition.issue", "condition.run_id"} {
		var validation service.ErrValidation
		if _, err := wakeups.CreateForChat(ctx, f.ws, chat.ID, actor, inputs[i]); !errors.As(err, &validation) || validation.Field != field {
			t.Fatalf("expected %s validation for inaccessible target: %v", field, err)
		}
	}
	wakeups.RunDueOnce(t.Context())
	rows, err := wakeups.ListForChat(ctx, f.ws, chat.ID)
	if err != nil || len(rows) != 2 {
		t.Fatalf("got %+v, %v", rows, err)
	}
	for _, row := range rows {
		if row.Status != "failed" || row.FiredRunID != nil || !strings.Contains(row.FailureReason, "no longer accessible") {
			t.Fatalf("lost access should fail before dispatch: %+v", row)
		}
	}
}

func TestIssueConditionWakeupQueuesRunInput(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	wakeups := service.NewWakeupService(f.pool, f.q, f.runs, statusClock, nil)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	issue := f.createRunIssue(t, "todo")
	w, err := wakeups.CreateForIssue(ctx, f.ws, issue.Identifier, f.actor, service.CreateIssueWakeupInput{
		AgentID: &f.agent, Prompt: "Explain the result",
		Condition: &service.WakeupConditionInput{Type: "issue_status", Statuses: []string{"todo"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	wakeups.RunDueOnce(t.Context())
	rows, err := wakeups.ListForIssue(ctx, f.ws, issue.Identifier)
	if err != nil || len(rows) != 1 || rows[0].ID != w.ID || rows[0].FiredRunID == nil {
		t.Fatalf("issue wakeup = %+v, %v", rows, err)
	}
	run, err := f.runs.Get(ctx, f.ws, *rows[0].FiredRunID)
	if err != nil || run.IssueID.Bytes != issue.ID || run.TriggerKind != "wakeup" {
		t.Fatalf("queued wakeup run = %+v, %v", run, err)
	}
	inputs, err := f.q.ListRunInputs(ctx, db.ListRunInputsParams{WorkspaceID: f.ws, RunID: run.ID})
	if err != nil || len(inputs) != 1 || inputs[0].Kind != "initial_comment" {
		t.Fatalf("wakeup run inputs = %+v, %v", inputs, err)
	}
	for _, want := range []string{"Awaited: " + issue.Identifier, "condition_met", "Observed: " + issue.Identifier, "Re-verify", "reminding the user", "Explain the result"} {
		if !strings.Contains(inputs[0].Body, want) {
			t.Errorf("wakeup input is missing %q: %s", want, inputs[0].Body)
		}
	}
}

func TestWakeupChatArchiveWinsBeforeDestinationLock(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	ownerCtx := service.WithMemberActor(ctx, f.owner)
	chats := service.NewChatService(f.pool, f.q, statusClock, f.runs)
	wakeups := service.NewWakeupService(f.pool, f.q, f.runs, statusClock, nil)
	issue := f.createRunIssue(t, "todo")
	chat, err := chats.Create(ownerCtx, f.ws, f.owner, service.CreateChatInput{AgentID: f.agent})
	if err != nil {
		t.Fatal(err)
	}
	w, err := wakeups.CreateForChat(ownerCtx, f.ws, chat.ID, f.actor, service.CreateChatWakeupInput{
		Prompt: "Report", Condition: &service.WakeupConditionInput{Type: "issue_status", Issue: issue.Identifier, Statuses: []string{"todo"}},
	})
	if err != nil {
		t.Fatal(err)
	}

	tx, pid := f.lockRunTestRow(t, ctx, "SELECT pg_backend_pid() FROM chats WHERE workspace_id=$1 AND id=$2 FOR UPDATE", chat.ID)
	archived := make(chan error, 1)
	go func() {
		_, err := chats.Archive(ownerCtx, f.ws, f.owner, chat.ID)
		archived <- err
	}()
	f.waitRunLock(t, ctx, pid, 1)
	ticked := make(chan struct{})
	go func() {
		defer close(ticked)
		wakeups.RunDueOnce(ctx)
	}()
	f.waitRunLock(t, ctx, pid, 2)
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-archived; err != nil {
		t.Fatal(err)
	}
	<-ticked
	rows, err := wakeups.ListForChat(ownerCtx, f.ws, chat.ID)
	if err != nil || len(rows) != 1 || rows[0].ID != w.ID || rows[0].Status != "cancelled" || rows[0].FiredRunID != nil {
		t.Fatalf("chat wakeup after archive and tick = %+v, %v", rows, err)
	}
}
