package service_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"baton/server/internal/service"
	"baton/server/internal/testutil"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/protocol"
)

// steeredComment sends a comment into a running, steerable issue run and returns the run and input IDs.
func (f runFixture) steeredComment(t *testing.T, comments *service.CommentService, clientOp string) (service.Issue, uuid.UUID, uuid.UUID) {
	t.Helper()
	issue := f.createRunIssue(t, "todo")
	runID := f.seedRun(t, issue.ID)
	f.mustClaim(t, runID)
	f.startSteerable(t, runID)
	sent, err := comments.CreateWithRouting(t.Context(), f.ws, issue.Identifier, f.actor, service.CreateCommentInput{
		Body: mentionRunTarget("agent", f.agent) + " also update the changelog", ClientOpID: clientOp,
		BusyActions: map[uuid.UUID]service.BusyRunAction{f.agent: {Action: "steer", TargetRunID: &runID}},
	})
	if err != nil || len(sent.RunInputs) != 1 || sent.RunInputs[0].Status != "pending" {
		t.Fatalf("steered comment = %+v, %v", sent, err)
	}
	return issue, runID, sent.RunInputs[0].ID
}

func (f runFixture) pendingInputs(t *testing.T, runID uuid.UUID) []protocol.PendingRunInput {
	t.Helper()
	beat, err := f.runs.HeartbeatRun(t.Context(), f.ws, f.owner, runID, protocol.RunHeartbeatRequest{RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation})
	if err != nil {
		t.Fatal(err)
	}
	return beat.PendingInputs
}

func (f runFixture) inputStatus(t *testing.T, runID, inputID uuid.UUID) db.RunInput {
	t.Helper()
	inputs, err := f.q.ListRunInputs(t.Context(), db.ListRunInputsParams{WorkspaceID: f.ws, RunID: runID})
	if err != nil {
		t.Fatal(err)
	}
	for _, input := range inputs {
		if input.ID == inputID {
			return input
		}
	}
	t.Fatalf("input %s is missing from run %s", inputID, runID)
	return db.RunInput{}
}

func (f runFixture) ack(status string) protocol.AckRunInputRequest {
	return protocol.AckRunInputRequest{RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation, Status: status}
}

func inputChanges(publisher *testutil.RecordingPublisher) []service.RunInputChanged {
	var changes []service.RunInputChanged
	for _, event := range publisher.Drain() {
		if change, ok := event.Value.(service.RunInputChanged); ok && event.Type == service.EventRunInputChanged {
			changes = append(changes, change)
		}
	}
	return changes
}

