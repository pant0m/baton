package service_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"baton/server/internal/service"
	"baton/server/internal/testutil"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/protocol"
)

func newRunChat(t *testing.T, f runFixture) (*service.ChatService, db.Chat) {
	t.Helper()
	chats := service.NewChatService(f.pool, f.q, statusClock, f.runs)
	chat, err := chats.Create(t.Context(), f.ws, f.owner, service.CreateChatInput{AgentID: f.agent})
	if err != nil {
		t.Fatal(err)
	}
	return chats, chat
}

func (f runFixture) claimCollaborationRun(t *testing.T) *protocol.RunExecutionBundle {
	t.Helper()
	bundle, err := f.runs.Claim(t.Context(), f.ws, f.owner, f.claim)
	if err != nil || bundle == nil {
		t.Fatalf("claim = %v, %v", bundle, err)
	}
	return bundle
}

func (f runFixture) startSteerable(t *testing.T, id uuid.UUID) {
	t.Helper()
	req := protocol.StartRunRequest{RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation}
	started, err := f.runs.StartRun(t.Context(), f.ws, f.owner, id, req)
	if err != nil || started.Steerable {
		t.Fatalf("initial start = %+v, %v", started, err)
	}
	req.Steerable = true
	ready, err := f.runs.StartRun(t.Context(), f.ws, f.owner, id, req)
	if err != nil || !ready.Steerable || !ready.StartedAt.Equal(started.StartedAt) {
		t.Fatalf("ready = %+v, %v", ready, err)
	}
	req.Steerable = false
	repeated, err := f.runs.StartRun(t.Context(), f.ws, f.owner, id, req)
	if err != nil || !repeated.Steerable {
		t.Fatalf("repeated start = %+v, %v", repeated, err)
	}
}

func TestChatSkillSelectionRequiresNewTurn(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	chats, chat := newRunChat(t, f)
	ctx := t.Context()
	if _, err := chats.SendMessage(ctx, f.ws, f.owner, chat.ID, service.SendChatMessageInput{Body: "First question"}); err != nil {
		t.Fatal(err)
	}
	current := f.claimCollaborationRun(t)
	f.startSteerable(t, current.Run.ID)
	_, err := chats.SendMessage(ctx, f.ws, f.owner, chat.ID, service.SendChatMessageInput{
		Body: "Help me plan", SkillSlug: "brainstorming", BusyAction: "steer", TargetRunID: &current.Run.ID,
	})
	var invalid service.ErrValidation
	if !errors.As(err, &invalid) || invalid.Field != "busy_action" {
		t.Fatalf("steer with a selected skill = %v, want a busy_action validation error", err)
	}
}

