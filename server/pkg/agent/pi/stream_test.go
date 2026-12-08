package pi

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"baton/server/pkg/agent"
	"baton/server/pkg/agent/internal/cliproc"
	"baton/server/pkg/protocol"
)

type parsed struct {
	cliproc.Recording
	recorder *cliproc.Recorder
}

func (p parsed) result() agent.Result { return p.recorder.Result("Pi", nil, "") }

func parseRecords(t *testing.T, records ...string) parsed {
	t.Helper()
	recorder := cliproc.NewRecorder(t.Context(), agent.NewRedactor("split-secret"), &stream{}, 64)
	for _, line := range records {
		_, _ = recorder.Write([]byte(line + "\n"))
	}
	return parsed{Recording: recorder.Close(), recorder: recorder}
}

func TestRedactAcrossContentBlocks(t *testing.T) {
	t.Parallel()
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
	var deltas []string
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
	var texts, thinkings []string
	for _, event := range s.Events {
		normalized := protocol.NormalizeRunEvent(event.Kind, event.Payload)
		switch {
		case normalized.Text != nil && normalized.Text.Type == protocol.TextDelta:
			deltas = append(deltas, normalized.Text.Delta)
		case normalized.Text != nil && normalized.Text.Type == protocol.TextTurnEnd:
			texts, thinkings = normalized.Text.Texts, normalized.Text.Thinkings
		case event.Kind == protocol.EventKindToolUpdate:
			updates++
			var args map[string]any
			_ = json.Unmarshal(normalized.Tool.Args, &args)
			if normalized.Tool.CallID != "1" || normalized.Tool.Name != "demo" || !normalized.Tool.Partial ||
				normalized.Tool.Result != nil || strings.Contains(string(event.Payload), "partialResult") ||
				(updates == 1 && args["key"] != "[REDACTED]") {
				t.Errorf("unexpected tool progress: %s", event.Payload)
			}
		case event.Kind == protocol.EventKindToolEnd:
			toolEnd = true
			var result struct {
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
			}
			if err := json.Unmarshal(normalized.Tool.Result, &result); err != nil {
				t.Fatal(err)
			}
			if len(result.Details.Nested) != 1 || result.Details.Nested[0].Error != "[REDACTED]" {
				t.Fatal("missing or unredacted nested tool details")
			}
			for _, raw := range []json.RawMessage{
				result.Content, result.StructuredContent.Content, result.Details.Nested[0].Content,
			} {
				if !slices.Equal(content(raw), want) {
					t.Error("tool content retained part of a split credential or lost surrounding text")
				}
			}
		}
	}
	if !toolEnd || updates != 2 || !slices.Equal(deltas, want) ||
		!slices.Equal(texts, []string{"before [REDACTED]", " before [REDACTED]", " after"}) ||
		!slices.Equal(thinkings, []string{" after"}) {
		t.Fatalf("progress updates = %d, deltas = %q, texts = %q, thinkings = %q", updates, deltas, texts, thinkings)
	}
}

func TestStreamCurrentResponseCompletion(t *testing.T) {
	t.Parallel()
	const first = `{"type":"message_end","message":{"role":"assistant","stopReason":"stop","content":[{"type":"text","text":"first"}]}}`
	const latest = `{"type":"message_end","message":{"role":"assistant","stopReason":"stop","content":[{"type":"text","text":"latest"}]}}`
	const settle = `{"type":"agent_settled"}`
	const start = `{"type":"message_start","message":{"role":"assistant"}}`
	const staleAggregate = `{"type":"agent_end","messages":[{"role":"assistant","stopReason":"stop","content":[{"type":"text","text":"stale"}]}]}`
	large := strings.Repeat("x", cliproc.MaxLineBytes)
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
			result := s.result()
			if result.Outcome != test.outcome || result.FinalText != test.text ||
				(test.outcome == "failed" && result.FailureKind != agent.FailureTransient) {
				t.Fatalf("unexpected completion: %+v", result)
			}
		})
	}
}

func TestUsageWithOversizedMessageEnd(t *testing.T) {
	t.Parallel()
	const start = `{"type":"message_start","message":{"role":"assistant","provider":"p","model":"m"}}`
	s := parseRecords(t, start,
		`{"type":"message_update","usage":{"input":10,"output":5,"totalTokens":15,"cost":{"total":0.01}}}`,
		`{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"`+strings.Repeat("x", cliproc.MaxLineBytes)+`"}]}}`,
		`{"type":"turn_start"}`, start,
		`{"type":"message_update","usage":{"input":3,"output":1,"totalTokens":4}}`,
		`{"type":"message_end","message":{"role":"assistant","provider":"p","model":"m","usage":{"input":3,"output":2,"totalTokens":5}}}`,
	)
	var totals []int64
	for _, snapshot := range s.Usage {
		if snapshot.ObservationSeq != int64(len(totals)+1) || snapshot.CostUSD == nil || *snapshot.CostUSD != 0.01 {
			t.Fatalf("unexpected snapshot: %+v", snapshot)
		}
		totals = append(totals, snapshot.TotalTokens)
	}
	if !slices.Equal(totals, []int64{15, 19, 20}) {
		t.Fatalf("unexpected usage totals: %v", totals)
	}
}

func TestToolEndReportsTruncation(t *testing.T) {
	t.Parallel()
	for _, result := range []string{
		`{"truncated":true}`, `{"details":{"truncated":true}}`, `{"details":{"truncation":{"truncated":true,"split-secret":1}}}`,
	} {
		s := parseRecords(t, `{"type":"tool_execution_end","toolCallId":"1","toolName":"read","isError":true,"result":`+result+`}`)
		if len(s.Events) != 1 {
			t.Fatalf("events = %+v", s.Events)
		}
		tool := protocol.NormalizeRunEvent(s.Events[0].Kind, s.Events[0].Payload).Tool
		if tool == nil || !tool.Truncated || !tool.IsError || tool.Name != "read" || strings.Contains(string(tool.Result), "split-secret") {
			t.Errorf("result %s = %s", result, s.Events[0].Payload)
		}
	}
	s := parseRecords(t, `{"type":"tool_execution_end","toolCallId":"1","result":{"details":{"truncated":false}}}`)
	if tool := protocol.NormalizeRunEvent(s.Events[0].Kind, s.Events[0].Payload).Tool; tool == nil || tool.Truncated {
		t.Errorf("untruncated result = %s", s.Events[0].Payload)
	}
}
