package agent

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"baton/server/pkg/protocol"
)

const encodedTestSecret = "sk-live-0123456789abcdef"

func wrap(s string, width int) string {
	var lines []string
	for len(s) > width {
		lines = append(lines, s[:width])
		s = s[width:]
	}
	return strings.Join(append(lines, s), "\n")
}

func blockText(t *testing.T, raw json.RawMessage) string {
	t.Helper()
	var block protocol.BlockPayload
	if err := json.Unmarshal(raw, &block); err != nil {
		t.Fatal(err)
	}
	return block.Text
}

func TestRedactEventMasksWrappedBase64HoldingASecret(t *testing.T) {
	r := NewRedactor(encodedTestSecret)
	config := "# generated\nexport PROVIDER_KEY=" + encodedTestSecret + "\nexport REGION=eu-west-1\n"
	encoded := wrap(base64.StdEncoding.EncodeToString([]byte(config)), 20)
	raw, err := r.RedactEvent(protocol.Block("config follows:\n" + encoded + "\n-- end"))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := blockText(t, raw), "config follows:\n[REDACTED]\n-- end"; got != want {
		t.Fatalf("text = %q, want %q", got, want)
	}
}

func TestRedactEventMasksTruncatedURLSafeBase64HoldingASecret(t *testing.T) {
	r := NewRedactor(encodedTestSecret)
	encoded := base64.URLEncoding.EncodeToString([]byte(`{"session":"abc","api_key":"` + encodedTestSecret + `","scopes":["read","write"]}`))
	// The output was cut on both sides, so the run is unaligned and unpadded.
	truncated := encoded[3 : len(encoded)-6]
	raw, err := r.RedactRunEvent(protocol.EventKindToolEnd, mustJSON(t, protocol.ToolEventPayload{
		CallID: "call-1", Name: "shell",
		Result: mustJSON(t, map[string]string{"stdout": "token=" + truncated + " done"}),
	}))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), truncated[4:40]) || !strings.Contains(string(raw), `token=[REDACTED] done`) {
		t.Fatalf("tool result kept the encoded secret: %s", raw)
	}
}

func TestRedactEventKeepsBase64WithoutASecret(t *testing.T) {
	r := NewRedactor(encodedTestSecret)
	encoded := wrap(base64.StdEncoding.EncodeToString([]byte(strings.Repeat("harmless payload ", 8))), 32)
	raw, err := r.RedactEvent(protocol.Block(encoded))
	if err != nil {
		t.Fatal(err)
	}
	if got := blockText(t, raw); got != encoded {
		t.Fatalf("text = %q, want it unchanged", got)
	}
}

func TestRedactEventBoundsBase64Decoding(t *testing.T) {
	r := NewRedactor(encodedTestSecret)
	oversized := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("x", maxEncodedPerEvent) + encodedTestSecret))
	hidden := base64.StdEncoding.EncodeToString([]byte("key=" + encodedTestSecret))
	raw, err := r.RedactEvent(protocol.Block(oversized + " " + hidden))
	if err != nil {
		t.Fatal(err)
	}
	// A run longer than the per-event budget is skipped without spending it.
	if got := blockText(t, raw); got != oversized+" [REDACTED]" {
		t.Fatal("an oversized run was decoded or the next run was not")
	}
	// A plain string redaction outside run events does not decode at all.
	if got := r.RedactString(hidden); got != hidden {
		t.Fatalf("RedactString = %q, want it unchanged", got)
	}
}

func mustJSON(t *testing.T, value any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
