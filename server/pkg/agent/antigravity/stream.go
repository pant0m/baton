package antigravity

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"

	"baton/server/pkg/agent"
	"baton/server/pkg/agent/internal/cliproc"
	"baton/server/pkg/protocol"
)

type envelope struct {
	Event          string         `json:"event"`
	ConversationID string         `json:"conversation_id"`
	Init           *initPayload   `json:"init"`
	StepUpdate     *stepPayload   `json:"step_update"`
	Result         *resultPayload `json:"result"`
	Error          string         `json:"error"`
}

type initPayload struct {
	Model string `json:"model"`
}

type stepPayload struct {
	ConversationID string        `json:"conversation_id"`
	StepIndex      int           `json:"step_index"`
	State          string        `json:"state"`
	StepType       string        `json:"step_type"`
	TextDelta      string        `json:"text_delta"`
	ThinkingDelta  string        `json:"thinking_delta"`
	ThoughtDelta   string        `json:"thought_delta"`
	Text           string        `json:"text"`
	Thinking       string        `json:"thinking"`
	ToolName       string        `json:"tool_name"`
	ToolInfo       *toolPayload  `json:"tool_info"`
	Usage          *usagePayload `json:"usage"`
}

type toolPayload struct {
	ID         string          `json:"id"`
	CallID     string          `json:"call_id"`
	Name       string          `json:"name"`
	Parameters json.RawMessage `json:"parameters"`
	Output     string          `json:"output"`
	Error      string          `json:"error"`
	IsError    bool            `json:"is_error"`
}

type resultPayload struct {
	ConversationID string        `json:"conversation_id"`
	Status         string        `json:"status"`
	Response       string        `json:"response"`
	Error          string        `json:"error"`
	FinishedReason string        `json:"finished_reason"`
	Usage          *usagePayload `json:"usage"`
}

type usagePayload struct {
	InputTokens     int64 `json:"input_tokens"`
	OutputTokens    int64 `json:"output_tokens"`
	ThinkingTokens  int64 `json:"thinking_tokens"`
	CacheReadTokens int64 `json:"cache_read_tokens"`
	TotalTokens     int64 `json:"total_tokens"`
}

type parser struct {
	model            string
	sessionDir       string
	resumedSessionID string
	draft            bool
	pendingBaseline  *pendingUsageBaseline
	textDelta        *agent.StreamRedactor
	thinkDelta       *agent.StreamRedactor
	turn             strings.Builder
	last             string
	final            string
	failure          string
	ended            bool
	startedTools     map[string]bool
}

func (p *parser) Line(e *cliproc.Emitter, line []byte) {
	var env envelope
	if json.Unmarshal(line, &env) != nil || env.Event == "" {
		return
	}
	if env.ConversationID != "" {
		e.SessionID(env.ConversationID)
	}
	if p.ended {
		return
	}

	switch env.Event {
	case "init":
		if env.Init != nil && strings.TrimSpace(env.Init.Model) != "" {
			p.model = strings.TrimSpace(env.Init.Model)
		}
	case "step_update":
		if env.StepUpdate != nil {
			p.handleStep(e, env.StepUpdate)
		}
	case "result":
		if env.Result != nil {
			p.handleResult(e, env.Result)
		}
	case "error":
		p.flushAll(e)
		if msg := strings.TrimSpace(env.Error); msg != "" {
			p.failure = msg
		} else {
			p.failure = "Antigravity reported an error"
		}
	}
}

