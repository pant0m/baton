package protocol

import (
	"bytes"
	"encoding/json"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Run event kinds. Every adapter emits only these kinds; the server also
// accepts the legacy "message_end" and "text_delta" kinds of stored history.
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

// legacyPayload holds every field a canonical or historical payload used.
type legacyPayload struct {
	Type  string          `json:"type"`
	Delta json.RawMessage `json:"delta"`
	Text  json.RawMessage `json:"text"`
	Role  string          `json:"role"`

	Texts       []string          `json:"texts"`
	Thinkings   []string          `json:"thinkings"`
	Unsupported []json.RawMessage `json:"unsupported"`

	Message json.RawMessage `json:"message"`
	Update  *struct {
		Type  string `json:"type"`
		Delta string `json:"delta"`
	} `json:"assistantMessageEvent"`

	CallID     string          `json:"callId"`
	ToolCallID string          `json:"toolCallId"`
	ID         string          `json:"id"`
	ToolUseID  string          `json:"tool_use_id"`
	Name       string          `json:"name"`
	ToolName   string          `json:"toolName"`
	Args       json.RawMessage `json:"args"`
	Input      json.RawMessage `json:"input"`
	Result     json.RawMessage `json:"result"`
	Output     json.RawMessage `json:"output"`
	IsError    *bool           `json:"isError"`
	IsErrorAlt *bool           `json:"is_error"`
	Partial    bool            `json:"partial"`
	Truncated  bool            `json:"truncated"`
	Truncation *struct {
		Truncated bool `json:"truncated"`
	} `json:"truncation"`
	DurationMs *float64 `json:"durationMs"`

	Phase     string          `json:"phase"`
	Subtype   string          `json:"subtype"`
	WillRetry bool            `json:"willRetry"`
	Aborted   bool            `json:"aborted"`
	Error     json.RawMessage `json:"error"`
	Code      string          `json:"code"`
}

type legacyMessage struct {
	Role         string            `json:"role"`
	Content      []json.RawMessage `json:"content"`
	ErrorMessage string            `json:"errorMessage"`
}

// NormalizeRunEvent decodes a canonical payload or any payload shape that
// earlier daemon versions stored, so history keeps rendering after upgrades.
func NormalizeRunEvent(kind string, raw json.RawMessage) NormalizedRunEvent {
	out := NormalizedRunEvent{Kind: EventKindOther, Raw: raw}
	var p legacyPayload
	objectPayload := json.Unmarshal(raw, &p) == nil
	switch kind {
	case EventKindMessage, EventKindThinking, "message_end", "text_delta":
		if objectPayload {
			if text, textKind := normalizeText(kind, &p); text != nil {
				out.Kind, out.Text = textKind, text
			}
		}
	case EventKindToolStart, EventKindToolUpdate, EventKindToolEnd:
		if objectPayload {
			if tool := normalizeTool(&p); tool != nil {
				out.Kind, out.Tool = kind, tool
			}
		}
	case EventKindStatus:
		if objectPayload {
			if status := normalizeStatus(&p); status != nil {
				out.Kind, out.Status = kind, status
			}
		}
	case EventKindError:
		if message, code := normalizeError(raw, objectPayload, &p); message != "" {
			out.Kind, out.Error = kind, &ErrorPayload{Message: message, Code: code}
		}
	}
	return out
}

func rawString(raw json.RawMessage) (string, bool) {
	var text string
	if len(raw) == 0 || json.Unmarshal(raw, &text) != nil {
		return "", false
	}
	return text, true
}

func normalizeText(kind string, p *legacyPayload) (*TextEvent, string) {
	textKind := EventKindMessage
	if kind == EventKindThinking {
		textKind = EventKindThinking
	}
	switch p.Type {
	case TextDelta, "text_delta", "thinking_delta":
		delta, ok := rawString(p.Delta)
		if !ok {
			return nil, ""
		}
		switch p.Type {
		case "text_delta":
			textKind = EventKindMessage
		case "thinking_delta":
			textKind = EventKindThinking
		}
		return &TextEvent{Type: TextDelta, Delta: delta}, textKind
	case TextBlock:
		text, ok := rawString(p.Text)
		if !ok {
			return nil, ""
		}
		return &TextEvent{Type: TextBlock, Text: text}, textKind
	case TextTurnEnd:
		return &TextEvent{Type: TextTurnEnd, Texts: nonNil(p.Texts), Thinkings: nonNil(p.Thinkings),
			Unsupported: p.Unsupported, Error: errorText(p.Error)}, EventKindMessage
	case "message_update":
		if p.Update == nil {
			return nil, ""
		}
		switch p.Update.Type {
		case "text_delta":
			textKind = EventKindMessage
		case "thinking_delta":
			textKind = EventKindThinking
		default:
			return nil, ""
		}
		return &TextEvent{Type: TextDelta, Delta: p.Update.Delta}, textKind
	}
	if p.Type == "message_end" || kind == "message_end" {
		return legacyTurnEnd(p.Message)
	}
	if p.Role != "" && p.Role != "assistant" {
		return nil, ""
	}
	if delta, ok := rawString(p.Delta); ok && p.Type == "" {
		return &TextEvent{Type: TextDelta, Delta: delta}, textKind
	}
	if text, ok := rawString(p.Text); ok && p.Type == "" {
		if kind == "text_delta" {
			return &TextEvent{Type: TextDelta, Delta: text}, EventKindMessage
		}
		return &TextEvent{Type: TextBlock, Text: text}, textKind
	}
	return nil, ""
}

func legacyTurnEnd(raw json.RawMessage) (*TextEvent, string) {
	var message legacyMessage
	if json.Unmarshal(raw, &message) != nil || message.Role != "assistant" {
		return nil, ""
	}
	text := &TextEvent{Type: TextTurnEnd, Texts: []string{}, Thinkings: []string{}, Error: message.ErrorMessage}
	for _, rawBlock := range message.Content {
		var block struct {
			Type     string  `json:"type"`
			Text     *string `json:"text"`
			Thinking *string `json:"thinking"`
		}
		switch {
		case json.Unmarshal(rawBlock, &block) != nil:
			text.Unsupported = append(text.Unsupported, rawBlock)
		case block.Type == "text" && block.Text != nil:
			text.Texts = append(text.Texts, *block.Text)
		case block.Type == "thinking" && block.Thinking != nil:
			text.Thinkings = append(text.Thinkings, *block.Thinking)
		default:
			text.Unsupported = append(text.Unsupported, rawBlock)
		}
	}
	return text, EventKindMessage
}

func nonNil(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func present(raw json.RawMessage) bool { return len(bytes.TrimSpace(raw)) != 0 }

func normalizeTool(p *legacyPayload) *ToolEventPayload {
	callID := firstNonEmpty(p.CallID, p.ToolCallID, p.ID, p.ToolUseID)
	if callID == "" {
		return nil
	}
	tool := &ToolEventPayload{CallID: callID, Name: firstNonEmpty(p.Name, p.ToolName), Partial: p.Partial}
	switch {
	case present(p.Args):
		tool.Args = p.Args
	case present(p.Input):
		tool.Args = p.Input
	}
	switch {
	case present(p.Result):
		tool.Result = p.Result
	case present(p.Output):
		tool.Result = p.Output
	}
	tool.IsError = (p.IsError != nil && *p.IsError) || (p.IsErrorAlt != nil && *p.IsErrorAlt)
	tool.Truncated = p.Truncated || (p.Truncation != nil && p.Truncation.Truncated) || ResultTruncated(tool.Result)
	if p.DurationMs != nil && *p.DurationMs >= 0 {
		duration := int64(*p.DurationMs)
		tool.DurationMs = &duration
	}
	return tool
}

// ResultTruncated reports whether a tool result marks its output truncated at
// result.truncated, result.details.truncated, or result.details.truncation.truncated.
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

func normalizeStatus(p *legacyPayload) *StatusPayload {
	status := &StatusPayload{Phase: p.Phase, Subtype: p.Subtype, WillRetry: p.WillRetry, Aborted: p.Aborted,
		IsError: (p.IsError != nil && *p.IsError) || (p.IsErrorAlt != nil && *p.IsErrorAlt)}
	if status.Phase != "" {
		return status
	}
	switch p.Type {
	case "agent_end", "result", "turn.completed":
		status.Phase = StatusTurnEnd
	case "turn.failed":
		status.Phase, status.IsError = StatusTurnEnd, true
	case "agent_settled":
		status.Phase = StatusSettled
	case "":
		return nil
	default:
		status.Phase = p.Type
	}
	return status
}

// errorText reads an error string or an object with a message field.
func errorText(raw json.RawMessage) string {
	if text, ok := rawString(raw); ok {
		return text
	}
	var nested struct {
		Message string `json:"message"`
	}
	if len(raw) != 0 && json.Unmarshal(raw, &nested) == nil {
		return nested.Message
	}
	return ""
}

func normalizeError(raw json.RawMessage, objectPayload bool, p *legacyPayload) (string, string) {
	if text, ok := rawString(raw); ok {
		return text, ""
	}
	if !objectPayload {
		return "", ""
	}
	if message, ok := rawString(p.Message); ok && message != "" {
		return message, p.Code
	}
	return errorText(p.Error), p.Code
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
