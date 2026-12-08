package migrations_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"baton/server/internal/migrations"
	"baton/server/internal/testutil"
	"baton/server/pkg/protocol"
)

// runEventRewrites are stored events of every dialect earlier daemons wrote,
// with the canonical event migration 037 rewrites each into. An empty want
// payload means the row keeps its payload: no rule reads it, so it becomes
// kind "other" unless it is a tool, status, or error row.
var runEventRewrites = []struct {
	name, kind, payload, wantKind, wantPayload string
}{
	// Pi streaming updates and turn ends.
	{"pi text delta", "message", `{"type":"message_update","assistantMessageEvent":{"type":"text_delta","contentIndex":0,"delta":"hi"}}`, "message", `{"type":"delta","delta":"hi"}`},
	{"pi thinking delta", "thinking", `{"type":"message_update","assistantMessageEvent":{"type":"thinking_delta","delta":"hm"}}`, "thinking", `{"type":"delta","delta":"hm"}`},
	{"pi thinking delta on a message row", "message", `{"type":"message_update","assistantMessageEvent":{"type":"thinking_delta","delta":"hm"}}`, "thinking", `{"type":"delta","delta":"hm"}`},
	{"pi delta without text", "message", `{"type":"message_update","assistantMessageEvent":{"type":"text_delta"}}`, "message", `{"type":"delta","delta":""}`},
	{"pi text start", "message", `{"type":"message_update","assistantMessageEvent":{"type":"text_start","contentIndex":0}}`, "other", ""},
	{"pi update without event", "message", `{"type":"message_update","usage":{"input":1}}`, "other", ""},
	{"pi mistyped delta", "message", `{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":7}}`, "other", ""},
	{"pi assistant message end", "message", `{"type":"message_end","message":{"role":"assistant","errorMessage":"HTTP 429","content":[{"type":"text","text":"a"},{"type":"thinking","thinking":"t"},{"type":"toolCall","id":"x"},{"type":"text","text":"b"}]}}`,
		"message", `{"type":"turn_end","texts":["a","b"],"thinkings":["t"],"unsupported":[{"type":"toolCall","id":"x"}],"error":"HTTP 429"}`},
	{"message_end kind", "message_end", `{"message":{"role":"assistant","content":[{"type":"text","text":"kind only"}]}}`, "message", `{"type":"turn_end","texts":["kind only"],"thinkings":[]}`},
	{"message end without content", "message_end", `{"message":{"role":"assistant","stopReason":"stop"}}`, "message", `{"type":"turn_end","texts":[],"thinkings":[]}`},
	{"message end with odd blocks", "message", `{"type":"message_end","message":{"role":"assistant","content":[{"type":"text"},{"type":"text","text":null},null,"raw",{"type":"thinking","thinking":"ok"}]}}`,
		"message", `{"type":"turn_end","texts":[],"thinkings":["ok"],"unsupported":[{"type":"text"},{"type":"text","text":null},null,"raw"]}`},
	{"tool result message end", "message", `{"type":"message_end","message":{"role":"toolResult","content":[{"type":"text","text":"tool output"}]}}`, "other", ""},
	{"user message end", "message_end", `{"message":{"role":"user","content":[{"type":"text","text":"Please fix the bug."}]}}`, "other", ""},
	{"malformed message end", "message", `{"type":"message_end","message":{"role":"assistant","content":"oops"}}`, "other", ""},
	{"message end without message", "message_end", `{"type":"message_end"}`, "other", ""},

	// Typed and untyped deltas and blocks (Grok, Claude, Codex, early daemons).
	{"typed text delta", "message", `{"type":"text_delta","delta":"bare"}`, "message", `{"type":"delta","delta":"bare"}`},
	{"typed thinking delta", "thinking", `{"type":"thinking_delta","delta":"bare"}`, "thinking", `{"type":"delta","delta":"bare"}`},
	{"typed thinking delta on a message row", "message", `{"type":"thinking_delta","delta":"x"}`, "thinking", `{"type":"delta","delta":"x"}`},
	{"typed delta without text", "message", `{"type":"text_delta"}`, "other", ""},
	{"text_delta kind with text", "text_delta", `{"text":"old kind"}`, "message", `{"type":"delta","delta":"old kind"}`},
	{"text_delta kind with delta", "text_delta", `{"delta":"d"}`, "message", `{"type":"delta","delta":"d"}`},
	{"text_delta kind mistyped", "text_delta", `{"text":5}`, "other", ""},
	{"untyped thinking delta", "thinking", `{"delta":"private reasoning"}`, "thinking", `{"type":"delta","delta":"private reasoning"}`},
	{"claude block", "message", `{"role":"assistant","text":"claude"}`, "message", `{"type":"block","text":"claude"}`},
	{"codex reasoning block", "thinking", `{"text":"codex reasoning"}`, "thinking", `{"type":"block","text":"codex reasoning"}`},
	{"user block", "message", `{"role":"user","text":"not the assistant"}`, "other", ""},
	{"array payload", "message", `[1,2]`, "other", ""},
	{"mistyped canonical delta", "message", `{"type":"delta","delta":7}`, "other", ""},
	{"mistyped role", "message", `{"role":1,"text":"x"}`, "other", ""},

	// Tool events keyed the way each engine named the call.
	{"pi tool start", "tool_start", `{"type":"tool_execution_start","toolCallId":"pi","toolName":"read","args":{"p":1}}`, "tool_start", `{"callId":"pi","name":"read","args":{"p":1}}`},
	{"claude tool start", "tool_start", `{"id":"tu1","name":"Bash","input":{"command":"ls"}}`, "tool_start", `{"callId":"tu1","name":"Bash","args":{"command":"ls"}}`},
	{"claude tool end", "tool_end", `{"tool_use_id":"tu1","is_error":true,"output":"denied"}`, "tool_end", `{"callId":"tu1","result":"denied","isError":true}`},
	{"pi tool end truncation", "tool_end", `{"toolCallId":"pi","isError":false,"result":{"content":[],"details":{"truncation":{"truncated":true}}},"durationMs":12.7}`,
		"tool_end", `{"callId":"pi","result":{"content":[],"details":{"truncation":{"truncated":true}}},"truncated":true,"durationMs":12}`},
	{"details truncated", "tool_end", `{"toolCallId":"pi","result":{"details":{"truncated":true}}}`, "tool_end", `{"callId":"pi","result":{"details":{"truncated":true}},"truncated":true}`},
	{"result truncated", "tool_end", `{"toolCallId":"pi","result":{"truncated":true}}`, "tool_end", `{"callId":"pi","result":{"truncated":true},"truncated":true}`},
	{"payload truncation", "tool_end", `{"toolCallId":"pi","truncation":{"truncated":true}}`, "tool_end", `{"callId":"pi","truncated":true}`},
	{"pi tool update", "tool_update", `{"type":"tool_execution_update","toolCallId":"pi","partial":true}`, "tool_update", `{"callId":"pi","partial":true}`},
	{"null args and negative duration", "tool_end", `{"callId":"c","args":null,"durationMs":-1}`, "tool_end", `{"callId":"c","args":null}`},
	{"tool without a call ID", "tool_start", `{"name":"anonymous"}`, "tool_start", ""},
	{"mistyped tool flag", "tool_end", `{"callId":"c","isError":"yes"}`, "tool_end", ""},

	// Typed status records.
	{"pi agent end", "status", `{"type":"agent_end","willRetry":true}`, "status", `{"phase":"turn_end","willRetry":true}`},
	{"pi agent settled", "status", `{"type":"agent_settled","aborted":true}`, "status", `{"phase":"settled","aborted":true}`},
	{"claude result", "status", `{"type":"result","subtype":"error_max_turns","is_error":true}`, "status", `{"phase":"turn_end","subtype":"error_max_turns","isError":true}`},
	{"codex turn completed", "status", `{"type":"turn.completed"}`, "status", `{"phase":"turn_end"}`},
	{"codex turn failed", "status", `{"type":"turn.failed"}`, "status", `{"phase":"turn_end","isError":true}`},
	{"other status type", "status", `{"type":"compaction_start"}`, "status", `{"phase":"compaction_start"}`},
	{"untyped status", "status", `{"subtype":"x"}`, "status", ""},

	// Error strings and nested errors.
	{"bare error", "error", `"plain"`, "error", `{"message":"plain"}`},
	{"nested error string", "error", `{"error":"nested"}`, "error", `{"message":"nested"}`},
	{"nested error object", "error", `{"error":{"message":"object"},"code":"c"}`, "error", `{"message":"object","code":"c"}`},
	{"empty error", "error", `{"message":""}`, "error", ""},
	{"empty bare error", "error", `""`, "error", ""},

	// Kinds outside the contract.
	{"retired kind", "assistant_text", `{"text":"x"}`, "other", ""},
	{"other", "other", `{"type":"x"}`, "other", ""},

	// Canonical rows stay as they are, except a turn end stored as thinking.
	{"canonical delta", "message", `{"type":"delta","delta":"x"}`, "message", `{"type":"delta","delta":"x"}`},
	{"canonical thinking block", "thinking", `{"type":"block","text":"t"}`, "thinking", `{"type":"block","text":"t"}`},
	{"canonical turn end", "message", `{"type":"turn_end","texts":["a"],"thinkings":[],"unsupported":[{"type":"toolCall"}],"error":"HTTP 500"}`,
		"message", `{"type":"turn_end","texts":["a"],"thinkings":[],"unsupported":[{"type":"toolCall"}],"error":"HTTP 500"}`},
	{"thinking turn end", "thinking", `{"type":"turn_end","texts":["a"],"thinkings":["t"]}`, "message", `{"type":"turn_end","texts":["a"],"thinkings":["t"]}`},
	{"canonical tool end", "tool_end", `{"callId":"c","name":"Bash","result":"out","isError":true,"truncated":true,"durationMs":420}`,
		"tool_end", `{"callId":"c","name":"Bash","result":"out","isError":true,"truncated":true,"durationMs":420}`},
	{"canonical status", "status", `{"phase":"settled","willRetry":true,"aborted":true,"isError":true}`, "status", `{"phase":"settled","willRetry":true,"aborted":true,"isError":true}`},
	{"canonical error", "error", `{"code":"event_too_large","message":"Agent event payload was omitted"}`, "error", `{"message":"Agent event payload was omitted","code":"event_too_large"}`},
}

