package agent_test

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	"baton/server/pkg/agent"
	"baton/server/pkg/protocol"
	"pgregory.net/rapid"
)

func genBatonToken(t *rapid.T, label string) string {
	var raw [20]byte
	for i := range raw {
		raw[i] = rapid.Byte().Draw(t, label)
	}
	prefix := rapid.SampledFrom([]string{"bat_", "bat_run_"}).Draw(t, label+"_prefix")
	return prefix + hex.EncodeToString(raw[:])
}

func TestPBTStreamRedactorChunkingInvarianceAndNoLeak(t *testing.T) {
	t.Parallel()
	rapid.Check(t, func(t *rapid.T) {
		secretCount := rapid.IntRange(1, 5).Draw(t, "secretCount")
		secrets := make([]string, secretCount)
		for i := range secrets {
			secrets[i] = rapid.StringMatching(`[A-Za-z0-9_!@#%^&*+=:-]{4,32}`).Draw(t, "secret")
		}
		tok1 := genBatonToken(t, "tok1")
		tok2 := genBatonToken(t, "tok2")

		segments := rapid.SliceOfN(rapid.OneOf(
			rapid.SampledFrom(secrets),
			rapid.Just(tok1),
			rapid.Just(tok2),
			rapid.StringMatching(`[a-zA-Z0-9 \n\t.,;:/-]{0,20}`),
			rapid.Just("中文内容🚀"),
			rapid.Just("\x00"),
		), 1, 20).Draw(t, "segments")
		full := strings.Join(segments, "")

		redactor := agent.NewRedactor(secrets...)

		// Reference: single-shot StreamRedactor over the entire input.
		refStream := redactor.Stream()
		want := refStream.Write(full) + refStream.Flush()

		// Build an arbitrary valid UTF-8 chunk partition (byte-level splits inside secrets/tokens included).
		var chunks []string
		for pos := 0; pos < len(full); {
			maxStep := min(len(full)-pos, 17)
			step := rapid.IntRange(1, maxStep).Draw(t, "step")
			// Advance to a rune boundary when splitting multi-byte UTF-8 so Write receives UTF-8 chunks.
			for pos+step < len(full) && !utf8.RuneStart(full[pos+step]) {
				step++
			}
			chunks = append(chunks, full[pos:pos+step])
			pos += step
		}

		// 1. StreamRedactor.Write + Flush must be invariant to arbitrary chunking.
		stream := redactor.Stream()
		var gotBuilder strings.Builder
		for _, ch := range chunks {
			gotBuilder.WriteString(stream.Write(ch))
		}
		gotBuilder.WriteString(stream.Flush())
		got := gotBuilder.String()
		if got != want {
			t.Fatalf("chunked StreamRedactor diverged from single-shot:\nfull=%q\nchunks=%q\ngot =%q\nwant=%q", full, chunks, got, want)
		}

		// 2. RedactParts joined must match StreamRedactor exactly.
		gotParts := strings.Join(redactor.RedactParts(chunks), "")
		if gotParts != want {
			t.Fatalf("RedactParts diverged from single-shot:\ngot =%q\nwant=%q", gotParts, want)
		}

		// 3. Zero leakage of any literal secret or Baton token in Stream, Parts, and RedactString.
		redactedSingle := redactor.RedactString(full)
		for _, candidate := range []string{got, gotParts, redactedSingle} {
			for _, sec := range secrets {
				if strings.Contains(candidate, sec) {
					t.Fatalf("secret %q leaked into redacted output %q", sec, candidate)
				}
			}
			if agent.ContainsBatonToken(candidate) {
				t.Fatalf("Baton token leaked into redacted output %q", candidate)
			}
		}

		// 4. Encoded secret forms (base64 >= 20 chars) must be masked by RedactEvent.
		for _, sec := range secrets {
			if len(sec) >= 16 {
				encoded := base64.StdEncoding.EncodeToString([]byte(sec))
				masked, err := redactor.RedactEvent(protocol.Block("prefix " + encoded + " suffix"))
				if err != nil {
					t.Fatalf("RedactEvent: %v", err)
				}
				if strings.Contains(string(masked), encoded) || strings.Contains(string(masked), sec) {
					t.Fatalf("base64-encoded secret %q leaked into %s", encoded, string(masked))
				}
			}
		}
	})
}

func TestPBTRedactJSONNoSecretLeakAndValidJSON(t *testing.T) {
	t.Parallel()
	rapid.Check(t, func(t *rapid.T) {
		secret := rapid.StringMatching(`[A-Za-z0-9_-]{8,24}`).Draw(t, "secret")
		numSecret := rapid.StringMatching(`[1-9][0-9]{7,14}`).Draw(t, "numSecret")
		tok := genBatonToken(t, "json_tok")

		redactor := agent.NewRedactor(secret, numSecret)
		payload := map[string]any{
			"key_" + secret: "val_" + secret + "\x00_tail",
			"token":         tok,
			"nested": []any{
				map[string]any{
					"digits": json.Number(numSecret),
					"plain":  "safe text",
				},
			},
		}

		raw, err := redactor.RedactJSON(payload)
		if err != nil {
			t.Fatalf("RedactJSON: %v", err)
		}
		if !json.Valid(raw) {
			t.Fatalf("RedactJSON produced invalid JSON: %s", string(raw))
		}
		s := string(raw)
		if strings.Contains(s, secret) || strings.Contains(s, numSecret) || agent.ContainsBatonToken(s) {
			t.Fatalf("RedactJSON leaked secret into %s", s)
		}
		if strings.Contains(s, `\u0000`) || strings.ContainsRune(s, 0) {
			t.Fatalf("RedactJSON left NUL byte in %s", s)
		}
	})
}