func TestChatOwnershipFIFOAndFullCleanup(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := t.Context()
	chats, chat := newRunChat(t, f)
	publisher := &testutil.RecordingPublisher{}
	chats.SetPublisher(publisher)
	f.runs.SetPublisher(publisher)
	admin := createWorkspaceUser(t, f.q, "chat-admin@example.com")
	testutil.AddWorkspaceMember(t, f.pool, f.ws, admin, "admin")
	if rows, _, err := chats.List(ctx, f.ws, admin, service.ChatListInput{}); err != nil || len(rows) > 0 {
		t.Fatalf("admin list = %v, %v", rows, err)
	}
	send := func(body, op string) service.SendChatMessageResult {
		t.Helper()
		result, err := chats.SendMessage(ctx, f.ws, f.owner, chat.ID, service.SendChatMessageInput{Body: body, ClientOpID: op})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	first := send("First question", "first")
	second := send("Second question", "second")
	third := send("Third question", "third")
	if replay := send("First question", "first"); !replay.Replayed || replay.Message.ID != first.Message.ID || replay.Run.ID != first.Run.ID {
		t.Fatalf("replay = %+v", replay)
	}
	if _, err := chats.SendMessage(ctx, f.ws, f.owner, chat.ID, service.SendChatMessageInput{Body: "changed", ClientOpID: "first"}); !errors.Is(err, service.ErrClientOpConflict) {
		t.Fatal(err)
	}
	runID := first.Run.ID
	for _, owner := range []uuid.UUID{admin, uuid.New()} {
		_, err := chats.Get(ctx, f.ws, owner, chat.ID, service.ChatGetInput{})
		if !errors.Is(err, service.ErrChatNotFound) {
			t.Fatal(err)
		}
		mutate := []func() error{
			func() error {
				_, err := chats.SendMessage(ctx, f.ws, owner, chat.ID, service.SendChatMessageInput{})
				return err
			},
			func() error { _, err := chats.UpdateTitle(ctx, f.ws, owner, chat.ID, "foreign"); return err },
			func() error { _, err := chats.ListRunEvents(ctx, f.ws, owner, chat.ID, runID, 0, 20); return err },
			func() error { _, err := chats.StopRun(ctx, f.ws, owner, chat.ID, runID); return err },
			func() error { return chats.AckDraftRecovery(ctx, f.ws, owner, chat.ID, runID) },
			func() error { _, err := chats.Archive(ctx, f.ws, owner, chat.ID); return err },
			func() error { _, err := chats.Restore(ctx, f.ws, owner, chat.ID); return err },
			func() error { return chats.Delete(ctx, f.ws, owner, chat.ID) },
		}
		for i, call := range mutate {
			if err := call(); !errors.Is(err, service.ErrChatNotFound) {
				t.Fatalf("foreign operation %d: %v", i, err)
			}
		}
	}
	member := service.WithMemberActor(ctx, f.owner)
	for i, call := range []func() error{
		func() error { _, err := f.runs.Get(ctx, f.ws, runID); return err },
		func() error { _, err := f.runs.CancelRun(member, f.ws, runID); return err },
		func() error { _, err := f.runs.ListEvents(ctx, f.ws, runID, 0, 20); return err },
		func() error { _, err := f.runs.ListUsage(ctx, f.ws, runID); return err },
		func() error { _, err := f.runs.ListInputs(ctx, f.ws, runID); return err },
		func() error { _, err := f.runs.FallbackFailedInput(member, f.ws, runID, uuid.New()); return err },
	} {
		if err := call(); !errors.Is(err, service.ErrRunNotFound) {
			t.Fatalf("generic operation %d: %v", i, err)
		}
	}
	if rows, _, err := f.runs.List(ctx, f.ws, service.RunListInput{Limit: 1}); err != nil || len(rows) != 0 {
		t.Fatalf("generic list = %v, %v", rows, err)
	}
	for i, want := range []service.SendChatMessageResult{first, second, third} {
		bundle := f.claimCollaborationRun(t)
		if bundle.Run.ID != want.Run.ID || bundle.Run.Scope != "chat" || bundle.Run.RunMode != "rpc" ||
			bundle.Run.ChatID == nil || *bundle.Run.ChatID != chat.ID || bundle.Chat.TurnSeq != int64(i+1) || bundle.Chat.TriggerBody != want.Message.Body ||
			bundle.Issue.ID != uuid.Nil {
			t.Fatalf("turn %d bundle = %+v", i, bundle)
		}
		if snapshot, err := json.Marshal(bundle.Chat); err != nil || strings.Contains(string(snapshot), "suggest_follow_ups") {
			t.Fatalf("turn %d chat snapshot asks the agent for follow-ups: %s, %v", i, snapshot, err)
		}
		for _, msg := range bundle.Chat.History {
			if msg.TurnSeq >= bundle.Chat.TurnSeq {
				t.Fatalf("future turn in history: %+v", msg)
			}
		}
		token, err := f.runs.AuthenticateRunToken(ctx, bundle.RunToken)
		if err != nil || token.Scope != "chat" || token.ChatID != chat.ID || token.IssueID != uuid.Nil {
			t.Fatalf("chat token = %+v, %v", token, err)
		}
		if i == 0 {
			runCtx := service.WithRunPrincipal(ctx, token, bundle.RunToken)
			if _, err := f.issues.Create(runCtx, f.ws, service.Actor{Type: "agent", ID: f.agent}, service.IssueInput{}); !errors.Is(err, service.ErrRunForbidden) {
				t.Fatal(err)
			}
			if _, err := f.issues.Move(runCtx, f.ws, "malformed", service.IssueMoveInput{}); !errors.Is(err, service.ErrRunForbidden) {
				t.Fatal(err)
			}
			comments := service.NewCommentService(f.pool, f.q, statusClock, service.CommentHooks{})
			if _, err := comments.Create(runCtx, f.ws, "malformed", service.Actor{}, service.CreateCommentInput{}); !errors.Is(err, service.ErrRunForbidden) {
				t.Fatal(err)
			}
		}
		if i == 2 {
			break
		}
		req := f.finishRequest("completed", "")
		req.SessionID, req.FinalText = "chat-session", "Answer"
		if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, bundle.Run.ID, req); err != nil {
			t.Fatal(err)
		}
	}
	f.startSteerable(t, third.Run.ID)
	steered, err := chats.SendMessage(ctx, f.ws, f.owner, chat.ID, service.SendChatMessageInput{Body: "Steer this turn", BusyAction: "steer", TargetRunID: &third.Run.ID})
	if err != nil || steered.RunInput == nil {
		t.Fatalf("steer = %+v, %v", steered, err)
	}
	log := protocol.EventsBatchRequest{RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation, Events: []protocol.RunEventItem{{Seq: 1, Kind: "message", Payload: json.RawMessage(`{"type":"turn_end","texts":["hello"],"thinkings":[]}`)}}}
	if _, err := f.runs.IngestEvents(ctx, f.ws, f.owner, third.Run.ID, log); err != nil {
		t.Fatal(err)
	}
	if err := f.runs.ReportUsage(ctx, f.ws, f.owner, third.Run.ID, protocol.UsageReportRequest{RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation, Usage: []protocol.UsageSnapshot{{Provider: "test", Model: "test"}}}); err != nil {
		t.Fatal(err)
	}
	if err := chats.Delete(ctx, f.ws, f.owner, chat.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.runs.IngestEvents(ctx, f.ws, f.owner, third.Run.ID, log); !errors.Is(err, service.ErrRunNotFound) {
		t.Fatal(err)
	}
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, third.Run.ID, f.finishRequest("completed", "")); !errors.Is(err, service.ErrRunNotFound) {
		t.Fatal(err)
	}
	for _, event := range publisher.Drain() {
		if event.UserID == nil || *event.UserID != f.owner {
			t.Fatalf("private publication escaped chat owner: %+v", event)
		}
	}
	var remaining int
	err = f.pool.QueryRow(ctx, `SELECT
  (SELECT count(*) FROM chats WHERE workspace_id=$1) +
  (SELECT count(*) FROM chat_messages WHERE workspace_id=$1) +
  (SELECT count(*) FROM agent_chat_sessions WHERE workspace_id=$1) +
  (SELECT count(*) FROM runs WHERE workspace_id=$1) +
  (SELECT count(*) FROM run_tokens WHERE workspace_id=$1) +
  (SELECT count(*) FROM run_events WHERE workspace_id=$1) +
  (SELECT count(*) FROM run_usage WHERE workspace_id=$1) +
  (SELECT count(*) FROM run_inputs WHERE workspace_id=$1)`, f.ws).Scan(&remaining)
	if err != nil || remaining != 0 {
		t.Fatalf("delete left %d rows, %v", remaining, err)
	}
}

// engineReplies are the canonical events each adapter streams for a reply
// that was interrupted, with the assistant text a chat must keep.
var engineReplies = map[string]struct {
	events []protocol.RunEventItem
	want   string
}{
	"claude code blocks": {events: []protocol.RunEventItem{
		{Kind: "thinking", Payload: json.RawMessage(`{"type":"block","text":"private plan"}`)},
		{Kind: "message", Payload: json.RawMessage(`{"type":"block","text":"Looking at the build."}`)},
		{Kind: "tool_start", Payload: json.RawMessage(`{"callId":"tu1","name":"Bash","args":{"command":"make"}}`)},
		{Kind: "tool_end", Payload: json.RawMessage(`{"callId":"tu1","isError":true,"result":"exit 2"}`)},
		{Kind: "message", Payload: json.RawMessage(`{"type":"block","text":"The build fails in step 2."}`)},
		{Kind: "status", Payload: json.RawMessage(`{"phase":"turn_end","subtype":"error_max_turns","isError":true}`)},
	}, want: "Looking at the build.\n\nThe build fails in step 2."},
	"codex blocks": {events: []protocol.RunEventItem{
		{Kind: "thinking", Payload: json.RawMessage(`{"type":"block","text":"reasoning"}`)},
		{Kind: "tool_start", Payload: json.RawMessage(`{"callId":"c1","name":"command_execution","args":{"command":"ls"}}`)},
		{Kind: "tool_end", Payload: json.RawMessage(`{"callId":"c1","name":"command_execution","result":{"output":"README.md"}}`)},
		{Kind: "message", Payload: json.RawMessage(`{"type":"block","text":"Only a README so far."}`)},
	}, want: "Only a README so far."},
	"grok deltas": {events: []protocol.RunEventItem{
		{Kind: "thinking", Payload: json.RawMessage(`{"type":"delta","delta":"hmm"}`)},
		{Kind: "message", Payload: json.RawMessage(`{"type":"delta","delta":"Hel"}`)},
		{Kind: "message", Payload: json.RawMessage(`{"type":"delta","delta":"lo"}`)},
		{Kind: "tool_start", Payload: json.RawMessage(`{"callId":"g1","name":"run_terminal_command","args":{"command":"date"}}`)},
		{Kind: "tool_update", Payload: json.RawMessage(`{"callId":"g1","partial":true,"result":"Mon"}`)},
		{Kind: "message", Payload: json.RawMessage(`{"type":"delta","delta":" world"}`)},
	}, want: "Hello world"},
	"pi turns": {events: []protocol.RunEventItem{
		{Kind: "message", Payload: json.RawMessage(`{"type":"delta","delta":"Checking"}`)},
		{Kind: "thinking", Payload: json.RawMessage(`{"type":"delta","delta":"plan"}`)},
		{Kind: "message", Payload: json.RawMessage(`{"type":"turn_end","texts":["Checking."],"thinkings":["plan"]}`)},
		{Kind: "tool_start", Payload: json.RawMessage(`{"callId":"p1","name":"read","args":{"path":"go.mod"}}`)},
		{Kind: "tool_end", Payload: json.RawMessage(`{"callId":"p1","result":{"content":[{"type":"text","text":"module x"}]}}`)},
		{Kind: "message", Payload: json.RawMessage(`{"type":"delta","delta":"It is module x"}`)},
	}, want: "Checking.\n\nIt is module x"},
}

