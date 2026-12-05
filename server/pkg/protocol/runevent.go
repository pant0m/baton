package protocol

import (
	"bytes"
	"encoding/json"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Run event kinds. Every adapter emits only these kinds, the server stores
// only these kinds, and the run_events_kind_check constraint enforces it.
const (
	EventKindMessage    = "message"
	EventKindThinking   = "thinking"
	EventKindToolStart  = "tool_start"
	EventKindToolUpdate = "tool_update"
	EventKindToolEnd    = "tool_end"
	EventKindStatus     = "status"
	EventKindError      = "error"
	EventKindOther      = "other"
)

// Text payload types of message and thinking events.
const (
	// TextDelta appends streamed text to the current block of its kind.
	TextDelta = "delta"
	// TextBlock is one completed block that was never streamed.
	TextBlock = "block"
	// TextTurnEnd replaces the text and thinking streamed in the current turn.
	TextTurnEnd = "turn_end"
)

// Status phases.
const (
	// StatusTurnEnd reports that the engine finished a turn or attempt.
	StatusTurnEnd = "turn_end"
	// StatusSettled reports that the engine will produce no further output.
	StatusSettled = "settled"
)

// DeltaPayload is {"type":"delta","delta":"..."}.
type DeltaPayload struct {
	Type  string `json:"type"`
	Delta string `json:"delta"`
}

// BlockPayload is {"type":"block","text":"..."}.
type BlockPayload struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// TurnEndPayload is the final content of one assistant turn. It replaces the
// deltas streamed since the turn began.
type TurnEndPayload struct {
	Type        string            `json:"type"`
	Texts       []string          `json:"texts"`
	Thinkings   []string          `json:"thinkings"`
	Unsupported []json.RawMessage `json:"unsupported,omitempty"`
	Error       string            `json:"error,omitempty"`
}

// ToolEventPayload describes one step of a tool call's lifecycle.
type ToolEventPayload struct {
	CallID     string          `json:"callId"`
	Name       string          `json:"name,omitempty"`
	Args       json.RawMessage `json:"args,omitempty"`
	Result     json.RawMessage `json:"result,omitempty"`
	IsError    bool            `json:"isError,omitempty"`
	Partial    bool            `json:"partial,omitempty"`
	Truncated  bool            `json:"truncated,omitempty"`
	DurationMs *int64          `json:"durationMs,omitempty"`
	// Redacted is set only by the server, on a read of a run whose agent
	// withholds tool inputs and outputs from this reader; Args and Result are
	// then absent. Adapters never set it and it is never stored.
	Redacted bool `json:"redacted,omitempty"`
}

// StatusPayload reports an engine lifecycle change.
type StatusPayload struct {
	Phase     string `json:"phase"`
	Subtype   string `json:"subtype,omitempty"`
	WillRetry bool   `json:"willRetry,omitempty"`
	Aborted   bool   `json:"aborted,omitempty"`
	IsError   bool   `json:"isError,omitempty"`
}

// ErrorPayload reports a run failure or an omitted event.
type ErrorPayload struct {
	Message string `json:"message"`
	Code    string `json:"code,omitempty"`
}

func Delta(delta string) DeltaPayload { return DeltaPayload{Type: TextDelta, Delta: delta} }

func Block(text string) BlockPayload { return BlockPayload{Type: TextBlock, Text: text} }

func TurnEnd(texts, thinkings []string) TurnEndPayload {
	if texts == nil {
		texts = []string{}
	}
	if thinkings == nil {
		thinkings = []string{}
	}
	return TurnEndPayload{Type: TextTurnEnd, Texts: texts, Thinkings: thinkings}
}

func Status(phase string) StatusPayload { return StatusPayload{Phase: phase} }

func ErrorEvent(message string) ErrorPayload { return ErrorPayload{Message: message} }

// RawJSON marshals a tool argument or result, keeping an explicit JSON null.
func RawJSON(value any) json.RawMessage {
	if raw, ok := value.(json.RawMessage); ok {
		if len(bytes.TrimSpace(raw)) == 0 {
			return json.RawMessage("null")
		}
		return raw
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return json.RawMessage("null")
	}
	return raw
}

// TextEvent is the decoded content of a message or thinking event.
type TextEvent struct {
	Type        string // TextDelta, TextBlock, or TextTurnEnd.
	Delta       string
	Text        string
	Texts       []string
	Thinkings   []string
	Unsupported []json.RawMessage
	Error       string
}

// NormalizedRunEvent is a stored event decoded into the canonical contract.
// Exactly one of Text, Tool, Status, and Error is set unless Kind is
// EventKindOther.
type NormalizedRunEvent struct {
	Kind   string
	Text   *TextEvent
	Tool   *ToolEventPayload
	Status *StatusPayload
	Error  *ErrorPayload
	Raw    json.RawMessage
}

// NormalizeRunEvent decodes a stored event of the canonical contract. A
// message or thinking event carries a DeltaPayload or BlockPayload, a message
// event may carry a TurnEndPayload, and tool, status, and error events carry
// a ToolEventPayload, StatusPayload, or ErrorPayload. Anything else, including
// a payload with a missing required field or a field of the wrong JSON type,
// is EventKindOther. Migration 037 rewrote the payload dialects of earlier
// daemons, so no other shape is stored.
func NormalizeRunEvent(kind string, raw json.RawMessage) NormalizedRunEvent {
	out := NormalizedRunEvent{Kind: EventKindOther, Raw: raw}
	switch kind {
	case EventKindMessage, EventKindThinking:
		if text := decodeText(kind, raw); text != nil {
			out.Kind, out.Text = kind, text
		}
	case EventKindToolStart, EventKindToolUpdate, EventKindToolEnd:
		var tool ToolEventPayload
		if decodeObject(raw, &tool) && tool.CallID != "" {
			out.Kind, out.Tool = kind, &tool
		}
	case EventKindStatus:
		var status StatusPayload
		if decodeObject(raw, &status) && status.Phase != "" {
			out.Kind, out.Status = kind, &status
		}
	case EventKindError:
		var failure ErrorPayload
		if decodeObject(raw, &failure) && failure.Message != "" {
			out.Kind, out.Error = kind, &failure
		}
	}
	return out
}

// decodeObject decodes a JSON object payload into dst.
func decodeObject(raw json.RawMessage, dst any) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) != 0 && trimmed[0] == '{' && json.Unmarshal(trimmed, dst) == nil
}

