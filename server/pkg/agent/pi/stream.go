package pi

import (
	"bytes"
	"encoding/json"
	"strings"

	"baton/server/pkg/agent"
	"baton/server/pkg/agent/internal/cliproc"
	"baton/server/pkg/protocol"
)

type record struct {
	Type      string         `json:"type"`
	ID        string         `json:"id"`
	Message   *assistant     `json:"message"`
	Messages  []assistant    `json:"messages"`
	Update    *messageUpdate `json:"assistantMessageEvent"`
	Usage     *piUsage       `json:"usage"`
	Aborted   bool           `json:"aborted"`
	WillRetry bool           `json:"willRetry"`
}

type assistant struct {
	Role         string          `json:"role"`
	Provider     string          `json:"provider"`
	Model        string          `json:"model"`
	StopReason   string          `json:"stopReason"`
	ErrorMessage string          `json:"errorMessage"`
	Content      json.RawMessage `json:"content"`
	Usage        *piUsage        `json:"usage"`
}

func (m *assistant) text() string {
	var blocks []struct{ Type, Text string }
	if json.Unmarshal(m.Content, &blocks) != nil {
		return ""
	}
	var text strings.Builder
	for _, block := range blocks {
		if block.Type == "text" {
			text.WriteString(block.Text)
		}
	}
	return text.String()
}

type messageUpdate struct {
	Type  string `json:"type"`
	Delta string `json:"delta,omitempty"`
}

type toolRecord struct {
	ToolCallID string          `json:"toolCallId"`
	ToolName   string          `json:"toolName"`
	Args       json.RawMessage `json:"args"`
	Result     json.RawMessage `json:"result"`
	IsError    bool            `json:"isError"`
}

// rpcState is what runInit learned; it is written before initDone closes
// and read by Verdict, which runs after OnStdoutEOF waited for initDone.
type rpcState struct {
	commandErr string
	handled    bool
	initEOF    bool
}

// stream parses Pi's JSON event stream. In RPC mode the same stream also
// carries command responses and extension UI requests.
type stream struct {
	e   *cliproc.Emitter
	rpc *rpcState

	onResponse     func(rpcResponse)
	onExtensionUI  func(extensionUIRequest)
	onAgentSettled func()

	deltas      *agent.StreamRedactor
	responses   int
	turnPending bool
	final       *assistant
	settled     bool
	aborted     bool
	model       modelKey
	usage       *usageCounter
	totals      map[modelKey]usageCounter
}

var _ cliproc.Parser = (*stream)(nil)

func (s *stream) Line(e *cliproc.Emitter, line []byte) {
	s.e = e
	var envelope struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(line, &envelope) != nil {
		return
	}
	switch envelope.Type {
	case "response":
		if s.onResponse != nil {
			var resp rpcResponse
			if json.Unmarshal(line, &resp) == nil {
				s.onResponse(resp)
			}
		}
		return
	case "extension_ui_request":
		if s.onExtensionUI != nil {
			var req extensionUIRequest
			if json.Unmarshal(line, &req) == nil {
				s.onExtensionUI(req)
			}
		}
		return
	case "tool_execution_start", "tool_execution_update", "tool_execution_end":
		s.tool(envelope.Type, line)
		return
	}

	var r record
	if json.Unmarshal(line, &r) != nil {
		return
	}
	switch r.Type {
	case "session":
		e.SessionID(r.ID)
	case "agent_start":
		s.resetResponse()
		s.responses, s.turnPending = 0, false
	case "turn_start":
		s.resetResponse()
		s.responses++
		s.turnPending = true
	case "message_start":
		if m := r.Message; m != nil && m.Role == "assistant" {
			s.resetResponse()
			if !s.turnPending {
				s.responses++
			}
			s.turnPending = false
			s.model = modelKey{m.Provider, m.Model}
		}
	case "message_update":
		s.observe(r.Usage, false)
		if r.Update != nil {
			s.update(*r.Update)
		}
	case "message_end":
		if m := r.Message; m != nil && m.Role == "assistant" {
			s.flushDeltas()
			s.final = m
			s.responses = max(1, s.responses)
			s.turnPending = false
			if s.model.provider == "" || s.model.model == "" {
				s.model = modelKey{m.Provider, m.Model}
			}
			s.observe(m.Usage, true)
			s.model = modelKey{}
			s.turnEnd(line)
		}
	case "agent_end":
		if r.WillRetry {
			s.resetResponse()
			s.responses, s.turnPending = 0, false
		} else if s.final == nil {
			// The aggregate contains all assistant responses from this attempt.
			// Its last assistant must belong to the current response.
			count, last := 0, (*assistant)(nil)
			for i := range r.Messages {
				if r.Messages[i].Role == "assistant" {
					count++
					last = &r.Messages[i]
				}
			}
			if count >= s.responses {
				s.final = last
			}
		}
		s.Finish(e)
		e.Event(protocol.EventKindStatus, protocol.StatusPayload{Phase: protocol.StatusTurnEnd, WillRetry: r.WillRetry})
	case "agent_settled":
		s.settled, s.aborted = true, r.Aborted
		if s.onAgentSettled != nil {
			s.onAgentSettled()
		}
		e.Event(protocol.EventKindStatus, protocol.StatusPayload{Phase: protocol.StatusSettled, Aborted: r.Aborted})
	}
}

