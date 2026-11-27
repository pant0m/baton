package pi

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"baton/server/pkg/agent"
	"baton/server/pkg/protocol"
)

func parseRecords(t *testing.T, records ...string) *stream {
	t.Helper()
	s := &stream{
		ctx: t.Context(), redactor: agent.NewRedactor("split-secret"),
		session: &session{events: make(chan agent.Event, 16), usage: make(chan protocol.UsageSnapshot, 16)},
	}
	for _, line := range records {
		_, _ = s.Write([]byte(line + "\n"))
	}
	s.finish()
	close(s.session.events)
	close(s.session.usage)
	return s
}

func TestRedactAcrossContentBlocks(t *testing.T) {
	s := parseRecords(t,
		`{"type":"message_start","message":{"role":"assistant"}}`,
		`{"type":"message_update","assistantMessageEvent":{"type":"text_delta","contentIndex":0,"delta":"before split-"}}`,
		`{"type":"message_update","assistantMessageEvent":{"type":"thinking_delta","contentIndex":1,"delta":"secret after"}}`,
		`{"type":"tool_execution_update","toolCallId":"1","toolName":"demo","args":{"key":"split-secret"},"partialResult":{"content":[{"type":"text","text":"split-"}]}}`,
		`{"type":"tool_execution_update","toolCallId":"1","toolName":"demo","partialResult":{"content":[{"type":"text","text":"secret"}]}}`,
		`{"type":"tool_execution_end","toolCallId":"1","result":{`+
			`"content":[{"type":"text","text":"before split-"},{"type":"text","text":"secret after"}],`+
			`"structuredContent":{"content":[{"type":"text","text":"before split-"},{"type":"text","text":"secret after"}]},`+
			`"details":{"nested":[{"content":[{"type":"text","text":"before split-"},{"type":"text","text":"secret after"}],"error":"split-secret"}]}}}`,
		`{"type":"message_end","message":{"role":"assistant","stopReason":"stop","content":[{"type":"text","text":"before split-"},{"type":"thinking","thinking":"secret after"},{"type":"text","text":" before split-"},{"type":"text","text":"secret after"}]}}`,
		`{"type":"agent_settled"}`,
	)
	var deltas, final []string
	want := []string{"before [REDACTED]", " after"}
	content := func(raw json.RawMessage) []string {
		t.Helper()
		var blocks []struct{ Text, Thinking string }
		if err := json.Unmarshal(raw, &blocks); err != nil {
			t.Fatal(err)
		}
		var parts []string
		for _, block := range blocks {
			parts = append(parts, block.Text+block.Thinking)
		}
		return parts
	}
	updates := 0
	toolEnd := false
	for event := range s.session.events {
		var r struct {
			record
			ToolCallID string          `json:"toolCallId"`
			ToolName   string          `json:"toolName"`
			Args       map[string]any  `json:"args"`
			Partial    bool            `json:"partial"`
			RawPartial json.RawMessage `json:"partialResult"`
			Result     struct {
				Content           json.RawMessage `json:"content"`
				StructuredContent struct {
					Content json.RawMessage `json:"content"`
				} `json:"structuredContent"`
				Details struct {
					Nested []struct {
						Content json.RawMessage `json:"content"`
						Error   string          `json:"error"`
					} `json:"nested"`
				} `json:"details"`
			} `json:"result"`
		}
		if err := json.Unmarshal(event.Payload, &r); err != nil {
			t.Fatal(err)
		}
		switch r.Type {
		case "message_update":
			deltas = append(deltas, r.Update.Delta)
		case "message_end":
			final = content(r.Message.Content)
		case "tool_execution_update":
			updates++
			if r.ToolCallID != "1" || r.ToolName != "demo" || !r.Partial || r.RawPartial != nil ||
				(updates == 1 && r.Args["key"] != "[REDACTED]") {
				t.Errorf("unexpected tool progress: %s", event.Payload)
			}
		case "tool_execution_end":
			toolEnd = true
			if len(r.Result.Details.Nested) != 1 || r.Result.Details.Nested[0].Error != "[REDACTED]" {
				t.Fatal("missing or unredacted nested tool details")
			}
			for _, raw := range []json.RawMessage{
				r.Result.Content, r.Result.StructuredContent.Content, r.Result.Details.Nested[0].Content,
			} {
				if !slices.Equal(content(raw), want) {
					t.Error("tool content retained part of a split credential or lost surrounding text")
				}
			}
		}
	}
	if !toolEnd || updates != 2 || !slices.Equal(deltas, want) ||
		!slices.Equal(final, append(slices.Clone(want), " before [REDACTED]", " after")) {
		t.Fatalf("progress updates = %d, deltas = %q, final = %q", updates, deltas, final)
	}
}