func decodeText(kind string, raw json.RawMessage) *TextEvent {
	var p struct {
		Type        string            `json:"type"`
		Delta       *string           `json:"delta"`
		Text        *string           `json:"text"`
		Texts       []string          `json:"texts"`
		Thinkings   []string          `json:"thinkings"`
		Unsupported []json.RawMessage `json:"unsupported"`
		Error       string            `json:"error"`
	}
	if !decodeObject(raw, &p) {
		return nil
	}
	switch {
	case p.Type == TextDelta && p.Delta != nil:
		return &TextEvent{Type: TextDelta, Delta: *p.Delta}
	case p.Type == TextBlock && p.Text != nil:
		return &TextEvent{Type: TextBlock, Text: *p.Text}
	case p.Type == TextTurnEnd && kind == EventKindMessage:
		return &TextEvent{Type: TextTurnEnd, Texts: nonNil(p.Texts), Thinkings: nonNil(p.Thinkings),
			Unsupported: p.Unsupported, Error: p.Error}
	}
	return nil
}

func nonNil(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}

// ResultTruncated reports whether a tool result marks its output truncated at
// result.truncated, result.details.truncated, or result.details.truncation.truncated.
// Adapters use it to set ToolEventPayload.Truncated.
func ResultTruncated(raw json.RawMessage) bool {
	var result struct {
		Truncated bool `json:"truncated"`
		Details   *struct {
			Truncated  bool `json:"truncated"`
			Truncation *struct {
				Truncated bool `json:"truncated"`
			} `json:"truncation"`
		} `json:"details"`
	}
	if len(raw) == 0 || json.Unmarshal(raw, &result) != nil {
		return false
	}
	if result.Truncated {
		return true
	}
	details := result.Details
	return details != nil && (details.Truncated || (details.Truncation != nil && details.Truncation.Truncated))
}

// ReconstructAssistantText rebuilds the visible reply of a run that ended
// before reporting final text: completed blocks and turns, then the text
// still streaming. Segments are separated by a blank line unless whitespace
// already separates them, as when a delta continues the previous text.
// hadActivity is true when the run produced reply text or used a tool.
func ReconstructAssistantText(events []RunEventItem) (text string, hadActivity bool) {
	var completed []string
	var trailing strings.Builder
	tools := false
	for _, event := range events {
		switch event.Kind {
		case EventKindToolStart, EventKindToolUpdate, EventKindToolEnd:
			tools = true
			continue
		}
		normalized := NormalizeRunEvent(event.Kind, event.Payload)
		if normalized.Kind != EventKindMessage || normalized.Text == nil {
			continue
		}
		switch t := normalized.Text; t.Type {
		case TextDelta:
			trailing.WriteString(t.Delta)
		case TextBlock:
			if trailing.Len() != 0 {
				completed = append(completed, trailing.String())
				trailing.Reset()
			}
			if t.Text != "" {
				completed = append(completed, t.Text)
			}
		case TextTurnEnd:
			trailing.Reset()
			if joined := strings.Join(t.Texts, ""); joined != "" {
				completed = append(completed, joined)
			}
		}
	}
	if trailing.Len() != 0 {
		completed = append(completed, trailing.String())
	}
	var joined strings.Builder
	for _, segment := range completed {
		if joined.Len() != 0 && !separated(joined.String(), segment) {
			joined.WriteString("\n\n")
		}
		joined.WriteString(segment)
	}
	text = joined.String()
	return text, tools || text != ""
}

func separated(before, after string) bool {
	last, _ := utf8.DecodeLastRuneInString(before)
	first, _ := utf8.DecodeRuneInString(after)
	return unicode.IsSpace(last) || unicode.IsSpace(first)
}