func (s *stream) update(update messageUpdate) {
	var kind string
	switch update.Type {
	case "text_delta":
		kind = protocol.EventKindMessage
	case "thinking_delta":
		kind = protocol.EventKindThinking
	default:
		return // Completed text and tool calls are emitted with message_end.
	}
	if s.deltas == nil {
		s.deltas = s.e.Redactor().Stream()
	}
	e := s.e
	s.deltas.WritePart(strings.ReplaceAll(update.Delta, "\x00", ""), func(text string) {
		e.Event(kind, protocol.Delta(text))
	})
}

func (s *stream) flushDeltas() {
	if s.deltas != nil {
		s.deltas.FlushParts()
		s.deltas = nil
	}
}

// Finish releases text the delta redactor still holds and closes the usage
// observation of the current response. cliproc calls it once stdout ends.
func (s *stream) Finish(*cliproc.Emitter) {
	s.flushDeltas()
	s.observe(nil, true)
}

func (s *stream) resetResponse() {
	if s.e != nil {
		s.Finish(s.e)
	}
	s.model = modelKey{}
	s.final = nil
	s.settled, s.aborted = false, false
}

func decodeValue(raw []byte) (any, bool) {
	var value any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if len(bytes.TrimSpace(raw)) == 0 || decoder.Decode(&value) != nil {
		return nil, false
	}
	return value, true
}

// turnEnd publishes the final text and thinking of a message, redacted as one
// text so a credential split across blocks is still caught.
func (s *stream) turnEnd(line []byte) {
	value, _ := decodeValue(line)
	record, _ := value.(map[string]any)
	message, _ := record["message"].(map[string]any)
	if message == nil {
		return
	}
	s.redactContent(message)
	payload := protocol.TurnEnd(nil, nil)
	blocks, _ := message["content"].([]any)
	for _, raw := range blocks {
		block, _ := raw.(map[string]any)
		kind, _ := block["type"].(string)
		text, isText := block[kind].(string)
		switch {
		case kind == "text" && isText:
			payload.Texts = append(payload.Texts, text)
		case kind == "thinking" && isText:
			payload.Thinkings = append(payload.Thinkings, text)
		default:
			if encoded, err := json.Marshal(s.redactValue(raw, "content")); err == nil {
				payload.Unsupported = append(payload.Unsupported, encoded)
			}
		}
	}
	if errorMessage, _ := message["errorMessage"].(string); errorMessage != "" {
		payload.Error = redactPiText(s.e.Redactor(), errorMessage)
	}
	s.e.Event(protocol.EventKindMessage, payload)
}

