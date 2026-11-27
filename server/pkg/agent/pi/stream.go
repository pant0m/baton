package pi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"baton/server/pkg/agent"
)

const maxLineBytes = 4 << 20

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
	Type         string `json:"type"`
	Delta        string `json:"delta,omitempty"`
	ContentIndex int    `json:"contentIndex"`
}

type stream struct {
	ctx      context.Context
	session  *session
	redactor *agent.Redactor
	line     []byte
	discard  bool

	onResponse     func(rpcResponse)
	onExtensionUI  func(extensionUIRequest)
	onAgentSettled func()

	deltas      *agent.StreamRedactor
	responses   int
	turnPending bool
	id          string
	final       *assistant
	settled     bool
	aborted     bool
	model       modelKey
	usage       *usageCounter
	totals      map[modelKey]usageCounter
	seq         int64
}

// Write accepts arbitrary pipe chunks and only frames on LF. Discard an
// oversized record through its next LF, then resume parsing subsequent records.
func (s *stream) Write(p []byte) (int, error) {
	length := len(p)
	for len(p) != 0 {
		line, rest, complete := bytes.Cut(p, []byte{'\n'})
		if !s.discard {
			if len(s.line)+len(line) > maxLineBytes {
				s.discard = true
				s.line = s.line[:0]
			} else {
				s.line = append(s.line, line...)
			}
		}
		if !complete {
			break
		}
		if !s.discard {
			s.readRecord(bytes.TrimSuffix(s.line, []byte{'\r'}))
		}
		s.line, s.discard = s.line[:0], false
		p = rest
	}
	return length, nil
}

func (s *stream) recordSessionID(rawID string) {
	id := s.redactor.RedactString(rawID)
	if id != "" && id != s.id {
		s.id = id
		send(s.ctx, s.session.ids, id)
	}
}

func (s *stream) readRecord(line []byte) {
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
	}

	var r record
	if json.Unmarshal(line, &r) != nil {
		return
	}
	switch r.Type {
	case "session":
		s.recordSessionID(r.ID)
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
			s.emitRecord("message", line)
		}
	case "tool_execution_start", "tool_execution_update", "tool_execution_end":
		s.emitRecord("tool_"+strings.TrimPrefix(r.Type, "tool_execution_"), line)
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
		s.finish()
		s.emit("status", map[string]any{"type": r.Type, "willRetry": r.WillRetry})
	case "agent_settled":
		s.settled, s.aborted = true, r.Aborted
		if s.onAgentSettled != nil {
			s.onAgentSettled()
		}
		s.emit("status", map[string]any{"type": r.Type, "aborted": r.Aborted})
	}
}

func (s *stream) update(update messageUpdate) {
	var kind string
	switch update.Type {
	case "text_delta":
		kind = "message"
	case "thinking_delta":
		kind = "thinking"
	default:
		return // Completed text and tool calls are emitted with message_end.
	}
	if s.deltas == nil {
		s.deltas = s.redactor.Stream()
	}
	delta := strings.ReplaceAll(update.Delta, "\x00", "")
	update.Delta = ""
	s.deltas.WritePart(delta, func(text string) {
		public := update
		public.Delta = text
		s.emit(kind, map[string]any{"type": "message_update", "assistantMessageEvent": public})
	})
}

func (s *stream) flushDeltas() {
	if s.deltas != nil {
		s.deltas.FlushParts()
		s.deltas = nil
	}
}

func (s *stream) finish() {
	s.flushDeltas()
	s.observe(nil, true)
}

func (s *stream) resetResponse() {
	s.finish()
	s.model = modelKey{}
	s.final = nil
	s.settled, s.aborted = false, false
}

func send[T any](ctx context.Context, ch chan<- T, item T) {
	select {
	case ch <- item:
	case <-ctx.Done():
	}
}

