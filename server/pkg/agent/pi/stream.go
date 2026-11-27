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

type deltaStream struct {
	kind  string
	event messageUpdate
	tail  *agent.StreamRedactor
}

type stream struct {
	ctx      context.Context
	session  *session
	redactor *agent.Redactor
	line     []byte
	discard  bool

	deltas  []deltaStream
	id      string
	final   *assistant
	settled bool
	aborted bool
	model   modelKey
	usage   *usageCounter
	totals  map[modelKey]usageCounter
	seq     int64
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

func (s *stream) readRecord(line []byte) {
	var r record
	if json.Unmarshal(line, &r) != nil {
		return
	}
	switch r.Type {
	case "session":
		id := s.redactor.RedactString(r.ID)
		if id != "" && id != s.id {
			s.id = id
			send(s.ctx, s.session.ids, id)
		}
	case "message_start":
		if m := r.Message; m != nil && m.Role == "assistant" {
			s.flushDeltas()
			s.model = modelKey{m.Provider, m.Model}
			s.usage = nil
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
			s.model = modelKey{m.Provider, m.Model}
			s.observe(m.Usage, true)
			s.model, s.usage = modelKey{}, nil
			s.emitRecord("message", line)
		}
	case "tool_execution_start", "tool_execution_update", "tool_execution_end":
		s.emitRecord("tool_"+strings.TrimPrefix(r.Type, "tool_execution_"), line)
	case "agent_end":
		s.flushDeltas()
		for i := len(r.Messages) - 1; i >= 0; i-- {
			if r.Messages[i].Role == "assistant" {
				s.final = &r.Messages[i]
				break
			}
		}
		s.emit("status", map[string]any{"type": r.Type, "willRetry": r.WillRetry})
		if r.WillRetry {
			s.final = nil
		}
	case "agent_settled":
		s.settled, s.aborted = true, r.Aborted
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
	index := 0
	for ; index < len(s.deltas); index++ {
		if d := s.deltas[index]; d.event.Type == update.Type && d.event.ContentIndex == update.ContentIndex {
			break
		}
	}
	raw := update.Delta
	if index == len(s.deltas) {
		update.Delta = ""
		s.deltas = append(s.deltas, deltaStream{kind: kind, event: update, tail: s.redactor.Stream()})
	}
	d := &s.deltas[index]
	s.emitDelta(*d, d.tail.Write(raw))
}

func (s *stream) flushDeltas() {
	for _, d := range s.deltas {
		s.emitDelta(d, d.tail.Flush())
	}
	s.deltas = s.deltas[:0]
}

func (s *stream) emitDelta(d deltaStream, text string) {
	if text != "" {
		d.event.Delta = text
		s.emit(d.kind, map[string]any{"type": "message_update", "assistantMessageEvent": d.event})
	}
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
	var value any
	decoder := json.NewDecoder(bytes.NewReader(line))
	decoder.UseNumber()
	if decoder.Decode(&value) == nil {
		s.emit(kind, s.redactValue(value))
	}
}

func (s *stream) redactValue(value any) any {
	switch value := value.(type) {
	case string:
		return s.redactor.RedactString(value)
	case json.Number:
		if redacted := s.redactor.RedactString(string(value)); redacted != string(value) {
			return redacted
		}
	case []any:
		for i, item := range value {
			value[i] = s.redactValue(item)
		}
	case map[string]any:
		result := make(map[string]any, len(value))
		for key, item := range value {
			result[s.redactor.RedactString(key)] = s.redactValue(item)
		}
		return result
	}
	return value
}

func (s *stream) result(waitErr, ctxErr error, stderr string) agent.Result {
	result := agent.Result{SessionID: s.id}
	if s.final != nil {
		result.FinalText = s.redactor.RedactString(s.final.text())
	}
	var failure string
	switch {
	case errors.Is(ctxErr, context.DeadlineExceeded):
		failure = "Pi run timed out"
	case errors.Is(ctxErr, context.Canceled):
		result.Outcome = "cancelled"
		return result
	case s.settled && s.aborted:
		result.Outcome = "cancelled"
		return result
	case s.final != nil && s.final.ErrorMessage != "":
		failure = s.final.ErrorMessage
	case waitErr != nil:
		failure = waitErr.Error()
		if stderr != "" {
			failure += ": " + stderr
		}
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
	result.FailureMessage = s.redactor.RedactString(failure)
	return result
}
