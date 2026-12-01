package streamcli

import (
	"encoding/json"
	"strings"

	"baton/server/pkg/agent"
	"baton/server/pkg/agent/internal/cliproc"
	"baton/server/pkg/protocol"
)

// Record lets a dialect decode only fields relevant to the current event.
type Record map[string]json.RawMessage

func (r Record) String(key string) string {
	var s string
	_ = json.Unmarshal(r[key], &s)
	return s
}
func (r Record) Object(key string) Record {
	var child Record
	_ = json.Unmarshal(r[key], &child)
	return child
}
func (r Record) True(key string) bool { return string(r[key]) == "true" }

type parser struct {
	Output
	decode    func(*Output, Record)
	plainLine bool
}

// Output owns reply assembly and the canonical events shared by CLI dialects.
type Output struct {
	*cliproc.Emitter
	stream               *agent.StreamRedactor
	turn                 strings.Builder
	last, final, failure string
	aborted              bool
	calls                map[string]bool
}

func (p *parser) Line(e *cliproc.Emitter, line []byte) {
	p.Emitter = e
	if p.decode != nil {
		var r Record
		if json.Unmarshal(line, &r) == nil && (r.String("type") != "" || r["payloads"] != nil) {
			p.decode(&p.Output, r)
			return
		}
	}
	if p.plainLine {
		p.Delta("\n")
	}
	p.plainLine = true
	p.Delta(string(line))
}

func (o *Output) Delta(text string) { o.emitDelta(o.stream.Write(text)) }
func (o *Output) emitDelta(text string) {
	if text != "" {
		o.Event(protocol.EventKindMessage, protocol.Delta(text))
		o.turn.WriteString(text)
	}
}

func (o *Output) closeTurn() {
	o.emitDelta(o.stream.Flush())
	if o.turn.Len() != 0 {
		o.last = o.turn.String()
		o.Event(protocol.EventKindMessage, protocol.TurnEnd([]string{o.last}, nil))
		o.turn.Reset()
	}
}
func (o *Output) Text(text string) {
	if text != "" {
		o.closeTurn()
		o.last = text
		o.Event(protocol.EventKindMessage, protocol.Block(text))
	}
}

func (o *Output) Thinking(text string) {
	if text != "" {
		o.Event(protocol.EventKindThinking, protocol.Block(text))
	}
}

func (o *Output) ToolStart(id, name string, args json.RawMessage) {
	if id == "" || o.calls[id] {
		return
	}
	o.closeTurn()
	if o.calls == nil {
		o.calls = make(map[string]bool)
	}
	o.calls[id] = true
	o.Event(protocol.EventKindToolStart, protocol.ToolEventPayload{CallID: id, Name: name, Args: args})
}

func (o *Output) ToolEnd(id, name string, result json.RawMessage, failed bool) {
	if id == "" {
		return
	}
	delete(o.calls, id)
	o.Event(protocol.EventKindToolEnd, protocol.ToolEventPayload{CallID: id, Name: name, Result: result, IsError: failed})
}

func (o *Output) Result(text string) {
	o.closeTurn()
	if o.last == "" {
		o.Text(text)
	}
	o.final = text
}
func (o *Output) Fail(message string) {
	if message == "" {
		message = "CLI reported an error"
	}
	o.failure = message
}
func (o *Output) Abort() { o.aborted = true }

func (p *parser) Finish(e *cliproc.Emitter) {
	p.Emitter = e
	p.closeTurn()
}
func (p *parser) Verdict(e *cliproc.Emitter, waitErr error, stderr string) cliproc.Verdict {
	failure := p.failure
	if failure == "" {
		failure = cliproc.ExitFailure(waitErr, stderr)
	}
	final := p.final
	if final == "" {
		final = p.last
	}
	if failure == "" && !p.aborted {
		e.Event(protocol.EventKindStatus, protocol.Status(protocol.StatusTurnEnd))
	}
	return cliproc.Verdict{FinalText: final, Failure: failure, Cancelled: p.aborted}
}

// MessageEvent translates the assistant/user content-block protocol shared by several CLIs.
func MessageEvent(o *Output, r Record) {
	o.SessionID(r.String("session_id"))
	switch typ := r.String("type"); typ {
	case "assistant", "user":
		var blocks []Record
		if json.Unmarshal(r.Object("message")["content"], &blocks) != nil {
			return
		}
		for _, b := range blocks {
			if typ == "user" {
				if b.String("type") == "tool_result" {
					o.ToolEnd(b.String("tool_use_id"), "", b["content"], b.True("is_error"))
				}
				continue
			}
			switch b.String("type") {
			case "text":
				o.Text(b.String("text"))
			case "thinking":
				o.Thinking(b.String("thinking"))
			case "tool_use":
				o.ToolStart(b.String("id"), b.String("name"), b["input"])
			}
		}
	case "result":
		if r.True("is_error") || strings.HasPrefix(r.String("subtype"), "error") {
			diagnostic := r.String("error")
			if diagnostic == "" {
				diagnostic = r.String("result")
			}
			o.Fail(diagnostic)
		} else {
			o.Result(r.String("result"))
		}
	case "error":
		o.Fail(r.String("message"))
	}
}
