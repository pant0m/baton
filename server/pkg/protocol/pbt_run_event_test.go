package protocol_test

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	"baton/server/pkg/protocol"
	"pgregory.net/rapid"
)

func assertNormalizedDiscriminant(t *rapid.T, n protocol.NormalizedRunEvent) {
	t.Helper()
	nonNil := 0
	if n.Text != nil {
		nonNil++
	}
	if n.Tool != nil {
		nonNil++
	}
	if n.Status != nil {
		nonNil++
	}
	if n.Error != nil {
		nonNil++
	}
	if n.Kind == protocol.EventKindOther {
		if nonNil != 0 {
			t.Fatalf("EventKindOther must have all typed fields nil, got %+v", n)
		}
		return
	}
	if nonNil != 1 {
		t.Fatalf("structured kind %q must have exactly 1 non-nil typed field, got %d (%+v)", n.Kind, nonNil, n)
	}
	switch n.Kind {
	case protocol.EventKindMessage, protocol.EventKindThinking:
		if n.Text == nil {
			t.Fatalf("kind %q missing Text", n.Kind)
		}
		if n.Kind == protocol.EventKindThinking && n.Text.Type == protocol.TextTurnEnd {
			t.Fatalf("thinking event must not decode as turn_end")
		}
	case protocol.EventKindToolStart, protocol.EventKindToolUpdate, protocol.EventKindToolEnd:
		if n.Tool == nil || n.Tool.CallID == "" {
			t.Fatalf("tool kind %q missing valid Tool: %+v", n.Kind, n.Tool)
		}
	case protocol.EventKindStatus:
		if n.Status == nil || n.Status.Phase == "" {
			t.Fatalf("status kind missing Phase: %+v", n.Status)
		}
	case protocol.EventKindError:
		if n.Error == nil || n.Error.Message == "" {
			t.Fatalf("error kind missing Message: %+v", n.Error)
		}
	default:
		t.Fatalf("unexpected normalized kind %q", n.Kind)
	}
}

func TestPBTNormalizeRunEventDiscriminantAndRoundTrip(t *testing.T) {
	t.Parallel()
	rapid.Check(t, func(t *rapid.T) {
		variant := rapid.IntRange(0, 8).Draw(t, "variant")
		var kind string
		var payload any
		switch variant {
		case 0:
			kind = protocol.EventKindMessage
			payload = protocol.Delta(rapid.String().Draw(t, "delta"))
		case 1:
			kind = protocol.EventKindMessage
			payload = protocol.Block(rapid.String().Draw(t, "block"))
		case 2:
			kind = protocol.EventKindMessage
			payload = protocol.TurnEnd(
				rapid.SliceOfN(rapid.String(), 0, 4).Draw(t, "texts"),
				rapid.SliceOfN(rapid.String(), 0, 4).Draw(t, "thinkings"),
			)
		case 3:
			kind = protocol.EventKindThinking
			payload = protocol.Delta(rapid.String().Draw(t, "tdelta"))
		case 4:
			kind = protocol.EventKindThinking
			payload = protocol.Block(rapid.String().Draw(t, "tblock"))
		case 5:
			kind = rapid.SampledFrom([]string{protocol.EventKindToolStart, protocol.EventKindToolUpdate, protocol.EventKindToolEnd}).Draw(t, "toolKind")
			payload = protocol.ToolEventPayload{
				CallID:  rapid.StringMatching(`[a-z0-9_-]{1,16}`).Draw(t, "callID"),
				Name:    rapid.StringMatching(`[a-z_]{1,12}`).Draw(t, "name"),
				Args:    protocol.RawJSON(map[string]any{"x": rapid.Int().Draw(t, "x")}),
				IsError: rapid.Bool().Draw(t, "isError"),
			}
		case 6:
			kind = protocol.EventKindStatus
			payload = protocol.Status(rapid.SampledFrom([]string{protocol.StatusTurnEnd, protocol.StatusSettled, "running"}).Draw(t, "phase"))
		case 7:
			kind = protocol.EventKindError
			payload = protocol.ErrorEvent(rapid.StringMatching(`.{1,40}`).Draw(t, "errMsg"))
		case 8:
			kind = protocol.EventKindOther
			payload = map[string]any{"custom": rapid.String().Draw(t, "custom")}
		}

		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		norm := protocol.NormalizeRunEvent(kind, raw)
		if norm.Kind != kind {
			t.Fatalf("NormalizeRunEvent(%q, %s) kind = %q", kind, string(raw), norm.Kind)
		}
		assertNormalizedDiscriminant(t, norm)
	})

	// Arbitrary/corrupted kinds and bytes must never panic and must maintain the discriminant invariant.
	rapid.Check(t, func(t *rapid.T) {
		kind := rapid.SampledFrom([]string{
			protocol.EventKindMessage, protocol.EventKindThinking,
			protocol.EventKindToolStart, protocol.EventKindToolUpdate, protocol.EventKindToolEnd,
			protocol.EventKindStatus, protocol.EventKindError, protocol.EventKindOther,
			"", "unknown_kind",
		}).Draw(t, "kind")
		raw := rapid.OneOf(
			rapid.SliceOfN(rapid.Byte(), 0, 64),
			rapid.Map(rapid.SampledFrom([]string{
				"{}", "null", "[]", `"str"`, `{"type":"delta"}`, `{"type":"block"}`,
				`{"type":"turn_end"}`, `{"callId":""}`, `{"phase":""}`, `{"message":""}`,
				`{"type":123,"delta":456}`,
			}), func(s string) []byte { return []byte(s) }),
		).Draw(t, "raw")
		norm := protocol.NormalizeRunEvent(kind, json.RawMessage(raw))
		assertNormalizedDiscriminant(t, norm)
	})
}