// runEventReplies are legacy event logs of whole runs with the reply text a
// client reconstructs from their rewritten events.
var runEventReplies = []struct {
	name     string
	events   [][2]string
	text     string
	activity bool
}{
	{"pi deltas and assistant message end", [][2]string{
		{"message", `{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"first"}}`},
		{"message", `{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"first"}]}}`},
		{"message", `{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":" second"}}`},
	}, "first second", true},
	{"pi non-assistant message ends", [][2]string{
		{"message_end", `{"message":{"role":"user","content":[{"type":"text","text":"Please fix the bug."}]}}`},
		{"message", `{"type":"message_end","message":{"role":"toolResult","content":[{"type":"text","text":"tool output"}]}}`},
		{"message_end", `{"message":{"role":"assistant","content":[{"type":"thinking","thinking":"hmm"},{"type":"text","text":"Fixed."}]}}`},
	}, "Fixed.", true},
	{"pi user message only", [][2]string{
		{"message_end", `{"message":{"role":"user","content":[{"type":"text","text":"Hello?"}]}}`},
	}, "", false},
	{"retired kinds", [][2]string{
		{"message_end", `{"message":{"role":"assistant","content":[{"type":"text","text":"x"}]}}`},
		{"text_delta", `{"text":"y"}`},
	}, "x\n\ny", true},
	{"claude blocks", [][2]string{
		{"message", `{"role":"assistant","text":"First"}`},
		{"tool_start", `{"id":"tu1","name":"Bash","input":{}}`},
		{"tool_end", `{"tool_use_id":"tu1","output":"ok"}`},
		{"message", `{"role":"assistant","text":"Second"}`},
		{"status", `{"type":"result","subtype":"success"}`},
	}, "First\n\nSecond", true},
	{"codex blocks", [][2]string{
		{"thinking", `{"text":"reasoning"}`},
		{"tool_start", `{"id":"c1","name":"command_execution","input":{"command":"ls"}}`},
		{"message", `{"text":"Only a README so far."}`},
		{"status", `{"type":"turn.completed"}`},
	}, "Only a README so far.", true},
	{"grok deltas", [][2]string{
		{"thinking", `{"type":"thinking_delta","delta":"hmm"}`},
		{"message", `{"type":"text_delta","delta":"Hel"}`},
		{"message", `{"delta":"lo"}`},
	}, "Hello", true},
	{"thinking only", [][2]string{
		{"thinking", `{"delta":"private"}`},
		{"message", `{"type":"message_update","assistantMessageEvent":{"type":"thinking_delta","delta":"plan"}}`},
	}, "", false},
	{"malformed tool calls still count", [][2]string{
		{"tool_start", `{"name":"no call ID"}`},
	}, "", true},
}

