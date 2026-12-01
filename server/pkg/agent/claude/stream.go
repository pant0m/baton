package claude

import (
	"encoding/json"
	"math"
	"slices"
	"strings"

	"baton/server/pkg/agent/internal/cliproc"
	"baton/server/pkg/protocol"
)

type record struct {
	Type         string                `json:"type"`
	Subtype      string                `json:"subtype"`
	UUID         string                `json:"uuid"`
	IsReplay     bool                  `json:"isReplay"`
	Response     json.RawMessage       `json:"response"` // Decoded only for control responses.
	SessionID    string                `json:"session_id"`
	Model        string                `json:"model"`
	Message      *message              `json:"message"`
	IsError      bool                  `json:"is_error"`
	Result       *string               `json:"result"`
	Errors       []string              `json:"errors"`
	Usage        *tokenUsage           `json:"usage"`
	TotalCostUSD *float64              `json:"total_cost_usd"`
	ModelUsage   map[string]modelUsage `json:"modelUsage"`
}

type controlResponse struct {
	Subtype   string `json:"subtype"`
	RequestID string `json:"request_id"`
	Response  *struct {
		Cancelled *bool `json:"cancelled"`
	} `json:"response"`
}

type message struct {
	Model   string  `json:"model"`
	Content []block `json:"content"`
}

