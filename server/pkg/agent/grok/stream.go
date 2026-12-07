package grok

import (
	"encoding/json"
	"math"
	"slices"
	"strings"

	"baton/server/pkg/agent"
	"baton/server/pkg/agent/internal/cliproc"
	"baton/server/pkg/protocol"
)

type record struct {
	Data       string                `json:"data"`
	ToolID     string                `json:"toolCallId"`
	ToolName   string                `json:"toolName"`
	Status     string                `json:"status"`
	RawInput   json.RawMessage       `json:"rawInput"`
	RawOutput  json.RawMessage       `json:"rawOutput"`
	Content    []toolContent         `json:"content"`
	SessionID  string                `json:"sessionId"`
	ModelUsage map[string]modelUsage `json:"modelUsage"`
	Usage      *totalUsage           `json:"usage"`
	CostUSD    *float64              `json:"total_cost_usd"`
}

type toolContent struct {
	Content struct {
		Text string `json:"text"`
	} `json:"content"`
}

type modelUsage struct {
	Input  int64    `json:"inputTokens"`
	Output int64    `json:"outputTokens"`
	Read   int64    `json:"cacheReadInputTokens"`
	Write  int64    `json:"cacheCreationInputTokens"`
	Cost   *float64 `json:"costUSD"`
}

type totalUsage struct {
	Input  int64 `json:"input_tokens"`
	Output int64 `json:"output_tokens"`
	Read   int64 `json:"cache_read_input_tokens"`
	Write  int64 `json:"cache_creation_input_tokens"`
	Total  int64 `json:"total_tokens"`
}

type parser struct {
	model string
	final strings.Builder
	delta *agent.StreamRedactor
	ended bool
	// failure is the last error record Grok printed, which names why a turn stopped.
	failure string
}

func (p *parser) Line(e *cliproc.Emitter, line []byte) {
	var header struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(line, &header) != nil {
		return
	}
	if header.Type == "error" {
		p.recordFailure(e, line)
	}
	switch header.Type {
	case "available_commands", "usage":
		return
	case "text", "thinking", "thought", "tool_call", "tool_call_update", "end":
	default:
		e.Event(protocol.EventKindOther, json.RawMessage(line))
		return
	}
	var r record
	if p.ended || json.Unmarshal(line, &r) != nil {
		return
	}
	switch header.Type {
	// Grok streams its reasoning as "thought"; "thinking" is kept for other releases.
	case "text", "thinking", "thought":
		p.delta.WritePart(strings.ReplaceAll(r.Data, "\x00", ""), func(text string) {
			p.emitDelta(e, header.Type, text)
		})
	case "tool_call":
		p.delta.FlushParts()
		e.Event(protocol.EventKindToolStart, protocol.ToolEventPayload{CallID: r.ToolID, Name: r.ToolName, Args: protocol.RawJSON(r.RawInput)})
	case "tool_call_update":
		p.delta.FlushParts()
		r.emitToolUpdate(e)
	case "end":
		p.delta.FlushParts()
		p.ended = true
		e.SessionID(r.SessionID)
		p.emitUsage(e, r)
		e.Event(protocol.EventKindStatus, protocol.Status(protocol.StatusTurnEnd))
	}
}

func (p *parser) emitDelta(e *cliproc.Emitter, eventType, text string) {
	kind := protocol.EventKindThinking
	if eventType == "text" {
		kind = protocol.EventKindMessage
		p.final.WriteString(text)
	}
	e.Event(kind, protocol.Delta(text))
}

func (r record) emitToolUpdate(e *cliproc.Emitter) {
	var raw struct {
		ForPrompt string `json:"output_for_prompt"`
		ExitCode  *int   `json:"exit_code"`
		TimedOut  bool   `json:"timed_out"`
	}
	// Grok also sends terminal bytes in rawOutput.output. The text is already in content.
	_ = json.Unmarshal(r.RawOutput, &raw)
	var text strings.Builder
	for _, block := range r.Content {
		text.WriteString(block.Content.Text)
	}
	output := text.String()
	if output == "" {
		output = raw.ForPrompt
	}
	tool := protocol.ToolEventPayload{CallID: r.ToolID, Name: r.ToolName, Result: protocol.RawJSON(output)}
	switch r.Status {
	case "completed", "failed", "cancelled":
		tool.IsError = r.Status != "completed" || raw.TimedOut || (raw.ExitCode != nil && *raw.ExitCode != 0)
		e.Event(protocol.EventKindToolEnd, tool)
	default:
		tool.Partial = true
		e.Event(protocol.EventKindToolUpdate, tool)
	}
}

func (p *parser) emitUsage(e *cliproc.Emitter, r record) {
	if len(r.ModelUsage) != 0 {
		models := make([]string, 0, len(r.ModelUsage))
		for model := range r.ModelUsage {
			models = append(models, model)
		}
		slices.Sort(models)
		for _, model := range models {
			m := r.ModelUsage[model]
			e.Usage(snapshot(model, m, 0))
		}
		return
	}
	if u := r.Usage; u != nil {
		model := p.model
		if model == "" {
			model = "default"
		}
		e.Usage(snapshot(model, modelUsage{Input: u.Input, Output: u.Output, Read: u.Read, Write: u.Write, Cost: r.CostUSD}, u.Total))
	}
}

func snapshot(model string, m modelUsage, total int64) protocol.UsageSnapshot {
	input, output, read, write := max(0, m.Input), max(0, m.Output), max(0, m.Read), max(0, m.Write)
	return protocol.UsageSnapshot{
		Provider: provider, Model: model, InputTokens: input, OutputTokens: output,
		CacheReadTokens: read, CacheWriteTokens: write, TotalTokens: max(total, input+output+read+write),
		CostUSD: validCost(m.Cost),
	}
}

func validCost(cost *float64) *float64 {
	if cost == nil || *cost < 0 || math.IsNaN(*cost) || math.IsInf(*cost, 0) {
		return nil
	}
	return cost
}

// Finish releases text the delta redactor still holds, also after a cancel.
func (p *parser) Finish(*cliproc.Emitter) { p.delta.FlushParts() }

func (p *parser) Verdict(_ *cliproc.Emitter, waitErr error, stderr string) cliproc.Verdict {
	if p.ended {
		return cliproc.Verdict{FinalText: p.final.String()}
	}
	failure := cliproc.ExitFailure(waitErr, stderr)
	if p.failure != "" {
		failure = strings.TrimSuffix(p.failure+"; "+failure, "; ")
	}
	if failure != "" {
		return cliproc.Verdict{Failure: failure}
	}
	return cliproc.Verdict{Failure: "Grok output ended before the turn completed"}
}

// recordFailure keeps the kind and message of an error record so failure classification sees
// them; the record still reaches the run log as an event.
func (p *parser) recordFailure(e *cliproc.Emitter, line []byte) {
	var record struct {
		Kind    string `json:"error_kind"`
		Message string `json:"message"`
	}
	if json.Unmarshal(line, &record) != nil {
		return
	}
	kind, message := strings.TrimSpace(record.Kind), strings.TrimSpace(record.Message)
	switch {
	case kind != "" && message != "":
		p.failure = e.Redact("Grok error (" + kind + "): " + message)
	case kind != "" || message != "":
		p.failure = e.Redact("Grok error: " + kind + message)
	}
}
