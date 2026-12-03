package codex

import (
	"baton/server/pkg/agent"
	"encoding/json"

	"baton/server/pkg/agent/internal/cliproc"
	"baton/server/pkg/protocol"
)

type record struct {
	Type     string          `json:"type"`
	ThreadID string          `json:"thread_id"`
	Item     *item           `json:"item"`
	Usage    *turnUsage      `json:"usage"`
	Message  string          `json:"message"`
	Error    json.RawMessage `json:"error"`
}

type item struct {
	ID               string          `json:"id"`
	Type             string          `json:"type"`
	Text             string          `json:"text"`
	Status           string          `json:"status"`
	Command          string          `json:"command"`
	AggregatedOutput string          `json:"aggregated_output"`
	ExitCode         *int            `json:"exit_code"`
	Server           string          `json:"server"`
	Tool             string          `json:"tool"`
	Arguments        json.RawMessage `json:"arguments"`
	Result           json.RawMessage `json:"result"`
	Error            json.RawMessage `json:"error"`
	Changes          json.RawMessage `json:"changes"`
	Query            string          `json:"query"`
}

type turnUsage struct {
	InputTokens       int64 `json:"input_tokens"`
	CachedInputTokens int64 `json:"cached_input_tokens"`
	OutputTokens      int64 `json:"output_tokens"`
}

type parser struct {
	model     string
	final     string
	started   map[string]bool
	completed bool
	failure   string
	errored   string
	totals    [3]int64 // uncached input, cached input, output
}

func (p *parser) Line(e *cliproc.Emitter, line []byte) {
	var r record
	if json.Unmarshal(line, &r) != nil {
		return
	}
	switch r.Type {
	case "thread.started":
		e.SessionID(r.ThreadID)
	case "turn.started":
		p.completed = false
	case "item.started", "item.updated", "item.completed":
		if r.Item != nil {
			p.item(e, r.Type, r.Item)
		}
	case "turn.completed":
		p.completed, p.errored = true, ""
		if r.Usage != nil {
			cached := max(0, min(r.Usage.CachedInputTokens, r.Usage.InputTokens))
			p.totals[0] += max(0, r.Usage.InputTokens-cached)
			p.totals[1] += cached
			p.totals[2] += max(0, r.Usage.OutputTokens)
			model := p.model
			if model == "" {
				model = "default"
			}
			e.Usage(protocol.UsageSnapshot{
				Provider: "openai", Model: model,
				InputTokens: p.totals[0], CacheReadTokens: p.totals[1], OutputTokens: p.totals[2],
				TotalTokens: p.totals[0] + p.totals[1] + p.totals[2],
			})
		}
		e.Event(protocol.EventKindStatus, protocol.Status(protocol.StatusTurnEnd))
	case "turn.failed":
		msg := errorText(r.Error, r.Message)
		if msg != "" && (p.errored == "" || agent.ClassifyFailureCode(p.errored) == "" || agent.ClassifyFailureCode(msg) != "") {
			p.failure = msg
		} else if p.errored != "" {
			p.failure = p.errored
		} else {
			p.failure = "Codex turn failed"
		}
		e.Event(protocol.EventKindStatus, protocol.StatusPayload{Phase: protocol.StatusTurnEnd, Subtype: "failed", IsError: true})
	case "error":
		msg := errorText(r.Error, r.Message)
		if msg == "" {
			msg = "Codex reported an error"
		}
		if p.errored == "" || agent.ClassifyFailureCode(p.errored) == "" || agent.ClassifyFailureCode(msg) != "" {
			p.errored = msg
		}
	}
}

