package agent

import (
	"encoding/json"
	"strings"

	"baton/server/pkg/protocol"
)

// RedactEvent marshals a run event payload with every credential removed.
// Canonical protocol payloads keep their field names and type and phase
// values, so a secret that happens to spell "text" or "delta" cannot break
// the event contract; their free text and tool values are redacted. Any other
// payload has every key and string value redacted.
func (r *Redactor) RedactEvent(payload any) (json.RawMessage, error) {
	text := func(s string) string { return r.RedactString(strings.ReplaceAll(s, "\x00", "")) }
	texts := func(values []string) []string {
		out := make([]string, len(values))
		for i, value := range values {
			out[i] = text(value)
		}
		return out
	}
	raw := func(value json.RawMessage) (json.RawMessage, error) {
		if len(value) == 0 {
			return nil, nil
		}
		return r.RedactJSON(value)
	}
	var err error
	switch p := payload.(type) {
	case protocol.DeltaPayload:
		p.Delta = text(p.Delta)
		return json.Marshal(p)
	case protocol.BlockPayload:
		p.Text = text(p.Text)
		return json.Marshal(p)
	case protocol.TurnEndPayload:
		p.Texts, p.Thinkings, p.Error = texts(p.Texts), texts(p.Thinkings), text(p.Error)
		unsupported := make([]json.RawMessage, 0, len(p.Unsupported))
		for _, block := range p.Unsupported {
			redacted, err := raw(block)
			if err != nil {
				return nil, err
			}
			unsupported = append(unsupported, redacted)
		}
		if len(unsupported) == 0 {
			unsupported = nil
		}
		p.Unsupported = unsupported
		return json.Marshal(p)
	case protocol.ToolEventPayload:
		p.CallID, p.Name = text(p.CallID), text(p.Name)
		if p.Args, err = raw(p.Args); err != nil {
			return nil, err
		}
		if p.Result, err = raw(p.Result); err != nil {
			return nil, err
		}
		return json.Marshal(p)
	case protocol.StatusPayload:
		p.Subtype = text(p.Subtype)
		return json.Marshal(p)
	case protocol.ErrorPayload:
		p.Message, p.Code = text(p.Message), text(p.Code)
		return json.Marshal(p)
	}
	return r.RedactJSON(payload)
}