func TestAcknowledgedInputIsNotOfferedAgainAfterReconnect(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	comments := service.NewCommentService(f.pool, f.q, statusClock, service.CommentHooks{})
	issue, runID, inputID := f.steeredComment(t, comments, "acknowledged-input")

	checkReceipt := func(delivered bool) {
		t.Helper()
		rows, _, err := comments.List(ctx, f.ws, issue.Identifier)
		if err != nil || len(rows) != 1 || len(rows[0].Steering) != 1 {
			t.Fatalf("comment steering = %+v, %v", rows, err)
		}
		receipt := rows[0].Steering[0]
		if receipt.AgentID != f.agent || (receipt.DeliveredAt != nil) != delivered {
			t.Fatalf("receipt = %+v, want agent %s with delivered = %t", receipt, f.agent, delivered)
		}
	}
	checkReceipt(false)

	// Until the runtime acknowledges, every heartbeat offers the input, so a daemon that lost
	// its socket still learns about it.
	for range 2 {
		if pending := f.pendingInputs(t, runID); len(pending) != 1 || pending[0].ID != inputID {
			t.Fatalf("pending before acknowledgement = %+v", pending)
		}
	}
	publisher := &testutil.RecordingPublisher{}
	f.runs.SetPublisher(publisher)
	acked, err := f.runs.AckRunInput(ctx, f.ws, f.owner, runID, inputID, f.ack("delivered"))
	if err != nil || acked.Status != "delivered" || acked.FallbackRunID != nil {
		t.Fatalf("ack = %+v, %v", acked, err)
	}
	if pending := f.pendingInputs(t, runID); len(pending) != 0 {
		t.Fatalf("pending after acknowledgement = %+v", pending)
	}
	checkReceipt(true)

	// The same acknowledgement delivered again changes nothing and announces nothing.
	again, err := f.runs.AckRunInput(ctx, f.ws, f.owner, runID, inputID, f.ack("delivered"))
	if err != nil || again != acked {
		t.Fatalf("duplicate ack = %+v, %v", again, err)
	}
	if changes := inputChanges(publisher); len(changes) != 1 || changes[0].Status != "delivered" {
		t.Fatalf("input events = %+v", changes)
	}
	// A late, contradicting report must not turn a delivered input into a second run.
	for _, status := range []string{"failed", "uncertain"} {
		if _, err := f.runs.AckRunInput(ctx, f.ws, f.owner, runID, inputID, f.ack(status)); !errors.Is(err, service.ErrRunInputNotRecoverable) {
			t.Fatalf("%s after delivered = %v", status, err)
		}
	}
	if _, err := f.runs.FallbackFailedInput(ctx, f.ws, runID, inputID); !errors.Is(err, service.ErrRunInputNotRecoverable) {
		t.Fatalf("fallback of a delivered input = %v", err)
	}
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, runID, f.finishRequest("completed", "")); err != nil {
		t.Fatal(err)
	}
	if input := f.inputStatus(t, runID, inputID); input.Status != "delivered" || input.FallbackRunID.Valid {
		t.Fatalf("input after finish = %+v", input)
	}
	if runs := f.listIssueRuns(t, issue.ID); len(runs) != 1 {
		t.Fatalf("issue runs = %d, want only the steered run", len(runs))
	}
}

func TestUnacknowledgedIssueInputFallsBackOnce(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name string
		end  func(t *testing.T, f runFixture, ctx context.Context, runID, inputID uuid.UUID) string
	}{
		{"runtime reported it withdrawn", func(t *testing.T, f runFixture, ctx context.Context, runID, inputID uuid.UUID) string {
			req := f.ack("failed")
			req.FailureReason = "Claude did not take the input up in time; it was withdrawn"
			for range 2 {
				if out, err := f.runs.AckRunInput(ctx, f.ws, f.owner, runID, inputID, req); err != nil || out.Status != "failed" || out.FallbackRunID != nil {
					t.Fatalf("failed ack = %+v, %v", out, err)
				}
			}
			return "failed"
		}},
		{"run ended before any acknowledgement", func(t *testing.T, f runFixture, ctx context.Context, runID, inputID uuid.UUID) string {
			if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, runID, f.finishRequest("completed", "")); err != nil {
				t.Fatal(err)
			}
			// The daemon's acknowledgement arrives after the run it belonged to is over.
			if _, err := f.runs.AckRunInput(ctx, f.ws, f.owner, runID, inputID, f.ack("delivered")); !errors.Is(err, service.ErrRunNotActive) {
				t.Fatalf("late ack = %v", err)
			}
			return "uncertain"
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newRunFixture(t)
			ctx := service.WithMemberActor(t.Context(), f.owner)
			comments := service.NewCommentService(f.pool, f.q, statusClock, service.CommentHooks{})
			issue, runID, inputID := f.steeredComment(t, comments, "unacknowledged-input")

			want := tt.end(t, f, ctx, runID, inputID)
			if input := f.inputStatus(t, runID, inputID); input.Status != want || input.FallbackRunID.Valid {
				t.Fatalf("input = %+v, want %s without a fallback", input, want)
			}
			if runs := f.listIssueRuns(t, issue.ID); len(runs) != 1 {
				t.Fatalf("issue runs before fallback = %d", len(runs))
			}

			first, err := f.runs.FallbackFailedInput(ctx, f.ws, runID, inputID)
			if err != nil || first.Input.Status != "fallback_queued" || first.Run.Status != "queued" {
				t.Fatalf("fallback = %+v, %v", first, err)
			}
			second, err := f.runs.FallbackFailedInput(ctx, f.ws, runID, inputID)
			if err != nil || second.Run.ID != first.Run.ID {
				t.Fatalf("repeated fallback = %+v, %v", second, err)
			}
			if runs := f.listIssueRuns(t, issue.ID); len(runs) != 2 {
				t.Fatalf("issue runs after fallback = %d, want the steered run and one follow-up", len(runs))
			}
			next, err := f.runs.ListInputs(ctx, f.ws, first.Run.ID)
			if err != nil || len(next) != 1 || next[0].Kind != "followup_comment" || next[0].Status != "pending" {
				t.Fatalf("follow-up inputs = %+v, %v", next, err)
			}
		})
	}
}