func TestChatStopWaitsForCommittedOutputAndRecoversDraft(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"thinking only":                      "",
		"completed block and trailing delta": "first second",
		"partial redacted delta":             "partial [REDACTED] [REDACTED]",
	}
	for name, reply := range engineReplies {
		cases[name] = reply.want
	}
	for name, wantText := range cases {
		t.Run(name, func(t *testing.T) {
			f := newRunFixture(t)
			chats, chat := newRunChat(t, f)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			sent, err := chats.SendMessage(ctx, f.ws, f.owner, chat.ID, service.SendChatMessageInput{Body: "original"})
			if err != nil {
				t.Fatal(err)
			}
			f.claimCollaborationRun(t)
			tx, pid := f.lockRunTestRow(t, ctx, "SELECT pg_backend_pid() FROM runs WHERE workspace_id=$1 AND id=$2 FOR UPDATE", sent.Run.ID)
			q := f.q.WithTx(tx)
			events := []protocol.RunEventItem{{Kind: "thinking", Payload: json.RawMessage(`{"type":"delta","delta":"private reasoning"}`)}}
			switch name {
			case "partial redacted delta":
				events = append(events, protocol.RunEventItem{Kind: "message", Payload: json.RawMessage(`{"type":"delta","delta":"partial [REDACTED] [REDACTED]"}`)})
			case "completed block and trailing delta":
				events = append(events,
					protocol.RunEventItem{Kind: "message", Payload: json.RawMessage(`{"type":"delta","delta":"first"}`)},
					protocol.RunEventItem{Kind: "message", Payload: json.RawMessage(`{"type":"turn_end","texts":["first"],"thinkings":[]}`)},
					protocol.RunEventItem{Kind: "message", Payload: json.RawMessage(`{"type":"delta","delta":" second"}`)})
			default:
				events = append(events, engineReplies[name].events...)
			}
			for i, ev := range events {
				if _, err := q.InsertRunEvent(ctx, db.InsertRunEventParams{WorkspaceID: f.ws, RunID: sent.Run.ID, Seq: int64(i + 1), Kind: ev.Kind, Payload: ev.Payload, CreatedAt: statusClock()}); err != nil {
					t.Fatal(err)
				}
			}
			type result struct {
				result service.StopChatRunResult
				err    error
			}
			receive := make(chan result, 1)
			go func() {
				out, err := chats.StopRun(ctx, f.ws, f.owner, chat.ID, sent.Run.ID)
				receive <- result{out, err}
			}()
			f.waitRunLock(t, ctx, pid, 1)
			if err := tx.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			got := <-receive
			if got.err != nil || got.result.Run.Status != "cancelled" {
				t.Fatalf("stop = %+v", got)
			}
			detail, err := chats.Get(ctx, f.ws, f.owner, chat.ID, service.ChatGetInput{})
			if err != nil {
				t.Fatal(err)
			}
			if wantText != "" {
				if got.result.RestoredDraft != nil || len(detail.Messages) != 2 || detail.PendingDraftRecovery != nil {
					t.Fatalf("stop detail = %+v", detail)
				}
				for _, msg := range detail.Messages {
					if msg.Role == "assistant" && (msg.Body != wantText) {
						t.Fatalf("assistant = %+v", msg)
					}
				}
			} else {
				if got.result.RestoredDraft == nil || *got.result.RestoredDraft != "original" || detail.PendingDraftRecovery == nil || detail.PendingDraftRecovery.Body != "original" || len(detail.Messages) != 0 {
					t.Fatalf("draft = %+v, detail = %+v", got.result, detail)
				}
				if err := chats.AckDraftRecovery(ctx, f.ws, f.owner, chat.ID, uuid.New()); err != nil {
					t.Fatal(err)
				}
				replay, err := chats.StopRun(ctx, f.ws, f.owner, chat.ID, sent.Run.ID)
				if err != nil || replay.RestoredDraft == nil || *replay.RestoredDraft != "original" {
					t.Fatalf("stop replay = %+v, %v", replay, err)
				}
				if err := chats.AckDraftRecovery(ctx, f.ws, f.owner, chat.ID, sent.Run.ID); err != nil {
					t.Fatal(err)
				}
				replay, err = chats.StopRun(ctx, f.ws, f.owner, chat.ID, sent.Run.ID)
				if err != nil || replay.RestoredDraft != nil {
					t.Fatalf("acknowledged replay = %+v, %v", replay, err)
				}
			}
			if _, err := f.runs.IngestEvents(ctx, f.ws, f.owner, sent.Run.ID, protocol.EventsBatchRequest{RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation, Events: []protocol.RunEventItem{{Seq: 7, Kind: "message", Payload: json.RawMessage(`{}`)}}}); !errors.Is(err, service.ErrRunNotActive) {
				t.Fatal(err)
			}
		})
	}
}

func TestChatFailedRunKeepsStreamedReplyForEveryEngine(t *testing.T) {
	t.Parallel()
	for name, reply := range engineReplies {
		t.Run(name, func(t *testing.T) {
			f := newRunFixture(t)
			chats, chat := newRunChat(t, f)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			sent, err := chats.SendMessage(ctx, f.ws, f.owner, chat.ID, service.SendChatMessageInput{Body: "question"})
			if err != nil {
				t.Fatal(err)
			}
			f.claimCollaborationRun(t)
			events := make([]protocol.RunEventItem, len(reply.events))
			for i, event := range reply.events {
				event.Seq = int64(i + 1)
				events[i] = event
			}
			if _, err := f.runs.IngestEvents(ctx, f.ws, f.owner, sent.Run.ID, protocol.EventsBatchRequest{
				RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation, Events: events,
			}); err != nil {
				t.Fatal(err)
			}
			req := f.finishRequest("failed", "transient")
			req.FailureMessage = "engine crashed"
			if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, sent.Run.ID, req); err != nil {
				t.Fatal(err)
			}
			detail, err := chats.Get(ctx, f.ws, f.owner, chat.ID, service.ChatGetInput{})
			if err != nil {
				t.Fatal(err)
			}
			var assistant *db.ChatMessage
			for i := range detail.Messages {
				if detail.Messages[i].Role == "assistant" {
					assistant = &detail.Messages[i]
				}
			}
			if assistant == nil || assistant.Body != reply.want || assistant.Status != "failed" {
				t.Fatalf("assistant = %+v, want body %q", assistant, reply.want)
			}
		})
	}
}