func TestPBTReconstructAssistantTextDeltaSplitInvariance(t *testing.T) {
	t.Parallel()
	rapid.Check(t, func(t *rapid.T) {
		stepCount := rapid.IntRange(1, 10).Draw(t, "stepCount")
		var unsplit []protocol.RunEventItem
		var resplit []protocol.RunEventItem
		sawTool := false

		for i := range stepCount {
			op := rapid.IntRange(0, 4).Draw(t, "op")
			switch op {
			case 0: // message delta (split into random UTF-8 sub-chunks in resplit)
				s := rapid.StringMatching(`[a-zA-Z0-9 \n.,!?-]{0,24}`).Draw(t, "delta")
				raw, _ := json.Marshal(protocol.Delta(s))
				unsplit = append(unsplit, protocol.RunEventItem{Seq: int64(i + 1), Kind: protocol.EventKindMessage, Payload: raw})
				if s == "" {
					resplit = append(resplit, protocol.RunEventItem{Seq: int64(len(resplit) + 1), Kind: protocol.EventKindMessage, Payload: raw})
				} else {
					for pos := 0; pos < len(s); {
						step := rapid.IntRange(1, max(1, min(len(s)-pos, 5))).Draw(t, "chunk")
						for pos+step < len(s) && !utf8.RuneStart(s[pos+step]) {
							step++
						}
						subRaw, _ := json.Marshal(protocol.Delta(s[pos : pos+step]))
						resplit = append(resplit, protocol.RunEventItem{Seq: int64(len(resplit) + 1), Kind: protocol.EventKindMessage, Payload: subRaw})
						pos += step
					}
				}
			case 1: // message block
				s := rapid.StringMatching(`[a-zA-Z0-9 \n.,!?-]{0,20}`).Draw(t, "block")
				raw, _ := json.Marshal(protocol.Block(s))
				item := protocol.RunEventItem{Seq: int64(i + 1), Kind: protocol.EventKindMessage, Payload: raw}
				unsplit = append(unsplit, item)
				resplit = append(resplit, item)
			case 2: // message turn_end
				texts := rapid.SliceOfN(rapid.StringMatching(`[a-zA-Z0-9 ]{0,12}`), 0, 3).Draw(t, "texts")
				raw, _ := json.Marshal(protocol.TurnEnd(texts, nil))
				item := protocol.RunEventItem{Seq: int64(i + 1), Kind: protocol.EventKindMessage, Payload: raw}
				unsplit = append(unsplit, item)
				resplit = append(resplit, item)
			case 3: // thinking (must not affect assistant text or hadActivity)
				raw, _ := json.Marshal(protocol.Delta("internal thought"))
				item := protocol.RunEventItem{Seq: int64(i + 1), Kind: protocol.EventKindThinking, Payload: raw}
				unsplit = append(unsplit, item)
				resplit = append(resplit, item)
			case 4: // tool_start (must set hadActivity=true)
				sawTool = true
				raw, _ := json.Marshal(protocol.ToolEventPayload{CallID: "c1", Name: "bash"})
				item := protocol.RunEventItem{Seq: int64(i + 1), Kind: protocol.EventKindToolStart, Payload: raw}
				unsplit = append(unsplit, item)
				resplit = append(resplit, item)
			}
		}

		text1, act1 := protocol.ReconstructAssistantText(unsplit)
		text2, act2 := protocol.ReconstructAssistantText(resplit)
		if text1 != text2 || act1 != act2 {
			t.Fatalf("delta re-splitting changed reconstruction:\n(%q, %v) vs (%q, %v)", text1, act1, text2, act2)
		}
		if sawTool && !act1 {
			t.Fatalf("tool event did not mark hadActivity=true")
		}
		if text1 != "" && !act1 {
			t.Fatalf("non-empty text %q had hadActivity=false", text1)
		}
	})

	// TurnEnd must discard preceding trailing deltas of the current turn.
	rapid.Check(t, func(t *rapid.T) {
		stale := rapid.StringMatching(`STALE_[A-Z0-9]{6}`).Draw(t, "stale")
		final := rapid.StringMatching(`FINAL_[A-Z0-9]{6}`).Draw(t, "final")
		dRaw, _ := json.Marshal(protocol.Delta(stale))
		tRaw, _ := json.Marshal(protocol.TurnEnd([]string{final}, nil))
		got, act := protocol.ReconstructAssistantText([]protocol.RunEventItem{
			{Seq: 1, Kind: protocol.EventKindMessage, Payload: dRaw},
			{Seq: 2, Kind: protocol.EventKindMessage, Payload: tRaw},
		})
		if !act || got != final || strings.Contains(got, stale) {
			t.Fatalf("TurnEnd failed to replace trailing delta: got=%q act=%v want=%q", got, act, final)
		}
	})
}