func chatRunCount(t *testing.T, f runFixture, chat uuid.UUID) int {
	t.Helper()
	var count int
	if err := f.pool.QueryRow(t.Context(), "SELECT count(*) FROM runs WHERE workspace_id=$1 AND chat_id=$2", f.ws, chat).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

func TestUnacknowledgedChatInputFallsBackExactlyOnce(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	chats, chat := newRunChat(t, f)
	first, err := chats.SendMessage(ctx, f.ws, f.owner, chat.ID, service.SendChatMessageInput{Body: "Initial"})
	if err != nil {
		t.Fatal(err)
	}
	f.mustClaim(t, first.Run.ID)
	f.startSteerable(t, first.Run.ID)
	steered, err := chats.SendMessage(ctx, f.ws, f.owner, chat.ID, service.SendChatMessageInput{Body: "Also check the logs", BusyAction: "steer"})
	if err != nil || steered.RunInput == nil {
		t.Fatalf("steer = %+v, %v", steered, err)
	}
	inputID := steered.RunInput.ID

	// The daemon reconnects without having acknowledged: the input is still offered, once.
	if pending := f.pendingInputs(t, first.Run.ID); len(pending) != 1 || pending[0].ID != inputID {
		t.Fatalf("pending = %+v", pending)
	}

	// Its report then races with its own retry. Both hold the same answer; one follow-up results.
	tx, pid := f.lockRunTestRow(t, ctx, "SELECT pg_backend_pid() FROM runs WHERE workspace_id=$1 AND id=$2 FOR UPDATE", first.Run.ID)
	type ackResult struct {
		out protocol.AckRunInputResponse
		err error
	}
	results := make(chan ackResult, 2)
	for range 2 {
		go func() {
			out, err := f.runs.AckRunInput(ctx, f.ws, f.owner, first.Run.ID, inputID, f.ack("failed"))
			results <- ackResult{out, err}
		}()
	}
	f.waitRunLock(t, ctx, pid, 2)
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	a, b := <-results, <-results
	if a.err != nil || b.err != nil || a.out.Status != "fallback_queued" || a.out.FallbackRunID == nil || a.out != b.out && *a.out.FallbackRunID != *b.out.FallbackRunID {
		t.Fatalf("racing acks = %+v / %+v", a, b)
	}
	fallback := *a.out.FallbackRunID

	if pending := f.pendingInputs(t, first.Run.ID); len(pending) != 0 {
		t.Fatalf("pending after fallback = %+v", pending)
	}
	for _, status := range []string{"delivered", "uncertain"} {
		if _, err := f.runs.AckRunInput(ctx, f.ws, f.owner, first.Run.ID, inputID, f.ack(status)); !errors.Is(err, service.ErrRunInputNotRecoverable) {
			t.Fatalf("%s after fallback = %v", status, err)
		}
	}
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, first.Run.ID, f.finishRequest("completed", "")); err != nil {
		t.Fatal(err)
	}
	if got := chatRunCount(t, f, chat.ID); got != 2 {
		t.Fatalf("chat runs = %d, want the original turn and one follow-up", got)
	}
	next := f.mustClaim(t, fallback)
	if next.Chat == nil || next.Chat.TriggerBody != "Also check the logs" {
		t.Fatalf("follow-up bundle = %+v", next.Chat)
	}
	if input := f.inputStatus(t, first.Run.ID, inputID); input.Status != "fallback_queued" || input.FallbackRunID.Bytes != fallback {
		t.Fatalf("input = %+v", input)
	}
}