func TestChatFailedSteerAcknowledgementDefersToStopOrDelete(t *testing.T) {
	t.Parallel()
	for _, remove := range []bool{false, true} {
		t.Run(map[bool]string{false: "stop", true: "delete"}[remove], func(t *testing.T) {
			f := newRunFixture(t)
			chats, chat := newRunChat(t, f)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			sent, err := chats.SendMessage(ctx, f.ws, f.owner, chat.ID, service.SendChatMessageInput{Body: "original"})
			if err != nil {
				t.Fatal(err)
			}
			f.claimCollaborationRun(t)
			f.startSteerable(t, sent.Run.ID)
			steer, err := chats.SendMessage(ctx, f.ws, f.owner, chat.ID, service.SendChatMessageInput{Body: "steer", BusyAction: "steer"})
			if err != nil {
				t.Fatal(err)
			}
			tx, pid := f.lockRunTestRow(t, ctx, "SELECT pg_backend_pid() FROM runs WHERE workspace_id=$1 AND id=$2 FOR UPDATE", sent.Run.ID)
			stopped := make(chan error, 1)
			go func() {
				if remove {
					stopped <- chats.Delete(ctx, f.ws, f.owner, chat.ID)
					return
				}
				_, err := chats.StopRun(ctx, f.ws, f.owner, chat.ID, sent.Run.ID)
				stopped <- err
			}()
			f.waitRunLock(t, ctx, pid, 1)
			acked := make(chan error, 1)
			go func() {
				_, err := f.runs.AckRunInput(ctx, f.ws, f.owner, sent.Run.ID, steer.RunInput.ID, protocol.AckRunInputRequest{RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation, Status: "failed"})
				acked <- err
			}()
			f.waitRunLock(t, ctx, pid, 2)
			if err := tx.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			if err := <-stopped; err != nil {
				t.Fatal(err)
			}
			err = <-acked
			if remove && !errors.Is(err, service.ErrRunNotFound) || !remove && !errors.Is(err, service.ErrRunNotActive) {
				t.Fatalf("obsolete acknowledgement = %v", err)
			}
			if bundle, err := f.runs.Claim(ctx, f.ws, f.owner, f.claim); err != nil || bundle != nil {
				t.Fatalf("obsolete fallback claim = %v, %v", bundle, err)
			}
		})
	}
}

func TestChatFallbackAcknowledgementAndRetryKeepTurnOrder(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := t.Context()
	chats, chat := newRunChat(t, f)
	post := func(body, action string) service.SendChatMessageResult {
		t.Helper()
		out, err := chats.SendMessage(ctx, f.ws, f.owner, chat.ID, service.SendChatMessageInput{Body: body, BusyAction: action})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	first := post("Initial", "")
	f.mustClaim(t, first.Run.ID)
	f.startSteerable(t, first.Run.ID)
	if err := f.runs.UpdateSession(ctx, f.ws, f.owner, first.Run.ID, protocol.SessionUpdateRequest{RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation, SessionID: "failed-session"}); err != nil {
		t.Fatal(err)
	}
	second := post("Queued second", "queue")
	steered := post("Failed steer", "steer")
	ack := protocol.AckRunInputRequest{RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation, Status: "failed"}
	saved, err := f.runs.AckRunInput(ctx, f.ws, f.owner, first.Run.ID, steered.RunInput.ID, ack)
	if err != nil || saved.Status != "fallback_queued" || saved.FallbackRunID == nil {
		t.Fatalf("ack = %+v, %v", saved, err)
	}
	again, err := f.runs.AckRunInput(ctx, f.ws, f.owner, first.Run.ID, steered.RunInput.ID, ack)
	if err != nil || again.FallbackRunID == nil || *again.FallbackRunID != *saved.FallbackRunID {
		t.Fatalf("replayed ack = %+v, %v", again, err)
	}
	finished, err := f.runs.FinishRun(ctx, f.ws, f.owner, first.Run.ID, f.finishRequest("failed", "transient"))
	if err != nil || finished.RetryRunID == nil {
		t.Fatalf("retry = %+v, %v", finished, err)
	}
	retry := f.mustClaim(t, *finished.RetryRunID)
	if retry.Run.Attempt != 2 || retry.Run.SessionID != "" || retry.Chat.TurnSeq != 1 || retry.Chat.TriggerBody != "Initial" {
		t.Fatalf("retry bundle = %+v", retry)
	}
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, retry.Run.ID, f.finishRequest("completed", "")); err != nil {
		t.Fatal(err)
	}
	next := f.mustClaim(t, second.Run.ID)
	if next.Chat.TurnSeq != 2 {
		t.Fatalf("next turn = %+v", next.Chat)
	}
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, next.Run.ID, f.finishRequest("completed", "")); err != nil {
		t.Fatal(err)
	}
	fallback := f.mustClaim(t, *saved.FallbackRunID)
	if fallback.Chat.TurnSeq != 3 || fallback.Chat.TriggerBody != "Failed steer" {
		t.Fatalf("fallback = %+v", fallback.Chat)
	}
	detail, err := chats.Get(ctx, f.ws, f.owner, chat.ID, service.ChatGetInput{Limit: 1, BeforeTurnSeq: new(int64(2))})
	if err != nil || len(detail.Messages) != 2 {
		t.Fatalf("turn group = %+v, %v", detail, err)
	}
	for _, msg := range detail.Messages {
		if msg.TurnSeq != 1 {
			t.Fatalf("wrong turn = %+v", msg)
		}
	}
}