func (p *parser) handleStep(e *cliproc.Emitter, step *stepPayload) {
	if step.ConversationID != "" {
		e.SessionID(step.ConversationID)
	}
	state := strings.ToUpper(strings.TrimSpace(step.State))

	switch step.StepType {
	case "user_input":
		return
	case "thinking", "thought":
		p.closeTextTurn(e)
		if d := firstNonEmpty(step.ThinkingDelta, step.ThoughtDelta, step.TextDelta); d != "" {
			p.writeThinking(e, d)
		} else if t := firstNonEmpty(step.Thinking, step.Text); t != "" {
			p.flushThinking(e)
			e.Event(protocol.EventKindThinking, protocol.Block(cleanText(t)))
		}
		if state == "DONE" {
			p.flushThinking(e)
		}
	case "agent_response":
		if d := firstNonEmpty(step.ThinkingDelta, step.ThoughtDelta); d != "" {
			p.writeThinking(e, d)
		} else if step.Thinking != "" {
			p.flushThinking(e)
			e.Event(protocol.EventKindThinking, protocol.Block(cleanText(step.Thinking)))
		}
		if step.TextDelta != "" {
			p.flushThinking(e)
			p.writeText(e, step.TextDelta)
		} else if step.Text != "" && p.turn.Len() == 0 {
			p.flushThinking(e)
			p.writeText(e, step.Text)
		}
		if state == "DONE" {
			p.flushThinking(e)
			p.closeTextTurn(e)
		}
	case "tool":
		p.flushThinking(e)
		p.closeTextTurn(e)
		p.handleToolStep(e, step, state)
	}
}

func (p *parser) handleToolStep(e *cliproc.Emitter, step *stepPayload, state string) {
	info := step.ToolInfo
	name := strings.TrimSpace(step.ToolName)
	var callID string
	var params json.RawMessage
	var output, errMsg string
	var isError bool

	if info != nil {
		if name == "" {
			name = strings.TrimSpace(info.Name)
		}
		callID = firstNonEmpty(strings.TrimSpace(info.CallID), strings.TrimSpace(info.ID))
		params = info.Parameters
		output = info.Output
		errMsg = info.Error
		isError = info.IsError
	}
	if callID == "" {
		callID = fmt.Sprintf("step-%d", step.StepIndex)
	}
	if name == "" {
		name = "tool"
	}

	switch state {
	case "DONE", "ERROR", "FAILED", "CANCELLED", "CANCELED":
		if !p.startedTools[callID] {
			p.markToolStarted(callID)
			e.Event(protocol.EventKindToolStart, protocol.ToolEventPayload{
				CallID: callID,
				Name:   name,
				Args:   protocol.RawJSON(params),
			})
		}
		delete(p.startedTools, callID)
		resultText := output
		if resultText == "" {
			resultText = errMsg
		}
		failed := state != "DONE" || isError || strings.TrimSpace(errMsg) != ""
		e.Event(protocol.EventKindToolEnd, protocol.ToolEventPayload{
			CallID:  callID,
			Name:    name,
			Result:  protocol.RawJSON(resultText),
			IsError: failed,
		})
	default:
		if !p.startedTools[callID] {
			p.markToolStarted(callID)
			e.Event(protocol.EventKindToolStart, protocol.ToolEventPayload{
				CallID: callID,
				Name:   name,
				Args:   protocol.RawJSON(params),
			})
		}
	}
}

func (p *parser) markToolStarted(callID string) {
	if p.startedTools == nil {
		p.startedTools = make(map[string]bool)
	}
	p.startedTools[callID] = true
}

func (p *parser) handleResult(e *cliproc.Emitter, res *resultPayload) {
	p.flushThinking(e)
	p.closeTextTurn(e)
	if res.ConversationID != "" {
		e.SessionID(res.ConversationID)
	}
	p.emitUsage(e, res.Usage)

	status := strings.ToUpper(strings.TrimSpace(res.Status))
	failed := p.failure != "" || status == "ERROR" || status == "FAILED" || strings.TrimSpace(res.Error) != "" || strings.EqualFold(res.FinishedReason, "error")
	if failed {
		if msg := strings.TrimSpace(res.Error); msg != "" {
			p.failure = msg
		} else if p.failure == "" {
			p.failure = "Antigravity reported an error"
		}
		return
	}

	response := cleanText(res.Response)
	if p.last == "" && response != "" {
		p.last = response
		e.Event(protocol.EventKindMessage, protocol.Block(response))
	}
	if response != "" {
		p.final = response
	} else {
		p.final = p.last
	}
	p.ended = true
	e.Event(protocol.EventKindStatus, protocol.Status(protocol.StatusTurnEnd))
}