func TestBusyRecipientTellsEngineLimitFromNotReady(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := t.Context()
	comments := service.NewCommentService(f.pool, f.q, statusClock, service.CommentHooks{})
	issue := f.createRunIssue(t, "todo")
	runID := f.seedRun(t, issue.ID)
	f.mustClaim(t, runID)
	if _, err := f.runs.StartRun(ctx, f.ws, f.owner, runID, protocol.StartRunRequest{RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation}); err != nil {
		t.Fatal(err)
	}
	busy := func(op string) service.BusyRecipient {
		t.Helper()
		_, err := comments.CreateWithRouting(ctx, f.ws, issue.Identifier, f.actor, service.CreateCommentInput{
			Body: mentionRunTarget("agent", f.agent) + " ping", ClientOpID: op,
		})
		var conflict *service.BusyRunError
		if !errors.As(err, &conflict) || !errors.Is(err, service.ErrBusyRunsRequireAction) || len(conflict.BusyRecipients) != 1 {
			t.Fatalf("comment while busy = %v", err)
		}
		return conflict.BusyRecipients[0]
	}
	setMidRunInput := func(enabled bool) {
		t.Helper()
		caps := `{"local_worktree":true}`
		if enabled {
			caps = `{"local_worktree":true,"mid_run_input":true}`
		}
		if _, err := f.pool.Exec(ctx, "UPDATE runtimes SET capabilities=$3::jsonb WHERE workspace_id=$1 AND id=$2", f.ws, f.claim.RuntimeID, caps); err != nil {
			t.Fatal(err)
		}
	}

	setMidRunInput(false)
	if rec := busy("engine-cannot"); rec.Steerable || rec.EngineSteerable {
		t.Fatalf("single-shot engine = %+v", rec)
	}
	setMidRunInput(true)
	if rec := busy("not-ready-yet"); rec.Steerable || !rec.EngineSteerable {
		t.Fatalf("capable engine before its session is ready = %+v", rec)
	}
	req := protocol.StartRunRequest{RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation, Steerable: true}
	if _, err := f.runs.StartRun(ctx, f.ws, f.owner, runID, req); err != nil {
		t.Fatal(err)
	}
	if rec := busy("ready"); !rec.Steerable || !rec.EngineSteerable {
		t.Fatalf("ready session = %+v", rec)
	}
	// A run that is already taking input proves the engine can, whatever an older daemon registered.
	setMidRunInput(false)
	if rec := busy("older-daemon"); !rec.Steerable || !rec.EngineSteerable {
		t.Fatalf("ready session on a runtime without the capability = %+v", rec)
	}

	chats, chat := newRunChat(t, f)
	sent, err := chats.SendMessage(ctx, f.ws, f.owner, chat.ID, service.SendChatMessageInput{Body: "Initial"})
	if err != nil {
		t.Fatal(err)
	}
	f.mustClaim(t, sent.Run.ID)
	_, err = chats.SendMessage(ctx, f.ws, f.owner, chat.ID, service.SendChatMessageInput{Body: "Second"})
	var conflict *service.BusyRunError
	if !errors.As(err, &conflict) || len(conflict.BusyRecipients) != 1 || conflict.BusyRecipients[0].EngineSteerable {
		t.Fatalf("chat on a single-shot engine = %v", err)
	}
	setMidRunInput(true)
	_, err = chats.SendMessage(ctx, f.ws, f.owner, chat.ID, service.SendChatMessageInput{Body: "Third"})
	if !errors.As(err, &conflict) || len(conflict.BusyRecipients) != 1 || !conflict.BusyRecipients[0].EngineSteerable {
		t.Fatalf("chat on a capable engine = %v", err)
	}
}