func TestChatTransientRetrySkipsEmptyFailedBubbleAndPreservesPartialOutput(t *testing.T) {
	t.Parallel()
	t.Run("empty attempt 1 then attempt 2 completes", func(t *testing.T) {
		f := newRunFixture(t)
		ctx := t.Context()
		chats, chat := newRunChat(t, f)
		publisher := &testutil.RecordingPublisher{}
		f.runs.SetPublisher(publisher)

		sent, err := chats.SendMessage(ctx, f.ws, f.owner, chat.ID, service.SendChatMessageInput{Body: "Hello"})
		if err != nil {
			t.Fatal(err)
		}
		f.mustClaim(t, sent.Run.ID)
		publisher.Drain()

		firstOut, err := f.runs.FinishRun(ctx, f.ws, f.owner, sent.Run.ID, f.finishRequest("failed", "transient"))
		if err != nil || firstOut.RetryRunID == nil {
			t.Fatalf("attempt 1 finish = %+v, %v", firstOut, err)
		}
		for _, ev := range publisher.Drain() {
			if ev.Type == service.EventChatMessageChanged {
				t.Fatalf("attempt 1 with empty output emitted assistant message event: %+v", ev)
			}
		}

		retry := f.mustClaim(t, *firstOut.RetryRunID)
		doneReq := f.finishRequest("completed", "")
		doneReq.FinalText = "Final answer"
		if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, retry.Run.ID, doneReq); err != nil {
			t.Fatal(err)
		}

		detail, err := chats.Get(ctx, f.ws, f.owner, chat.ID, service.ChatGetInput{})
		if err != nil {
			t.Fatal(err)
		}
		var assistants []db.ChatMessage
		for _, m := range detail.Messages {
			if m.Role == "assistant" {
				assistants = append(assistants, m)
			}
		}
		if len(assistants) != 1 || assistants[0].Status != "committed" || assistants[0].Body != "Final answer" || assistants[0].RunID.Bytes != retry.Run.ID {
			t.Fatalf("assistants = %+v, want 1 committed reply from attempt 2", assistants)
		}
	})

	t.Run("empty attempt 1 then attempt 2 fails", func(t *testing.T) {
		f := newRunFixture(t)
		ctx := t.Context()
		chats, chat := newRunChat(t, f)

		sent, err := chats.SendMessage(ctx, f.ws, f.owner, chat.ID, service.SendChatMessageInput{Body: "Hello"})
		if err != nil {
			t.Fatal(err)
		}
		f.mustClaim(t, sent.Run.ID)
		firstOut, err := f.runs.FinishRun(ctx, f.ws, f.owner, sent.Run.ID, f.finishRequest("failed", "transient"))
		if err != nil || firstOut.RetryRunID == nil {
			t.Fatalf("attempt 1 finish = %+v, %v", firstOut, err)
		}

		retry := f.mustClaim(t, *firstOut.RetryRunID)
		secondOut, err := f.runs.FinishRun(ctx, f.ws, f.owner, retry.Run.ID, f.finishRequest("failed", "transient"))
		if err != nil || secondOut.RetryRunID != nil {
			t.Fatalf("attempt 2 finish = %+v, %v", secondOut, err)
		}

		detail, err := chats.Get(ctx, f.ws, f.owner, chat.ID, service.ChatGetInput{})
		if err != nil {
			t.Fatal(err)
		}
		var assistants []db.ChatMessage
		for _, m := range detail.Messages {
			if m.Role == "assistant" {
				assistants = append(assistants, m)
			}
		}
		if len(assistants) != 1 || assistants[0].Status != "failed" || assistants[0].Body != "" || assistants[0].RunID.Bytes != retry.Run.ID {
			t.Fatalf("assistants = %+v, want 1 failed bubble from attempt 2", assistants)
		}
	})

	t.Run("partial streamed output on attempt 1 is preserved", func(t *testing.T) {
		f := newRunFixture(t)
		ctx := t.Context()
		chats, chat := newRunChat(t, f)

		sent, err := chats.SendMessage(ctx, f.ws, f.owner, chat.ID, service.SendChatMessageInput{Body: "Hello"})
		if err != nil {
			t.Fatal(err)
		}
		f.mustClaim(t, sent.Run.ID)
		if _, err := f.runs.IngestEvents(ctx, f.ws, f.owner, sent.Run.ID, protocol.EventsBatchRequest{
			RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation,
			Events: []protocol.RunEventItem{{Seq: 1, Kind: "message", Payload: json.RawMessage(`{"type":"delta","delta":"Partial reply"}`)}},
		}); err != nil {
			t.Fatal(err)
		}

		firstOut, err := f.runs.FinishRun(ctx, f.ws, f.owner, sent.Run.ID, f.finishRequest("failed", "transient"))
		if err != nil || firstOut.RetryRunID == nil {
			t.Fatalf("attempt 1 finish = %+v, %v", firstOut, err)
		}
		retry := f.mustClaim(t, *firstOut.RetryRunID)
		doneReq := f.finishRequest("completed", "")
		doneReq.FinalText = "Complete retry reply"
		if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, retry.Run.ID, doneReq); err != nil {
			t.Fatal(err)
		}

		detail, err := chats.Get(ctx, f.ws, f.owner, chat.ID, service.ChatGetInput{})
		if err != nil {
			t.Fatal(err)
		}
		var assistants []db.ChatMessage
		for _, m := range detail.Messages {
			if m.Role == "assistant" {
				assistants = append(assistants, m)
			}
		}
		if len(assistants) != 2 {
			t.Fatalf("assistants = %+v, want both partial failed bubble and retry reply", assistants)
		}
	})
}

func TestAgentArchiveFencesChatSendAndTerminalizesPendingInputs(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	f.agents.Runs = f.runs
	chats, chat := newRunChat(t, f)
	publisher := &testutil.RecordingPublisher{}
	f.runs.SetPublisher(publisher)
	ctx, cancel := context.WithTimeout(service.WithMemberActor(t.Context(), f.owner), 5*time.Second)
	defer cancel()
	first, err := chats.SendMessage(ctx, f.ws, f.owner, chat.ID, service.SendChatMessageInput{Body: "Initial"})
	if err != nil {
		t.Fatal(err)
	}
	f.mustClaim(t, first.Run.ID)
	f.startSteerable(t, first.Run.ID)
	steered, err := chats.SendMessage(ctx, f.ws, f.owner, chat.ID, service.SendChatMessageInput{Body: "Arrived before archive", BusyAction: "steer"})
	if err != nil {
		t.Fatal(err)
	}
	tx, pid := f.lockRunTestRow(t, ctx, "SELECT pg_backend_pid() FROM agents WHERE workspace_id=$1 AND id=$2 FOR UPDATE", f.agent)
	archived, sent := make(chan error, 1), make(chan error, 1)
	go func() { _, err := f.agents.Archive(ctx, f.ws, f.agent); archived <- err }()
	f.waitRunLock(t, ctx, pid, 1)
	go func() {
		_, err := chats.SendMessage(ctx, f.ws, f.owner, chat.ID, service.SendChatMessageInput{Body: "Racing send", BusyAction: "queue"})
		sent <- err
	}()
	f.waitRunLock(t, ctx, pid, 2)
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-archived; err != nil {
		t.Fatal(err)
	}
	if err := <-sent; !errors.Is(err, service.ErrAgentAlreadyArchived) {
		t.Fatal(err)
	}
	inputs, err := f.q.ListRunInputs(ctx, db.ListRunInputsParams{WorkspaceID: f.ws, RunID: first.Run.ID})
	if err != nil || len(inputs) != 1 || inputs[0].ID != steered.RunInput.ID || inputs[0].Status != "failed" || inputs[0].FailureReason != "agent_archived" {
		t.Fatalf("inputs = %+v, %v", inputs, err)
	}
	for _, event := range publisher.Drain() {
		if event.UserID == nil || *event.UserID != f.owner {
			t.Fatalf("unscoped run event %+v", event)
		}
	}
	detail, err := chats.Get(ctx, f.ws, f.owner, chat.ID, service.ChatGetInput{})
	if err != nil || detail.ActiveRun != nil || len(detail.QueuedRuns) != 0 || len(detail.Messages) != 2 {
		t.Fatalf("detail = %+v, %v", detail, err)
	}
}