func (s *stream) tool(kind string, line []byte) {
	var r toolRecord
	if json.Unmarshal(line, &r) != nil {
		return
	}
	redactor := s.e.Redactor()
	tool := protocol.ToolEventPayload{CallID: redactPiText(redactor, r.ToolCallID), Name: redactPiText(redactor, r.ToolName)}
	if args, ok := decodeValue(r.Args); ok {
		tool.Args = protocol.RawJSON(s.redactValue(args, ""))
	}
	eventKind := protocol.EventKindToolStart
	switch kind {
	case "tool_execution_update":
		// Tool update payloads have no common append or replacement semantics.
		eventKind, tool.Partial = protocol.EventKindToolUpdate, true
	case "tool_execution_end":
		eventKind = protocol.EventKindToolEnd
		tool.IsError, tool.Truncated = r.IsError, protocol.ResultTruncated(r.Result)
		if result, ok := decodeValue(r.Result); ok {
			tool.Result = protocol.RawJSON(s.redactValue(result, "toolResult"))
		}
	}
	s.e.Event(eventKind, tool)
}

// redactContent redacts the text and thinking blocks of record["content"] as
// one text while keeping each block's boundaries.
func (s *stream) redactContent(record map[string]any) {
	blocks, _ := record["content"].([]any)
	type contentField struct {
		block map[string]any
		key   string
	}
	var parts []string
	var fields []contentField
	for _, raw := range blocks {
		block, _ := raw.(map[string]any)
		kind, _ := block["type"].(string)
		if kind != "text" && kind != "thinking" {
			continue
		}
		if text, ok := block[kind].(string); ok {
			parts = append(parts, strings.ReplaceAll(text, "\x00", ""))
			fields = append(fields, contentField{block, kind})
		}
	}
	for i, text := range s.e.Redactor().RedactParts(parts) {
		fields[i].block[fields[i].key] = text
	}
}

// redactValue redacts every string of a tool or content value. Content
// arrays are redacted across their blocks and block types stay readable.
func (s *stream) redactValue(value any, shape string) any {
	redactor := s.e.Redactor()
	switch value := value.(type) {
	case string:
		return redactPiText(redactor, value)
	case json.Number:
		if redacted := redactor.RedactString(string(value)); redacted != string(value) {
			return redacted
		}
	case []any:
		for i, item := range value {
			value[i] = s.redactValue(item, shape)
		}
	case map[string]any:
		s.redactContent(value)
		result := make(map[string]any, len(value))
		for key, item := range value {
			switch {
			case key == "type" && shape == "content":
				if _, ok := item.(string); ok {
					result[key] = item
					continue
				}
				result[key] = s.redactValue(item, "")
			case shape == "toolResult" && key == "content":
				result[key] = s.redactValue(item, "content")
			case shape == "content" && (key == "text" || key == "thinking"):
				result[key] = s.redactValue(item, "")
			default:
				result[redactor.RedactString(key)] = s.redactValue(item, "")
			}
		}
		return result
	}
	return value
}

func redactPiText(redactor *agent.Redactor, text string) string {
	return redactor.RedactString(strings.ReplaceAll(text, "\x00", ""))
}

// Verdict concludes a run whose context was neither cancelled nor timed out.
func (s *stream) Verdict(_ *cliproc.Emitter, waitErr error, stderr string) cliproc.Verdict {
	var verdict cliproc.Verdict
	if s.final != nil {
		verdict.FinalText = s.final.text()
	}
	rpc := s.rpc
	if rpc == nil {
		rpc = &rpcState{}
	}
	switch {
	case s.settled && s.aborted:
		verdict.Cancelled = true
	case rpc.commandErr != "":
		verdict.Failure = rpc.commandErr
	case s.final != nil && s.final.ErrorMessage != "":
		verdict.Failure = s.final.ErrorMessage
	case rpc.handled && waitErr == nil:
	case waitErr != nil:
		verdict.Failure = cliproc.ExitFailure(waitErr, stderr)
	case rpc.initEOF:
		verdict.Failure = "Pi RPC stream ended before prompt was accepted"
	case !s.settled:
		verdict.Failure = "Pi event stream ended before agent_settled"
	case s.final == nil:
		verdict.Failure = "Pi event stream ended without a final assistant message"
	case s.final.StopReason == "length":
		verdict.Failure = "Pi assistant reached its output token limit"
	case s.final.StopReason == "stop":
	default:
		verdict.Failure = "Pi assistant stopped with reason " + s.final.StopReason
	}
	return verdict
}