func (s *stream) emit(kind string, value any) {
	payload, err := json.Marshal(value)
	if err == nil {
		send(s.ctx, s.session.events, agent.Event{Kind: kind, Payload: payload, CreatedAt: time.Now().UTC()})
	}
}

func (s *stream) emitRecord(kind string, line []byte) {
	var value map[string]any
	decoder := json.NewDecoder(bytes.NewReader(line))
	decoder.UseNumber()
	if decoder.Decode(&value) != nil {
		return
	}
	if kind == "tool_update" {
		// Tool update payloads have no common append or replacement semantics.
		progress := map[string]any{"partial": true}
		for _, key := range []string{"type", "toolCallId", "toolName", "args"} {
			if field, ok := value[key]; ok {
				progress[key] = field
			}
		}
		value = progress
	}
	s.emit(kind, s.redactValue(value, "event"))
}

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
	for i, text := range s.redactor.RedactParts(parts) {
		fields[i].block[fields[i].key] = text
	}
}

func (s *stream) redactValue(value any, shape string) any {
	switch value := value.(type) {
	case string:
		return redactPiText(s.redactor, value)
	case json.Number:
		if redacted := s.redactor.RedactString(string(value)); redacted != string(value) {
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
			case key == "type" && (shape == "event" || shape == "content"), key == "role" && shape == "message":
				if _, ok := item.(string); ok {
					result[key] = item
					continue
				}
				result[key] = s.redactValue(item, "")
			case shape == "event" && key == "message":
				result[key] = s.redactValue(item, "message")
			case shape == "event" && key == "result":
				result[key] = s.redactValue(item, "toolResult")
			case (shape == "message" || shape == "toolResult") && key == "content":
				result[key] = s.redactValue(item, "content")
			case shape == "content" && (key == "text" || key == "thinking"):
				result[key] = s.redactValue(item, "")
			default:
				result[s.redactor.RedactString(key)] = s.redactValue(item, "")
			}
		}
		return result
	}
	return value
}

func redactPiText(redactor *agent.Redactor, text string) string {
	return redactor.RedactString(strings.ReplaceAll(text, "\x00", ""))
}

func (s *stream) result(waitErr, ctxErr error, stderr string) agent.Result {
	return s.resultWithRPC(waitErr, ctxErr, false, "", false, false, stderr)
}

func (s *stream) resultWithRPC(waitErr, ctxErr error, userCancelled bool, rpcCommandErr string, rpcHandled, rpcInitEOF bool, stderr string) agent.Result {
	result := agent.Result{SessionID: s.id}
	if s.final != nil {
		result.FinalText = redactPiText(s.redactor, s.final.text())
	}
	var failure string
	switch {
	case errors.Is(ctxErr, context.DeadlineExceeded):
		failure = "Pi run timed out"
	case errors.Is(ctxErr, context.Canceled) || userCancelled:
		result.Outcome = "cancelled"
		return result
	case s.settled && s.aborted:
		result.Outcome = "cancelled"
		return result
	case rpcCommandErr != "":
		failure = rpcCommandErr
	case s.final != nil && s.final.ErrorMessage != "":
		failure = s.final.ErrorMessage
	case rpcHandled && waitErr == nil:
		result.Outcome = "completed"
		return result
	case waitErr != nil:
		failure = waitErr.Error()
		if stderr != "" {
			failure += ": " + stderr
		}
	case rpcInitEOF:
		failure = "Pi RPC stream ended before prompt was accepted"
	case !s.settled:
		failure = "Pi event stream ended before agent_settled"
	case s.final == nil:
		failure = "Pi event stream ended without a final assistant message"
	case s.final.StopReason == "length":
		failure = "Pi assistant reached its output token limit"
	case s.final.StopReason == "stop":
		result.Outcome = "completed"
		return result
	default:
		failure = "Pi assistant stopped with reason " + s.final.StopReason
	}
	result.Outcome = "failed"
	result.FailureKind = agent.ClassifyFailure(failure)
	result.FailureMessage = redactPiText(s.redactor, failure)
	return result
}
