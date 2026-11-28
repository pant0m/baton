package protocol

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func mustJSON(t *testing.T, value any) string {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestCanonicalPayloadWireShape(t *testing.T) {
	duration := int64(420)
	for _, tc := range []struct {
		name  string
		value any
		want  string
	}{
		{"delta", Delta("Hel"), `{"type":"delta","delta":"Hel"}`},
		{"empty delta keeps field", Delta(""), `{"type":"delta","delta":""}`},
		{"block", Block("done"), `{"type":"block","text":"done"}`},
		{"turn end", TurnEnd([]string{"a"}, nil), `{"type":"turn_end","texts":["a"],"thinkings":[]}`},
		{"turn end extras", TurnEndPayload{Type: TextTurnEnd, Texts: []string{}, Thinkings: []string{"t"},
			Unsupported: []json.RawMessage{json.RawMessage(`{"type":"toolCall"}`)}, Error: "HTTP 500"},
			`{"type":"turn_end","texts":[],"thinkings":["t"],"unsupported":[{"type":"toolCall"}],"error":"HTTP 500"}`},
		{"tool start", ToolEventPayload{CallID: "c", Name: "Bash", Args: RawJSON(map[string]string{"command": "ls"})},
			`{"callId":"c","name":"Bash","args":{"command":"ls"}}`},
		{"tool end", ToolEventPayload{CallID: "c", Result: RawJSON("out"), IsError: true, Truncated: true, DurationMs: &duration},
			`{"callId":"c","result":"out","isError":true,"truncated":true,"durationMs":420}`},
		{"tool null args kept", ToolEventPayload{CallID: "c", Args: RawJSON(json.RawMessage(nil))}, `{"callId":"c","args":null}`},
		{"tool update", ToolEventPayload{CallID: "c", Partial: true}, `{"callId":"c","partial":true}`},
		{"status", StatusPayload{Phase: StatusTurnEnd, Subtype: "success"}, `{"phase":"turn_end","subtype":"success"}`},
		{"status flags", StatusPayload{Phase: StatusSettled, Aborted: true, WillRetry: true, IsError: true},
			`{"phase":"settled","willRetry":true,"aborted":true,"isError":true}`},
		{"error", ErrorEvent("boom"), `{"message":"boom"}`},
	} {
		if got := mustJSON(t, tc.value); got != tc.want {
			t.Errorf("%s = %s, want %s", tc.name, got, tc.want)
		}
	}
}

func TestNormalizeRunEventCanonicalRoundTrip(t *testing.T) {
	for _, tc := range []struct {
		kind    string
		payload any
	}{
		{EventKindMessage, Delta("x")},
		{EventKindThinking, Delta("y")},
		{EventKindMessage, Block("b")},
		{EventKindThinking, Block("t")},
		{EventKindMessage, TurnEnd([]string{"a", "b"}, []string{"c"})},
		{EventKindToolStart, ToolEventPayload{CallID: "1", Name: "n", Args: RawJSON(map[string]int{"a": 1})}},
		{EventKindToolUpdate, ToolEventPayload{CallID: "1", Partial: true}},
		{EventKindToolEnd, ToolEventPayload{CallID: "1", Result: RawJSON("r"), IsError: true}},
		{EventKindStatus, StatusPayload{Phase: StatusTurnEnd, WillRetry: true}},
		{EventKindError, ErrorEvent("e")},
	} {
		raw := json.RawMessage(mustJSON(t, tc.payload))
		got := NormalizeRunEvent(tc.kind, raw)
		if got.Kind != tc.kind {
			t.Fatalf("%s %s normalized to kind %q", tc.kind, raw, got.Kind)
		}
		var encoded any
		switch {
		case got.Text != nil:
			switch got.Text.Type {
			case TextDelta:
				encoded = Delta(got.Text.Delta)
			case TextBlock:
				encoded = Block(got.Text.Text)
			default:
				encoded = TurnEnd(got.Text.Texts, got.Text.Thinkings)
			}
		case got.Tool != nil:
			encoded = *got.Tool
		case got.Status != nil:
			encoded = *got.Status
		case got.Error != nil:
			encoded = *got.Error
		}
		if again := mustJSON(t, encoded); again != string(raw) {
			t.Errorf("%s round trip = %s, want %s", tc.kind, again, raw)
		}
	}
}

func TestNormalizeRunEventLegacyShapes(t *testing.T) {
	text := func(kind, raw string) (string, *TextEvent) {
		t.Helper()
		got := NormalizeRunEvent(kind, json.RawMessage(raw))
		return got.Kind, got.Text
	}
	for _, tc := range []struct {
		kind, raw, wantKind, wantType, wantText string
	}{
		{"message", `{"type":"message_update","assistantMessageEvent":{"type":"text_delta","contentIndex":0,"delta":"hi"}}`, EventKindMessage, TextDelta, "hi"},
		{"thinking", `{"type":"message_update","assistantMessageEvent":{"type":"thinking_delta","delta":"hm"}}`, EventKindThinking, TextDelta, "hm"},
		{"message", `{"type":"text_delta","delta":"bare"}`, EventKindMessage, TextDelta, "bare"},
		{"thinking", `{"type":"thinking_delta","delta":"bare"}`, EventKindThinking, TextDelta, "bare"},
		{"thinking", `{"delta":"private reasoning"}`, EventKindThinking, TextDelta, "private reasoning"},
		{"message", `{"role":"assistant","text":"claude"}`, EventKindMessage, TextBlock, "claude"},
		{"thinking", `{"text":"codex reasoning"}`, EventKindThinking, TextBlock, "codex reasoning"},
		{"text_delta", `{"text":"old kind"}`, EventKindMessage, TextDelta, "old kind"},
		{"message", `{"type":"message_update","assistantMessageEvent":{"type":"message_update","delta":"x"}}`, EventKindOther, "", ""},
		{"message", `{"role":"user","text":"not the assistant"}`, EventKindOther, "", ""},
		{"message", `[1,2]`, EventKindOther, "", ""},
	} {
		kind, got := text(tc.kind, tc.raw)
		if kind != tc.wantKind {
			t.Errorf("%s %s kind = %q, want %q", tc.kind, tc.raw, kind, tc.wantKind)
			continue
		}
		if tc.wantType == "" {
			if got != nil {
				t.Errorf("%s %s decoded text %+v", tc.kind, tc.raw, got)
			}
			continue
		}
		if got == nil || got.Type != tc.wantType || got.Delta+got.Text != tc.wantText {
			t.Errorf("%s %s = %+v, want %s %q", tc.kind, tc.raw, got, tc.wantType, tc.wantText)
		}
	}

	kind, turn := text("message", `{"type":"message_end","message":{"role":"assistant","errorMessage":"HTTP 429",`+
		`"content":[{"type":"text","text":"a"},{"type":"thinking","thinking":"t"},{"type":"toolCall","id":"x"},{"type":"text","text":"b"}]}}`)
	if kind != EventKindMessage || turn == nil || turn.Type != TextTurnEnd || !slices.Equal(turn.Texts, []string{"a", "b"}) ||
		!slices.Equal(turn.Thinkings, []string{"t"}) || len(turn.Unsupported) != 1 || turn.Error != "HTTP 429" {
		t.Fatalf("legacy message_end = %q %+v", kind, turn)
	}
	if kind, turn := text("message_end", `{"message":{"role":"assistant","content":[{"type":"text","text":"kind only"}]}}`); kind != EventKindMessage ||
		turn == nil || !slices.Equal(turn.Texts, []string{"kind only"}) {
		t.Fatalf("legacy message_end kind = %q %+v", kind, turn)
	}
	if kind, turn := text("message", `{"type":"message_end","message":{"role":"toolResult","content":[]}}`); kind != EventKindOther || turn != nil {
		t.Fatalf("non-assistant message_end = %q %+v", kind, turn)
	}
}

func TestNormalizeRunEventLegacyTools(t *testing.T) {
	for _, tc := range []struct {
		kind, raw string
		want      ToolEventPayload
	}{
		{"tool_start", `{"type":"tool_execution_start","toolCallId":"pi","toolName":"read","args":{"p":1}}`,
			ToolEventPayload{CallID: "pi", Name: "read", Args: json.RawMessage(`{"p":1}`)}},
		{"tool_start", `{"id":"tu1","name":"Bash","input":{"command":"ls"}}`,
			ToolEventPayload{CallID: "tu1", Name: "Bash", Args: json.RawMessage(`{"command":"ls"}`)}},
		{"tool_end", `{"tool_use_id":"tu1","is_error":true,"output":"denied"}`,
			ToolEventPayload{CallID: "tu1", IsError: true, Result: json.RawMessage(`"denied"`)}},
		{"tool_end", `{"toolCallId":"pi","isError":false,"result":{"content":[],"details":{"truncation":{"truncated":true}}},"durationMs":12.7}`,
			ToolEventPayload{CallID: "pi", Result: json.RawMessage(`{"content":[],"details":{"truncation":{"truncated":true}}}`), Truncated: true}},
		{"tool_end", `{"toolCallId":"pi","result":{"details":{"truncated":true}}}`,
			ToolEventPayload{CallID: "pi", Result: json.RawMessage(`{"details":{"truncated":true}}`), Truncated: true}},
		{"tool_end", `{"toolCallId":"pi","result":{"truncated":true}}`,
			ToolEventPayload{CallID: "pi", Result: json.RawMessage(`{"truncated":true}`), Truncated: true}},
		{"tool_end", `{"toolCallId":"pi","truncation":{"truncated":true}}`, ToolEventPayload{CallID: "pi", Truncated: true}},
		{"tool_update", `{"type":"tool_execution_update","toolCallId":"pi","partial":true}`, ToolEventPayload{CallID: "pi", Partial: true}},
	} {
		got := NormalizeRunEvent(tc.kind, json.RawMessage(tc.raw))
		if got.Kind != tc.kind || got.Tool == nil {
			t.Fatalf("%s %s = %+v", tc.kind, tc.raw, got)
		}
		tool := *got.Tool
		durationOK := tool.DurationMs == nil || *tool.DurationMs == 12
		tool.DurationMs = nil
		if !durationOK || mustJSON(t, tool) != mustJSON(t, tc.want) {
			t.Errorf("%s %s = %s, want %s", tc.kind, tc.raw, mustJSON(t, tool), mustJSON(t, tc.want))
		}
	}
	if got := NormalizeRunEvent("tool_start", json.RawMessage(`{"name":"anonymous"}`)); got.Kind != EventKindOther || got.Tool != nil {
		t.Fatalf("tool without a call ID = %+v", got)
	}
}

func TestNormalizeRunEventLegacyStatusAndErrors(t *testing.T) {
	for raw, want := range map[string]StatusPayload{
		`{"type":"agent_end","willRetry":true}`:                         {Phase: StatusTurnEnd, WillRetry: true},
		`{"type":"agent_settled","aborted":true}`:                       {Phase: StatusSettled, Aborted: true},
		`{"type":"result","subtype":"error_max_turns","is_error":true}`: {Phase: StatusTurnEnd, Subtype: "error_max_turns", IsError: true},
		`{"type":"turn.completed"}`:                                     {Phase: StatusTurnEnd},
		`{"type":"turn.failed"}`:                                        {Phase: StatusTurnEnd, IsError: true},
		`{"phase":"settled"}`:                                           {Phase: StatusSettled},
	} {
		got := NormalizeRunEvent("status", json.RawMessage(raw))
		if got.Status == nil || *got.Status != want {
			t.Errorf("status %s = %+v, want %+v", raw, got.Status, want)
		}
	}
	for raw, want := range map[string]ErrorPayload{
		`{"message":"boom"}`: {Message: "boom"},
		`{"code":"event_too_large","message":"Agent event payload was omitted"}`: {Message: "Agent event payload was omitted", Code: "event_too_large"},
		`"plain"`:                        {Message: "plain"},
		`{"error":"nested"}`:             {Message: "nested"},
		`{"error":{"message":"object"}}`: {Message: "object"},
	} {
		got := NormalizeRunEvent("error", json.RawMessage(raw))
		if got.Error == nil || *got.Error != want {
			t.Errorf("error %s = %+v, want %+v", raw, got.Error, want)
		}
	}
	if got := NormalizeRunEvent("other", json.RawMessage(`{"type":"x"}`)); got.Kind != EventKindOther || string(got.Raw) != `{"type":"x"}` {
		t.Fatalf("other = %+v", got)
	}
}

func TestReconstructAssistantText(t *testing.T) {
	event := func(kind string, payload any) RunEventItem {
		return RunEventItem{Kind: kind, Payload: json.RawMessage(mustJSON(t, payload))}
	}
	raw := func(kind, payload string) RunEventItem {
		return RunEventItem{Kind: kind, Payload: json.RawMessage(payload)}
	}
	for _, tc := range []struct {
		name     string
		events   []RunEventItem
		want     string
		activity bool
	}{
		{"empty", nil, "", false},
		{"thinking only", []RunEventItem{event("thinking", Delta("hidden")), event("thinking", Block("hidden"))}, "", false},
		{"tool only", []RunEventItem{event("tool_start", ToolEventPayload{CallID: "1"})}, "", true},
		{"malformed legacy tool still counts", []RunEventItem{raw("tool_end", `{}`)}, "", true},
		{"deltas", []RunEventItem{event("message", Delta("Hel")), event("message", Delta("lo"))}, "Hello", true},
		{"blocks", []RunEventItem{event("message", Block("One")), event("message", Block("Two"))}, "One\n\nTwo", true},
		{"turn end replaces deltas", []RunEventItem{event("message", Delta("draf")), event("message", TurnEnd([]string{"final"}, nil))}, "final", true},
		{"turns", []RunEventItem{event("message", TurnEnd([]string{"a", "b"}, nil)), event("message", TurnEnd([]string{"c"}, nil))}, "ab\n\nc", true},
		{"empty turn", []RunEventItem{event("message", Delta("x")), event("message", TurnEnd(nil, []string{"t"}))}, "", false},
		{"new turn after a turn end", []RunEventItem{event("message", TurnEnd([]string{"Done."}, nil)), event("message", Delta("Next"))}, "Done.\n\nNext", true},
		{"continuation keeps its whitespace", []RunEventItem{
			raw("message", `{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"first"}}`),
			raw("message", `{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"first"}]}}`),
			raw("message", `{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":" second"}}`),
		}, "first second", true},
		{"deltas before a block", []RunEventItem{event("message", Delta("streamed")), event("message", Block("block"))}, "streamed\n\nblock", true},
		{"legacy kinds", []RunEventItem{raw("message_end", `{"message":{"role":"assistant","content":[{"type":"text","text":"x"}]}}`), raw("text_delta", `{"text":"y"}`)}, "x\n\ny", true},
	} {
		got, activity := ReconstructAssistantText(tc.events)
		if got != tc.want || activity != tc.activity {
			t.Errorf("%s = %q, %t; want %q, %t", tc.name, got, activity, tc.want, tc.activity)
		}
	}
}

// runEventCases is testdata/runevent_cases.json, the reconstruction fixtures
// the web client tests against the same expectations.
type runEventCases struct {
	Description string `json:"description"`
	Cases       []struct {
		Name   string `json:"name"`
		Events []struct {
			Kind    string          `json:"kind"`
			Payload json.RawMessage `json:"payload"`
		} `json:"events"`
		ReconstructedText string `json:"reconstructedText"`
		HadActivity       bool   `json:"hadActivity"`
	} `json:"cases"`
}

func TestReconstructAssistantTextSharedFixtures(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "runevent_cases.json"))
	if err != nil {
		t.Fatal(err)
	}
	var fixtures runEventCases
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&fixtures); err != nil {
		t.Fatalf("decode runevent_cases.json: %v", err)
	}
	if len(fixtures.Cases) == 0 {
		t.Fatal("runevent_cases.json has no cases")
	}
	names := map[string]bool{}
	for _, tc := range fixtures.Cases {
		if tc.Name == "" || names[tc.Name] {
			t.Fatalf("case name %q is empty or repeated", tc.Name)
		}
		names[tc.Name] = true
		events := make([]RunEventItem, 0, len(tc.Events))
		for i, event := range tc.Events {
			events = append(events, RunEventItem{Seq: int64(i + 1), Kind: event.Kind, Payload: event.Payload})
		}
		text, activity := ReconstructAssistantText(events)
		if text != tc.ReconstructedText || activity != tc.HadActivity {
			t.Errorf("%s: ReconstructAssistantText = %q, %t; want %q, %t", tc.Name, text, activity, tc.ReconstructedText, tc.HadActivity)
		}
	}
}