func TestStreamCurrentResponseCompletion(t *testing.T) {
	const first = `{"type":"message_end","message":{"role":"assistant","stopReason":"stop","content":[{"type":"text","text":"first"}]}}`
	const latest = `{"type":"message_end","message":{"role":"assistant","stopReason":"stop","content":[{"type":"text","text":"latest"}]}}`
	const settle = `{"type":"agent_settled"}`
	const start = `{"type":"message_start","message":{"role":"assistant"}}`
	const staleAggregate = `{"type":"agent_end","messages":[{"role":"assistant","stopReason":"stop","content":[{"type":"text","text":"stale"}]}]}`
	large := strings.Repeat("x", maxLineBytes)
	for _, test := range []struct {
		name, outcome, text string
		records             []string
	}{
		{"oversized terminals", "failed", "", []string{first, start,
			`{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"` + large + `"}]}}`,
			`{"type":"agent_end","messages":[{"role":"assistant","content":[{"type":"text","text":"` + large + `"}]}]}`}},
		{"turn start", "failed", "", []string{first, `{"type":"turn_start"}`}},
		{"stale aggregate", "failed", "", []string{first, start, staleAggregate}},
		{"message end priority", "completed", "latest", []string{first, start, latest,
			`{"type":"agent_end","messages":[{"role":"assistant","stopReason":"stop"},{"role":"assistant","stopReason":"error","errorMessage":"HTTP 401"}]}`}},
	} {
		t.Run(test.name, func(t *testing.T) {
			s := parseRecords(t, append(test.records, settle)...)
			result := s.result(nil, nil, "")
			if result.Outcome != test.outcome || result.FinalText != test.text ||
				(test.outcome == "failed" && result.FailureKind != agent.FailureTransient) {
				t.Fatalf("unexpected completion: %+v", result)
			}
		})
	}
}

func TestUsageWithOversizedMessageEnd(t *testing.T) {
	const start = `{"type":"message_start","message":{"role":"assistant","provider":"p","model":"m"}}`
	s := parseRecords(t, start,
		`{"type":"message_update","usage":{"input":10,"output":5,"totalTokens":15,"cost":{"total":0.01}}}`,
		`{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"`+strings.Repeat("x", maxLineBytes)+`"}]}}`,
		`{"type":"turn_start"}`, start,
		`{"type":"message_update","usage":{"input":3,"output":1,"totalTokens":4}}`,
		`{"type":"message_end","message":{"role":"assistant","provider":"p","model":"m","usage":{"input":3,"output":2,"totalTokens":5}}}`,
	)
	var totals []int64
	for snapshot := range s.session.usage {
		if snapshot.ObservationSeq != int64(len(totals)+1) || snapshot.CostUSD == nil || *snapshot.CostUSD != 0.01 {
			t.Fatalf("unexpected snapshot: %+v", snapshot)
		}
		totals = append(totals, snapshot.TotalTokens)
	}
	if !slices.Equal(totals, []int64{15, 19, 20}) {
		t.Fatalf("unexpected usage totals: %v", totals)
	}
}