func (p *parser) emitUsage(e *cliproc.Emitter, u *usagePayload) {
	if u == nil {
		return
	}
	input := max(0, u.InputTokens)
	output := max(0, u.OutputTokens)
	cacheRead := max(0, u.CacheReadTokens)
	total := max(u.TotalTokens, input+output+cacheRead)
	if total == 0 {
		return
	}
	cumulative := usageTotals{
		InputTokens:     input,
		OutputTokens:    output,
		CacheReadTokens: cacheRead,
		TotalTokens:     total,
	}
	turnUsage := cumulative
	if !p.draft {
		resumedID := e.Redact(strings.TrimSpace(p.resumedSessionID))
		effectiveConvID := firstNonEmpty(e.CurrentSessionID(), resumedID)
		var persistable bool
		var err error
		turnUsage, persistable, err = computeTurnUsageDelta(p.sessionDir, resumedID, effectiveConvID, cumulative)
		if err != nil {
			slog.Warn("antigravity usage baseline load failed", "error", e.Redact(err.Error()))
		} else if persistable {
			p.pendingBaseline.record(p.sessionDir, effectiveConvID, cumulative, e.Redactor())
		}
	}
	if turnUsage.TotalTokens == 0 {
		return
	}
	model := p.model
	if model == "" {
		model = "default"
	}
	e.Usage(protocol.UsageSnapshot{
		Provider:        provider,
		Model:           model,
		InputTokens:     turnUsage.InputTokens,
		OutputTokens:    turnUsage.OutputTokens,
		CacheReadTokens: turnUsage.CacheReadTokens,
		TotalTokens:     turnUsage.TotalTokens,
	})
}

func (p *parser) writeText(e *cliproc.Emitter, text string) {
	text = cleanText(text)
	if text == "" {
		return
	}
	if chunk := p.textDelta.Write(text); chunk != "" {
		e.Event(protocol.EventKindMessage, protocol.Delta(chunk))
		p.turn.WriteString(chunk)
	}
}

func (p *parser) closeTextTurn(e *cliproc.Emitter) {
	if chunk := p.textDelta.Flush(); chunk != "" {
		e.Event(protocol.EventKindMessage, protocol.Delta(chunk))
		p.turn.WriteString(chunk)
	}
	if p.turn.Len() != 0 {
		p.last = p.turn.String()
		e.Event(protocol.EventKindMessage, protocol.TurnEnd([]string{p.last}, nil))
		p.turn.Reset()
	}
}

func (p *parser) writeThinking(e *cliproc.Emitter, text string) {
	text = cleanText(text)
	if text == "" {
		return
	}
	if chunk := p.thinkDelta.Write(text); chunk != "" {
		e.Event(protocol.EventKindThinking, protocol.Delta(chunk))
	}
}

func (p *parser) flushThinking(e *cliproc.Emitter) {
	if chunk := p.thinkDelta.Flush(); chunk != "" {
		e.Event(protocol.EventKindThinking, protocol.Delta(chunk))
	}
}

func (p *parser) flushAll(e *cliproc.Emitter) {
	p.flushThinking(e)
	p.closeTextTurn(e)
}

func (p *parser) Finish(e *cliproc.Emitter) {
	p.flushAll(e)
}

func (p *parser) Verdict(_ *cliproc.Emitter, waitErr error, stderr string) cliproc.Verdict {
	if p.failure != "" {
		return cliproc.Verdict{FinalText: p.finalText(), Failure: p.failure}
	}
	if p.ended {
		return cliproc.Verdict{FinalText: p.finalText()}
	}
	if failure := cliproc.ExitFailure(waitErr, stderr); failure != "" {
		return cliproc.Verdict{FinalText: p.finalText(), Failure: failure}
	}
	return cliproc.Verdict{Failure: "Antigravity output ended before the turn completed"}
}

func (p *parser) finalText() string {
	if p.final != "" {
		return p.final
	}
	return p.last
}

func cleanText(s string) string {
	return strings.ReplaceAll(s, "\x00", "")
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