type block struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	Thinking  string          `json:"thinking"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	IsError   bool            `json:"is_error"`
	Content   json.RawMessage `json:"content"`
}

type tokenUsage struct {
	InputTokens              int64 `json:"input_tokens"`
	OutputTokens             int64 `json:"output_tokens"`
	CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
	CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
}

type modelUsage struct {
	InputTokens              int64    `json:"inputTokens"`
	OutputTokens             int64    `json:"outputTokens"`
	CacheReadInputTokens     int64    `json:"cacheReadInputTokens"`
	CacheCreationInputTokens int64    `json:"cacheCreationInputTokens"`
	CostUSD                  *float64 `json:"costUSD"`
}

type steerObserver interface {
	replayed(id string)
	turnEnded()
	withdrawalAnswered(requestID string, answer withdrawal)
}

type usageBaseline struct {
	models map[string]modelUsage
	cost   float64
}

func (b *usageBaseline) clone() *usageBaseline {
	if b == nil {
		return nil
	}
	cp := &usageBaseline{
		models: make(map[string]modelUsage, len(b.models)),
		cost:   b.cost,
	}
	for k, v := range b.models {
		if v.CostUSD != nil {
			c := *v.CostUSD
			v.CostUSD = &c
		}
		cp.models[k] = v
	}
	return cp
}

func (b *usageBaseline) advance(r *record) {
	if b == nil || r == nil {
		return
	}
	if b.models == nil {
		b.models = make(map[string]modelUsage)
	}
	for k, v := range r.ModelUsage {
		if v.CostUSD != nil {
			c := *v.CostUSD
			v.CostUSD = &c
		}
		b.models[k] = v
	}
	if r.TotalCostUSD != nil && *r.TotalCostUSD > b.cost {
		b.cost = *r.TotalCostUSD
	}
}

// parser turns stream-json (or the single json result) into agent events.
type parser struct {
	model     string
	lastText  string
	result    *record
	fallback  string // A bare JSON object, accepted only for drafts.
	acceptRaw bool
	steer     steerObserver  // Set in stream-json input mode.
	baseline  *usageBaseline // Prior cumulative process usage on warm turns.
	turns     tokenUsage     // Per-turn usage summed over results that carry no per-model totals.
}

func (p *parser) Line(e *cliproc.Emitter, line []byte) {
	var r record
	if json.Unmarshal(line, &r) != nil {
		return
	}
	if r.SessionID != "" {
		e.SessionID(r.SessionID)
	}
	switch r.Type {
	case "system":
		if r.Model != "" {
			p.model = r.Model
		}
	case "assistant":
		if r.Message == nil {
			return
		}
		if r.Message.Model != "" {
			p.model = r.Message.Model
		}
		var text strings.Builder
		for _, b := range r.Message.Content {
			switch b.Type {
			case "thinking":
				if b.Thinking != "" {
					e.Event(protocol.EventKindThinking, protocol.Block(b.Thinking))
				}
			case "text":
				if b.Text != "" {
					text.WriteString(b.Text)
					e.Event(protocol.EventKindMessage, protocol.Block(b.Text))
				}
			case "tool_use":
				e.Event(protocol.EventKindToolStart, protocol.ToolEventPayload{CallID: b.ID, Name: b.Name, Args: protocol.RawJSON(b.Input)})
			}
		}
		if text.Len() != 0 {
			p.lastText = text.String()
		}
	case "user":
		if r.IsReplay {
			if p.steer != nil {
				p.steer.replayed(r.UUID)
			}
			return
		}
		if r.Message == nil {
			return
		}
		for _, b := range r.Message.Content {
			if b.Type == "tool_result" {
				e.Event(protocol.EventKindToolEnd, protocol.ToolEventPayload{
					CallID: b.ToolUseID, IsError: b.IsError, Result: protocol.RawJSON(toolOutput(b.Content)),
				})
			}
		}
	case "result":
		p.result = &r
		p.reportUsage(e, &r)
		e.Event(protocol.EventKindStatus, protocol.StatusPayload{Phase: protocol.StatusTurnEnd, Subtype: r.Subtype, IsError: r.IsError})
		if p.steer != nil {
			p.steer.turnEnded()
		}
	case "control_response":
		var response controlResponse
		if p.steer != nil && json.Unmarshal(r.Response, &response) == nil {
			p.steer.withdrawalAnswered(response.RequestID, response.withdrawal())
		}
	case "":
		if p.acceptRaw {
			p.fallback = string(line)
		}
	}
}

func (c controlResponse) withdrawal() withdrawal {
	switch {
	case c.Subtype != "success" || c.Response == nil || c.Response.Cancelled == nil:
		return refused
	case *c.Response.Cancelled:
		return withdrawn
	default:
		return alreadyTaken
	}
}

// toolOutput flattens tool result content blocks to text where possible.
func toolOutput(raw json.RawMessage) any {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var blocks []struct{ Type, Text string }
	if json.Unmarshal(raw, &blocks) == nil {
		var out strings.Builder
		for _, b := range blocks {
			if b.Type == "text" {
				out.WriteString(b.Text)
			}
		}
		return out.String()
	}
	return protocol.RawJSON(raw)
}

func (p *parser) reportUsage(e *cliproc.Emitter, r *record) {
	if len(r.ModelUsage) > 0 {
		models := make([]string, 0, len(r.ModelUsage))
		for model := range r.ModelUsage {
			models = append(models, model)
		}
		slices.Sort(models)
		for _, model := range models {
			u := r.ModelUsage[model]
			inTok := u.InputTokens
			outTok := u.OutputTokens
			crTok := u.CacheReadInputTokens
			cwTok := u.CacheCreationInputTokens
			cost := u.CostUSD
			if p.baseline != nil {
				if base, ok := p.baseline.models[model]; ok {
					inTok = max(0, inTok-base.InputTokens)
					outTok = max(0, outTok-base.OutputTokens)
					crTok = max(0, crTok-base.CacheReadInputTokens)
					cwTok = max(0, cwTok-base.CacheCreationInputTokens)
					if cost != nil && base.CostUSD != nil {
						delta := math.Round(max(0, *cost-*base.CostUSD)*1e9) / 1e9
						cost = &delta
					}
				}
			}
			e.Usage(snapshot(model, inTok, outTok, crTok, cwTok, cost))
		}
		return
	}
	if r.Usage == nil && r.TotalCostUSD == nil {
		return
	}
	// total_cost_usd is already cumulative for the process; token counts are per turn.
	if r.Usage != nil {
		p.turns.InputTokens += r.Usage.InputTokens
		p.turns.OutputTokens += r.Usage.OutputTokens
		p.turns.CacheReadInputTokens += r.Usage.CacheReadInputTokens
		p.turns.CacheCreationInputTokens += r.Usage.CacheCreationInputTokens
	}
	u := p.turns
	model := p.model
	if model == "" {
		model = "default"
	}
	cost := r.TotalCostUSD
	if cost != nil && p.baseline != nil && p.baseline.cost > 0 {
		delta := math.Round(max(0, *cost-p.baseline.cost)*1e9) / 1e9
		cost = &delta
	}
	e.Usage(snapshot(model, u.InputTokens, u.OutputTokens, u.CacheReadInputTokens, u.CacheCreationInputTokens, cost))
}

func snapshot(model string, input, output, cacheRead, cacheWrite int64, cost *float64) protocol.UsageSnapshot {
	input, output, cacheRead, cacheWrite = max(0, input), max(0, output), max(0, cacheRead), max(0, cacheWrite)
	s := protocol.UsageSnapshot{
		Provider: "anthropic", Model: model,
		InputTokens: input, OutputTokens: output, CacheReadTokens: cacheRead, CacheWriteTokens: cacheWrite,
		TotalTokens: input + output + cacheRead + cacheWrite,
	}
	if cost != nil && *cost >= 0 {
		value := *cost
		s.CostUSD = &value
	}
	return s
}

func (p *parser) Verdict(_ *cliproc.Emitter, waitErr error, stderr string) cliproc.Verdict {
	r := p.result
	if r == nil {
		if p.acceptRaw && p.fallback != "" && waitErr == nil {
			return cliproc.Verdict{FinalText: p.fallback}
		}
		if failure := cliproc.ExitFailure(waitErr, stderr); failure != "" {
			return cliproc.Verdict{Failure: failure}
		}
		return cliproc.Verdict{Failure: "Claude output ended without a result"}
	}
	if r.IsError || (r.Subtype != "" && r.Subtype != "success") {
		failure := strings.Join(r.Errors, "; ")
		if failure == "" && r.Result != nil {
			failure = *r.Result
		}
		if failure == "" {
			failure = "Claude run ended with " + r.Subtype
		}
		return cliproc.Verdict{Failure: failure}
	}
	if failure := cliproc.ExitFailure(waitErr, stderr); failure != "" {
		return cliproc.Verdict{Failure: failure}
	}
	final := p.lastText
	if r.Result != nil && *r.Result != "" {
		final = *r.Result
	}
	return cliproc.Verdict{FinalText: final}
}