func TestChatRecoveryAndFinishUseSameFinalizationFence(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	chats, chat := newRunChat(t, f)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	sent, err := chats.SendMessage(ctx, f.ws, f.owner, chat.ID, service.SendChatMessageInput{Body: "Initial"})
	if err != nil {
		t.Fatal(err)
	}
	f.mustClaim(t, sent.Run.ID)
	publisher := &testutil.RecordingPublisher{}
	f.runs.SetPublisher(publisher)
	tx, pid := f.lockRunTestRow(t, ctx, "SELECT pg_backend_pid() FROM runs WHERE workspace_id=$1 AND id=$2 FOR UPDATE", sent.Run.ID)
	if _, err := tx.Exec(ctx, "UPDATE runs SET last_heartbeat_at=$3 WHERE workspace_id=$1 AND id=$2", f.ws, sent.Run.ID, statusClock().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	type result struct {
		out protocol.FinishRunResponse
		err error
	}
	recovered, finished := make(chan result, 1), make(chan result, 1)
	go func() {
		out, err := f.runs.RecoverOrphanRun(ctx, f.ws, sent.Run.ID, f.claim.Generation, time.Minute)
		recovered <- result{out, err}
	}()
	f.waitRunLock(t, ctx, pid, 1)
	go func() {
		out, err := f.runs.FinishRun(ctx, f.ws, f.owner, sent.Run.ID, f.finishRequest("failed", "transient"))
		finished <- result{out, err}
	}()
	f.waitRunLock(t, ctx, pid, 2)
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	a, b := <-recovered, <-finished
	if a.err != nil || b.err != nil || a.out.RetryRunID == nil || b.out.RetryRunID == nil || *a.out.RetryRunID != *b.out.RetryRunID {
		t.Fatalf("recover/finish = %+v, %+v", a, b)
	}
	detail, err := chats.Get(ctx, f.ws, f.owner, chat.ID, service.ChatGetInput{})
	if err != nil || len(detail.QueuedRuns) != 1 {
		t.Fatalf("queued retry = %+v, %v", detail, err)
	}
	for _, event := range publisher.Drain() {
		if event.UserID == nil || *event.UserID != f.owner {
			t.Fatalf("unscoped recovery event %+v", event)
		}
	}
}

func TestDelayedChatRunEventRetainsAudienceAfterDelete(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	chats, chat := newRunChat(t, f)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	sent, err := chats.SendMessage(ctx, f.ws, f.owner, chat.ID, service.SendChatMessageInput{Body: "Initial"})
	if err != nil {
		t.Fatal(err)
	}
	f.mustClaim(t, sent.Run.ID)
	entered, release := make(chan struct{}), make(chan struct{})
	defer close(release)
	observer := &issueCommitObserver{onEvent: func(event service.Event) {
		if event.Type != service.EventRunEventCreated {
			return
		}
		close(entered)
		select {
		case <-release:
		case <-ctx.Done():
		}
	}}
	f.runs.SetPublisher(observer)
	chats.SetPublisher(observer)
	done := make(chan error, 1)
	go func() {
		_, err := f.runs.IngestEvents(ctx, f.ws, f.owner, sent.Run.ID, protocol.EventsBatchRequest{RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation,
			Events: []protocol.RunEventItem{{Seq: 1, Kind: "message", Payload: json.RawMessage(`{}`)}}})
		done <- err
	}()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if err := chats.Delete(ctx, f.ws, f.owner, chat.ID); err != nil {
		t.Fatal(err)
	}
	// Release the publisher after the chat row and its owner lookup are gone.
	release <- struct{}{}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	events := observer.Drain()
	if len(events) != 2 || events[0].Type != service.EventChatDeleted || events[1].Type != service.EventRunEventCreated {
		t.Fatalf("events = %+v", events)
	}
	for _, event := range events {
		if event.UserID == nil || *event.UserID != f.owner {
			t.Fatalf("event escaped its owner %+v", event)
		}
	}
}

func TestChatSendReplaysAfterZeroOutputStop(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := t.Context()
	chats, chat := newRunChat(t, f)
	in := service.SendChatMessageInput{Body: "restore this draft", ClientOpID: "stopped-send"}
	sent, err := chats.SendMessage(ctx, f.ws, f.owner, chat.ID, in)
	if err != nil || sent.Run == nil {
		t.Fatalf("send = %+v, %v", sent, err)
	}
	stopped, err := chats.StopRun(ctx, f.ws, f.owner, chat.ID, sent.Run.ID)
	if err != nil || stopped.RestoredDraft == nil || *stopped.RestoredDraft != in.Body {
		t.Fatalf("stop = %+v, %v", stopped, err)
	}
	replay, err := chats.SendMessage(ctx, f.ws, f.owner, chat.ID, in)
	if err != nil || !replay.Replayed || replay.Message.ID != sent.Message.ID ||
		replay.Run == nil || replay.Run.ID != sent.Run.ID || replay.Run.Status != "cancelled" {
		t.Fatalf("send replay = %+v, %v", replay, err)
	}
	detail, err := chats.Get(ctx, f.ws, f.owner, chat.ID, service.ChatGetInput{})
	if err != nil || len(detail.Messages) != 0 || detail.Chat.NextTurnSeq != 1 || detail.PendingDraftRecovery == nil ||
		detail.PendingDraftRecovery.Body != in.Body {
		t.Fatalf("stopped chat = %+v, %v", detail, err)
	}
	if err := chats.Delete(ctx, f.ws, f.owner, chat.ID); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := f.pool.QueryRow(ctx, "SELECT count(*) FROM chat_messages WHERE workspace_id = $1 AND chat_id = $2", f.ws, chat.ID).Scan(&count); err != nil || count != 0 {
		t.Fatalf("messages after chat deletion = %d, %v", count, err)
	}
}

func TestChatWithdrawnReceiptKeepsOriginalRun(t *testing.T) {
	t.Parallel()
	for _, fallback := range []bool{false, true} {
		name := "transient retry"
		if fallback {
			name = "failed steer fallback"
		}
		t.Run(name, func(t *testing.T) {
			f := newRunFixture(t)
			ctx := t.Context()
			chats, chat := newRunChat(t, f)
			in := service.SendChatMessageInput{Body: "restore this draft", ClientOpID: "withdrawn-run"}
			if fallback {
				initial, err := chats.SendMessage(ctx, f.ws, f.owner, chat.ID, service.SendChatMessageInput{Body: "Initial"})
				if err != nil {
					t.Fatal(err)
				}
				f.mustClaim(t, initial.Run.ID)
				f.startSteerable(t, initial.Run.ID)
				in.BusyAction = "steer"
			}
			send := func() service.SendChatMessageResult {
				t.Helper()
				out, err := chats.SendMessage(ctx, f.ws, f.owner, chat.ID, in)
				if err != nil || out.Run == nil {
					t.Fatalf("send = %+v, %v", out, err)
				}
				return out
			}
			sent := send()
			originalID := sent.Run.ID
			var stopID uuid.UUID
			if fallback {
				ack, err := f.runs.AckRunInput(ctx, f.ws, f.owner, originalID, sent.RunInput.ID, protocol.AckRunInputRequest{
					RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation, Status: "failed",
				})
				if err != nil || ack.FallbackRunID == nil {
					t.Fatalf("ack = %+v, %v", ack, err)
				}
				stopID = *ack.FallbackRunID
			} else {
				f.mustClaim(t, originalID)
				finished, err := f.runs.FinishRun(ctx, f.ws, f.owner, originalID, f.finishRequest("failed", "transient"))
				if err != nil || finished.RetryRunID == nil {
					t.Fatalf("finish = %+v, %v", finished, err)
				}
				stopID = *finished.RetryRunID
				if retry := f.mustClaim(t, stopID); retry.Run.Attempt != 2 {
					t.Fatalf("retry attempt = %d, want 2", retry.Run.Attempt)
				}
			}

			stopped, err := chats.StopRun(ctx, f.ws, f.owner, chat.ID, stopID)
			if err != nil || stopped.RestoredDraft == nil || *stopped.RestoredDraft != in.Body {
				t.Fatalf("stop = %+v, %v", stopped, err)
			}
			if !fallback {
				detail, err := chats.Get(ctx, f.ws, f.owner, chat.ID, service.ChatGetInput{})
				if err != nil || len(detail.Messages) != 0 {
					t.Fatalf("transient retry stop left orphan messages = %+v, %v", detail.Messages, err)
				}
			}
			replay := send()
			if !replay.Replayed || !replay.Message.WithdrawnAt.Valid || replay.Message.ID != sent.Message.ID ||
				!replay.Message.RunID.Valid || replay.Message.RunID.Bytes != originalID || replay.Run.ID != originalID {
				t.Fatalf("replay = %+v, want original run %s", replay, originalID)
			}
			if fallback && (replay.RunInput == nil || replay.RunInput.ID != sent.RunInput.ID || replay.RunInput.RunID != originalID) {
				t.Fatalf("replayed input = %+v, want original input %+v", replay.RunInput, sent.RunInput)
			}
		})
	}
}

func TestChatQueriesRequireOwnerWithinWorkspace(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := t.Context()
	chats, chat := newRunChat(t, f)
	if _, err := chats.SendMessage(ctx, f.ws, f.owner, chat.ID, service.SendChatMessageInput{Body: "Private message"}); err != nil {
		t.Fatal(err)
	}
	other := createWorkspaceUser(t, f.q, "other-chat-owner@example.com")
	testutil.AddWorkspaceMember(t, f.pool, f.ws, other, "admin")
	list := db.ListChatMessagesParams{WorkspaceID: f.ws, OwnerUserID: other, ID: chat.ID, PageSize: 10}
	if rows, err := f.q.ListChatMessages(ctx, list); err != nil || len(rows) != 0 {
		t.Fatalf("wrong-owner message query returned %d rows, %v", len(rows), err)
	}
	list.OwnerUserID = f.owner
	if rows, err := f.q.ListChatMessages(ctx, list); err != nil || len(rows) != 1 {
		t.Fatalf("owner message query returned %d rows, %v", len(rows), err)
	}
	draft := db.SetChatPendingDraftRecoveryParams{
		WorkspaceID: f.ws, OwnerUserID: other, ID: chat.ID,
		PendingDraftRecovery: []byte(`{"body":"new draft"}`), UpdatedAt: statusClock(),
	}
	if _, err := f.q.SetChatPendingDraftRecovery(ctx, draft); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("wrong-owner draft write = %v", err)
	}
	draft.OwnerUserID = f.owner
	if updated, err := f.q.SetChatPendingDraftRecovery(ctx, draft); err != nil || len(updated.PendingDraftRecovery) == 0 {
		t.Fatalf("owner draft write = %s, %v", updated.PendingDraftRecovery, err)
	}
}