func errorText(raw json.RawMessage, fallback string) string {
	var detail struct {
		agent.ProviderError
		Info       json.RawMessage `json:"codexErrorInfo"`
		HTTPStatus int             `json:"httpStatusCode"`
	}
	if json.Unmarshal(raw, &detail) == nil {
		nested := detail.ProviderError
		if nested.StatusCode == 0 {
			nested.StatusCode = detail.HTTPStatus
		}
		if len(detail.Info) > 0 && nested.Code == "" {
			var variants map[string]struct {
				HTTPStatus int `json:"httpStatusCode"`
			}
			if json.Unmarshal(detail.Info, &variants) == nil && len(variants) == 1 {
				for variant, reason := range variants {
					nested.Code = variant
					if nested.StatusCode == 0 {
						nested.StatusCode = reason.HTTPStatus
					}
				}
			} else {
				_ = json.Unmarshal(detail.Info, &nested.Code)
			}
		}
		if nested.Type != "" || nested.Code != "" || nested.Status != 0 || nested.StatusCode != 0 {
			if nested.Message == "" {
				nested.Message = fallback
			}
			encoded, _ := json.Marshal(nested)
			return string(encoded)
		}
		if nested.Message != "" {
			return nested.Message
		}
	}
	var text string
	if json.Unmarshal(raw, &text) == nil && text != "" {
		return text
	}
	return fallback
}

func (p *parser) item(e *cliproc.Emitter, phase string, it *item) {
	switch it.Type {
	case "reasoning":
		if phase == "item.completed" && it.Text != "" {
			e.Event(protocol.EventKindThinking, protocol.Block(it.Text))
		}
	case "agent_message":
		if phase == "item.completed" && it.Text != "" {
			p.final = it.Text
			e.Event(protocol.EventKindMessage, protocol.Block(it.Text))
		}
	case "command_execution", "mcp_tool_call", "file_change", "web_search":
		if phase == "item.updated" {
			return
		}
		if p.started == nil {
			p.started = make(map[string]bool)
		}
		if !p.started[it.ID] {
			p.started[it.ID] = true
			e.Event(protocol.EventKindToolStart, protocol.ToolEventPayload{CallID: it.ID, Name: toolName(it), Args: protocol.RawJSON(toolInput(it))})
		}
		if phase == "item.completed" {
			delete(p.started, it.ID)
			e.Event(protocol.EventKindToolEnd, protocol.ToolEventPayload{
				CallID: it.ID, Name: toolName(it), IsError: toolFailed(it), Result: protocol.RawJSON(toolOutput(it)),
			})
		}
	}
}

func toolName(it *item) string {
	if it.Type == "mcp_tool_call" && it.Server != "" && it.Tool != "" {
		return it.Server + "." + it.Tool
	}
	return it.Type
}

func raw(value json.RawMessage) json.RawMessage {
	if len(value) == 0 {
		return json.RawMessage("null")
	}
	return value
}

func toolInput(it *item) any {
	switch it.Type {
	case "command_execution":
		return map[string]any{"command": it.Command}
	case "mcp_tool_call":
		return map[string]any{"server": it.Server, "tool": it.Tool, "arguments": raw(it.Arguments)}
	case "file_change":
		return map[string]any{"changes": raw(it.Changes)}
	default:
		return map[string]any{"query": it.Query}
	}
}

func toolOutput(it *item) any {
	switch it.Type {
	case "command_execution":
		out := map[string]any{"output": it.AggregatedOutput}
		if it.ExitCode != nil {
			out["exit_code"] = *it.ExitCode
		}
		return out
	case "mcp_tool_call":
		return map[string]any{"result": raw(it.Result), "error": raw(it.Error)}
	case "file_change":
		return map[string]any{"changes": raw(it.Changes), "status": it.Status}
	default:
		return map[string]any{"query": it.Query}
	}
}

func toolFailed(it *item) bool {
	if it.Status == "failed" || it.Status == "declined" {
		return true
	}
	if it.ExitCode != nil && *it.ExitCode != 0 {
		return true
	}
	return len(it.Error) != 0 && string(it.Error) != "null"
}

func (p *parser) Verdict(_ *cliproc.Emitter, waitErr error, stderr string) cliproc.Verdict {
	switch {
	case p.failure != "":
		return cliproc.Verdict{Failure: p.failure}
	case p.errored != "":
		return cliproc.Verdict{Failure: p.errored}
	}
	if failure := cliproc.ExitFailure(waitErr, stderr); failure != "" {
		return cliproc.Verdict{Failure: failure}
	}
	if !p.completed {
		return cliproc.Verdict{Failure: "Codex output ended before the turn completed"}
	}
	return cliproc.Verdict{FinalText: p.final}
}