var canonicalRunEventKinds = []string{"message", "thinking", "tool_start", "tool_update", "tool_end", "status", "error", "other"}

type storedRunEvent struct {
	seq     int64
	kind    string
	payload json.RawMessage
}

func insertRunEvent(ctx context.Context, pool *pgxpool.Pool, runID uuid.UUID, seq int64, kind, payload string) error {
	_, err := pool.Exec(ctx, `INSERT INTO run_events (workspace_id, run_id, seq, kind, payload, created_at)
		VALUES ($1, $2, $3, $4, $5::jsonb, $6)`, uuid.Nil, runID, seq, kind, payload, time.Unix(0, 0).UTC())
	return err
}

func storedRunEvents(t *testing.T, pool *pgxpool.Pool, runID uuid.UUID) []storedRunEvent {
	t.Helper()
	rows, err := pool.Query(t.Context(), `SELECT seq, kind, payload::text FROM run_events WHERE run_id = $1 ORDER BY seq`, runID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var events []storedRunEvent
	for rows.Next() {
		var event storedRunEvent
		var payload string
		if err := rows.Scan(&event.seq, &event.kind, &payload); err != nil {
			t.Fatal(err)
		}
		event.payload = json.RawMessage(payload)
		events = append(events, event)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return events
}

func sameJSON(t *testing.T, got json.RawMessage, want string) bool {
	t.Helper()
	var a, b any
	if err := json.Unmarshal(got, &a); err != nil {
		t.Fatalf("stored payload %s: %v", got, err)
	}
	if err := json.Unmarshal([]byte(want), &b); err != nil {
		t.Fatalf("want payload %s: %v", want, err)
	}
	return reflect.DeepEqual(a, b)
}

func TestMigration037NormalizesRunEvents(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	pool := testutil.NewEmptyDB(t)
	if _, err := migrations.Up(ctx, pool, migrationsThrough(t, 36)); err != nil {
		t.Fatalf("migrate to 036: %v", err)
	}
	rewrites := uuid.New()
	for i, c := range runEventRewrites {
		if err := insertRunEvent(ctx, pool, rewrites, int64(i+1), c.kind, c.payload); err != nil {
			t.Fatalf("insert %s: %v", c.name, err)
		}
	}
	replies := make([]uuid.UUID, len(runEventReplies))
	for i, reply := range runEventReplies {
		replies[i] = uuid.New()
		for j, event := range reply.events {
			if err := insertRunEvent(ctx, pool, replies[i], int64(j+1), event[0], event[1]); err != nil {
				t.Fatalf("insert %s event %d: %v", reply.name, j+1, err)
			}
		}
	}

	through037 := migrationsThrough(t, 37)
	if applied, err := migrations.Up(ctx, pool, through037); err != nil || !slices.Equal(applied, []string{"037_normalize_run_events"}) {
		t.Fatalf("migrate to 037 = %v, %v", applied, err)
	}

	stored := storedRunEvents(t, pool, rewrites)
	if len(stored) != len(runEventRewrites) {
		t.Fatalf("stored %d rewritten events, want %d", len(stored), len(runEventRewrites))
	}
	for i, c := range runEventRewrites {
		event := stored[i]
		wantPayload := c.wantPayload
		if wantPayload == "" {
			wantPayload = c.payload
		}
		if event.kind != c.wantKind || !sameJSON(t, event.payload, wantPayload) {
			t.Errorf("%s: %s %s rewrote to %s %s, want %s %s", c.name, c.kind, c.payload, event.kind, event.payload, c.wantKind, wantPayload)
			continue
		}
		// Every rewritten row decodes under the canonical-only decoder.
		if normalized := protocol.NormalizeRunEvent(event.kind, event.payload); c.wantPayload != "" && normalized.Kind != event.kind {
			t.Errorf("%s: canonical decoder read %s %s as %s", c.name, event.kind, event.payload, normalized.Kind)
		}
	}

	for i, reply := range runEventReplies {
		events := storedRunEvents(t, pool, replies[i])
		items := make([]protocol.RunEventItem, 0, len(events))
		for _, event := range events {
			if !slices.Contains(canonicalRunEventKinds, event.kind) {
				t.Errorf("%s: seq %d kept kind %q", reply.name, event.seq, event.kind)
			}
			items = append(items, protocol.RunEventItem{Seq: event.seq, Kind: event.kind, Payload: event.payload})
		}
		if text, activity := protocol.ReconstructAssistantText(items); text != reply.text || activity != reply.activity {
			t.Errorf("%s: ReconstructAssistantText = %q, %t; want %q, %t", reply.name, text, activity, reply.text, reply.activity)
		}
	}

	var outside int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM run_events WHERE NOT (kind = ANY($1))`, canonicalRunEventKinds).Scan(&outside); err != nil || outside != 0 {
		t.Fatalf("rows outside the canonical kinds = %d, %v", outside, err)
	}

	// The constraint rejects the retired kinds.
	checked := uuid.New()
	var pgErr *pgconn.PgError
	for _, kind := range []string{"message_end", "text_delta", "assistant_text"} {
		err := insertRunEvent(ctx, pool, checked, 1, kind, `{}`)
		if !errors.As(err, &pgErr) || pgErr.Code != "23514" || pgErr.ConstraintName != "run_events_kind_check" {
			t.Fatalf("insert kind %s = %v, want a run_events_kind_check violation", kind, err)
		}
	}
	for i, kind := range canonicalRunEventKinds {
		if err := insertRunEvent(ctx, pool, checked, int64(i+1), kind, `{}`); err != nil {
			t.Fatalf("insert kind %s: %v", kind, err)
		}
	}

	// Down drops only the constraint; Up rewrites anything written meanwhile
	// and leaves canonical rows untouched.
	if reverted, err := migrations.Down(ctx, pool, through037, 1); err != nil || !slices.Equal(reverted, []string{"037_normalize_run_events"}) {
		t.Fatalf("Down(1) = %v, %v", reverted, err)
	}
	late := uuid.New()
	if err := insertRunEvent(ctx, pool, late, 1, "message_end", `{"message":{"role":"assistant","content":[{"type":"text","text":"late"}]}}`); err != nil {
		t.Fatalf("insert message_end after Down: %v", err)
	}
	before := storedRunEvents(t, pool, rewrites)
	if applied, err := migrations.Up(ctx, pool, through037); err != nil || !slices.Equal(applied, []string{"037_normalize_run_events"}) {
		t.Fatalf("re-apply 037 = %v, %v", applied, err)
	}
	if got := storedRunEvents(t, pool, late); len(got) != 1 || got[0].kind != "message" || !sameJSON(t, got[0].payload, `{"type":"turn_end","texts":["late"],"thinkings":[]}`) {
		t.Fatalf("late message_end after re-applying 037 = %+v", got)
	}
	after := storedRunEvents(t, pool, rewrites)
	for i := range before {
		if before[i].kind != after[i].kind || !sameJSON(t, after[i].payload, string(before[i].payload)) {
			t.Errorf("re-applying 037 changed %s %s to %s %s", before[i].kind, before[i].payload, after[i].kind, after[i].payload)
		}
	}
	if err := insertRunEvent(ctx, pool, late, 2, "message_end", `{}`); !errors.As(err, &pgErr) || pgErr.Code != "23514" {
		t.Fatalf("insert message_end after re-applying 037 = %v, want a check violation", err)
	}
}