func TestChatGetIncludesRunSummaries(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := t.Context()
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	f.runs = service.NewRunService(f.pool, f.q, clock)
	chats := service.NewChatService(f.pool, f.q, clock, f.runs)
	chat, err := chats.Create(ctx, f.ws, f.owner, service.CreateChatInput{AgentID: f.agent})
	if err != nil {
		t.Fatal(err)
	}

	// Empty chat returns a non-nil empty slice so JSON encodes [].
	empty, err := chats.Get(ctx, f.ws, f.owner, chat.ID, service.ChatGetInput{})
	if err != nil {
		t.Fatal(err)
	}
	if empty.RunSummaries == nil || len(empty.RunSummaries) != 0 {
		t.Fatalf("empty run summaries = %#v, want non-nil empty slice", empty.RunSummaries)
	}

	// Turn 1: completed run with 2 model usage rows, 2 tool_start events, and 4500ms duration.
	turn1, err := chats.SendMessage(ctx, f.ws, f.owner, chat.ID, service.SendChatMessageInput{Body: "Inspect repo"})
	if err != nil {
		t.Fatal(err)
	}
	r1ID := turn1.Run.ID
	f.claimCollaborationRun(t)
	now = now.Add(500 * time.Millisecond)
	r1Started := now
	if _, err := f.runs.StartRun(ctx, f.ws, f.owner, r1ID, protocol.StartRunRequest{RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.runs.IngestEvents(ctx, f.ws, f.owner, r1ID, protocol.EventsBatchRequest{
		RuntimeID:  f.claim.RuntimeID,
		Generation: f.claim.Generation,
		Events: []protocol.RunEventItem{
			{Seq: 1, Kind: "tool_start", Payload: json.RawMessage(`{"callId":"c1","name":"read"}`), CreatedAt: now},
			{Seq: 2, Kind: "tool_end", Payload: json.RawMessage(`{"callId":"c1","name":"read"}`), CreatedAt: now},
			{Seq: 3, Kind: "tool_start", Payload: json.RawMessage(`{"callId":"c2","name":"grep"}`), CreatedAt: now},
			{Seq: 4, Kind: "message", Payload: json.RawMessage(`{"type":"delta","delta":"Done"}`), CreatedAt: now},
		},
	}); err != nil {
		t.Fatal(err)
	}
	cost1, cost2 := 0.015, 0.005
	if err := f.runs.ReportUsage(ctx, f.ws, f.owner, r1ID, protocol.UsageReportRequest{
		RuntimeID:  f.claim.RuntimeID,
		Generation: f.claim.Generation,
		Usage: []protocol.UsageSnapshot{
			{Provider: "openai", Model: "gpt-5", InputTokens: 300, OutputTokens: 100, TotalTokens: 400, CostUSD: &cost1, ObservationSeq: 1},
			{Provider: "anthropic", Model: "claude", InputTokens: 120, OutputTokens: 80, TotalTokens: 200, CostUSD: &cost2, ObservationSeq: 2},
		},
	}); err != nil {
		t.Fatal(err)
	}
	now = now.Add(4500 * time.Millisecond)
	r1Finished := now
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, r1ID, protocol.FinishRunRequest{
		RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation, Outcome: "completed", FinalText: "All set",
	}); err != nil {
		t.Fatal(err)
	}

	// Turn 2: currently running (started, not finished, no usage yet, 1 tool_start).
	now = now.Add(time.Second)
	turn2, err := chats.SendMessage(ctx, f.ws, f.owner, chat.ID, service.SendChatMessageInput{Body: "Follow up"})
	if err != nil {
		t.Fatal(err)
	}
	r2ID := turn2.Run.ID
	f.claimCollaborationRun(t)
	now = now.Add(time.Second)
	r2Started := now
	if _, err := f.runs.StartRun(ctx, f.ws, f.owner, r2ID, protocol.StartRunRequest{RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.runs.IngestEvents(ctx, f.ws, f.owner, r2ID, protocol.EventsBatchRequest{
		RuntimeID:  f.claim.RuntimeID,
		Generation: f.claim.Generation,
		Events: []protocol.RunEventItem{
			{Seq: 1, Kind: "tool_start", Payload: json.RawMessage(`{"callId":"c3","name":"bash"}`), CreatedAt: now},
		},
	}); err != nil {
		t.Fatal(err)
	}

	detail, err := chats.Get(ctx, f.ws, f.owner, chat.ID, service.ChatGetInput{})
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.RunSummaries) != 2 {
		t.Fatalf("run summaries len = %d, want 2: %+v", len(detail.RunSummaries), detail.RunSummaries)
	}
	s1 := detail.RunSummaries[0]
	if s1.ID != r1ID || s1.Status != "completed" || s1.TriggerKind != "chat" ||
		s1.StartedAt == nil || !s1.StartedAt.Equal(r1Started) ||
		s1.FinishedAt == nil || !s1.FinishedAt.Equal(r1Finished) ||
		s1.DurationMS == nil || *s1.DurationMS != 4500 ||
		s1.TotalTokens != 600 || s1.CostUSD == nil || *s1.CostUSD != 0.02 || s1.ToolCount != 2 {
		t.Fatalf("summary[0] = %+v", s1)
	}
	s2 := detail.RunSummaries[1]
	if s2.ID != r2ID || s2.Status != "running" || s2.TriggerKind != "chat" ||
		s2.StartedAt == nil || !s2.StartedAt.Equal(r2Started) ||
		s2.FinishedAt != nil || s2.DurationMS != nil ||
		s2.TotalTokens != 0 || s2.CostUSD != nil || s2.ToolCount != 1 {
		t.Fatalf("summary[1] = %+v", s2)
	}
}

func TestChatClaimChecksMemberBeforeDelivery(t *testing.T) {
	t.Parallel()
	for _, reason := range []string{"cancelled", "member removed"} {
		t.Run(reason, func(t *testing.T) {
			f := newRunFixture(t)
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			chats, chat := newRunChat(t, f)
			msg, err := chats.SendMessage(ctx, f.ws, f.owner, chat.ID, service.SendChatMessageInput{Body: "hello"})
			if err != nil {
				t.Fatal(err)
			}
			tx, err := f.pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback(ctx)
			if _, err = tx.Exec(ctx, "LOCK TABLE agent_chat_sessions IN ACCESS EXCLUSIVE MODE"); err != nil {
				t.Fatal(err)
			}
			var pid int
			if err = tx.QueryRow(ctx, "select pg_backend_pid()").Scan(&pid); err != nil {
				t.Fatal(err)
			}
			result := f.claimAsync(ctx)
			f.waitRunLock(t, ctx, pid, 1)
			wantStatus := "failed"
			if reason == "cancelled" {
				wantStatus = "cancelled"
				_, err = chats.StopRun(ctx, f.ws, f.owner, chat.ID, msg.Run.ID)
			} else {
				_, err = f.pool.Exec(ctx, "delete from members where workspace_id=$1 and user_id=$2", f.ws, f.owner)
			}
			if err != nil {
				t.Fatal(err)
			}
			if err = tx.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			got := <-result
			if got.err != nil || got.bundle != nil {
				t.Fatalf("delivered withdrawn chat claim: delivered=%t err=%v", got.bundle != nil, got.err)
			}
			row, err := f.q.GetRunInternal(ctx, db.GetRunInternalParams{WorkspaceID: f.ws, ID: msg.Run.ID})
			if err != nil || row.Status != wantStatus {
				t.Fatal(row.Status, err)
			}
			var active int
			if err := f.pool.QueryRow(ctx, "select count(*) from run_tokens where workspace_id=$1 and run_id=$2 and revoked_at is null", f.ws, msg.Run.ID).Scan(&active); err != nil || active != 0 {
				t.Fatal("active tokens after withdrawal", active, err)
			}
		})
	}
}

func TestChatDiscardQueuedMessage(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := t.Context()
	chats, chat := newRunChat(t, f)
	send := func(body string) service.SendChatMessageResult {
		t.Helper()
		sent, err := chats.SendMessage(ctx, f.ws, f.owner, chat.ID, service.SendChatMessageInput{Body: body, BusyAction: "queue"})
		if err != nil {
			t.Fatal(err)
		}
		return sent
	}
	first := send("active")
	f.claimCollaborationRun(t)
	second := send("delete this")
	for _, action := range []string{"edit", "delete"} {
		if _, err := chats.StopRun(ctx, f.ws, f.owner, chat.ID, first.Run.ID, service.StopChatRunOptions{QueuedAction: action}); !errors.Is(err, service.ErrBusyRunStateChanged) {
			t.Fatalf("%s after claim: %v", action, err)
		}
	}
	out, err := chats.StopRun(ctx, f.ws, f.owner, chat.ID, second.Run.ID, service.StopChatRunOptions{QueuedAction: "delete"})
	if err != nil || out.Run.Status != "cancelled" || out.RestoredDraft != nil {
		t.Fatalf("delete = %+v, %v", out, err)
	}
	detail, err := chats.Get(ctx, f.ws, f.owner, chat.ID, service.ChatGetInput{})
	if err != nil || detail.PendingDraftRecovery != nil || len(detail.Messages) != 1 || detail.ActiveRun == nil || detail.ActiveRun.ID != first.Run.ID {
		t.Fatalf("detail after delete = %+v, %v", detail, err)
	}
}
