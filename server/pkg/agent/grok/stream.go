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
}

func (p *parser) Line(e *cliproc.Emitter, line []byte) {
	var header struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(line, &header) != nil {
		return
	}
	switch header.Type {
	case "available_commands", "usage":
		return
	case "text", "thinking", "tool_call", "tool_call_update", "end":
	default:
		e.Event("other", json.RawMessage(line))
		return
	}
	var r record
	if p.ended || json.Unmarshal(line, &r) != nil {
		return
	}
	switch header.Type {
	case "text", "thinking":
		p.delta.WritePart(strings.ReplaceAll(r.Data, "\x00", ""), func(text string) {
			p.emitDelta(e, header.Type, text)
		})
	case "tool_call":
		p.delta.FlushParts()
		e.Event("tool_start", map[string]any{"id": r.ToolID, "name": r.ToolName, "input": r.RawInput})
	case "tool_call_update":
		p.delta.FlushParts()
		r.emitToolUpdate(e)
	case "end":
		p.delta.FlushParts()
		p.ended = true
		e.SessionID(r.SessionID)
		p.emitUsage(e, r)
	}
}

func (p *parser) emitDelta(e *cliproc.Emitter, eventType, text string) {
	kind, delta := "thinking", "thinking_delta"
	if eventType == "text" {
		kind, delta = "message", "text_delta"
		p.final.WriteString(text)
	}
	e.Event(kind, map[string]any{"type": "message_update", "assistantMessageEvent": map[string]any{
		"type": delta, "contentIndex": 0, "delta": text,
	}})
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
	fields := map[string]any{"tool_use_id": r.ToolID, "output": output}
	switch r.Status {
	case "completed", "failed", "cancelled":
		fields["is_error"] = r.Status != "completed" || raw.TimedOut || (raw.ExitCode != nil && *raw.ExitCode != 0)
		e.Event("tool_end", fields)
	default:
		fields["partial"] = true
		e.Event("tool_update", fields)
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

func (p *parser) Verdict(_ *cliproc.Emitter, waitErr error, stderr string) cliproc.Verdict {
	p.delta.FlushParts()
	if p.ended {
		return cliproc.Verdict{FinalText: p.final.String()}
	}
	if failure := cliproc.ExitFailure(waitErr, stderr); failure != "" {
		return cliproc.Verdict{Failure: failure}
	}
	return cliproc.Verdict{Failure: "Grok output ended before the turn completed"}
}
