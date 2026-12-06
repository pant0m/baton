package agent

import (
	"encoding/base64"
	"regexp"
	"strings"
)

const (
	// Shorter runs are mostly ordinary words and identifiers.
	minEncodedRun = 20
	// Characters of base64 decoded per run event; a longer run is skipped.
	maxEncodedPerEvent = 1 << 20
)

// A run of the standard or URL-safe base64 alphabet, possibly wrapped across lines.
var encodedRun = regexp.MustCompile(`[A-Za-z0-9+/_-]+(?:\r?\n[A-Za-z0-9+/_-]+)*={0,2}`)

var encodedNormalizer = strings.NewReplacer("\r", "", "\n", "", "=", "", "-", "+", "_", "/")

// forEvent returns a redactor that also masks base64 runs whose decoded text
// holds a secret, sharing one decoding budget across everything it redacts.
func (r *Redactor) forEvent() *Redactor {
	if r.encodedBudget != nil {
		return r
	}
	event := *r
	budget := maxEncodedPerEvent
	event.encodedBudget = &budget
	return &event
}

func (r *Redactor) maskEncoded(s string) string {
	if r.encodedBudget == nil || len(s) < minEncodedRun {
		return s
	}
	var out strings.Builder
	last := 0
	for _, match := range encodedRun.FindAllStringIndex(s, -1) {
		start := match[0]
		end := start + wrappedLength(s[start:match[1]])
		clean := encodedNormalizer.Replace(s[start:end])
		if len(clean) < minEncodedRun || len(clean) > *r.encodedBudget {
			continue
		}
		*r.encodedBudget -= len(clean)
		if !r.encodesSecret(clean) {
			continue
		}
		out.WriteString(s[last:start])
		out.WriteString(redacted)
		last = end
	}
	if last == 0 && out.Len() == 0 {
		return s
	}
	out.WriteString(s[last:])
	return out.String()
}

// wrappedLength keeps the lines of a match that look like one wrapped
// encoding: lines of one width, where the first may be cut short and the last
// may be shorter. A line after the short last line is other text.
func wrappedLength(run string) int {
	lines := strings.Split(run, "\n")
	if len(lines) == 1 {
		return len(run)
	}
	width := func(i int) int { return len(strings.TrimRight(lines[i], "\r=")) }
	full := max(width(0), width(1))
	length := len(lines[0])
	for i := 1; i < len(lines); i++ {
		if (i > 1 && width(i-1) != full) || width(i) > full {
			break
		}
		length += 1 + len(lines[i])
	}
	return length
}

// encodesSecret decodes the run at each of the four alignments, since its
// start may have been cut off, and ignores an incomplete final group.
func (r *Redactor) encodesSecret(clean string) bool {
	for offset := range 4 {
		part := clean[offset:]
		if len(part)%4 == 1 {
			part = part[:len(part)-1]
		}
		decoded, err := base64.RawStdEncoding.DecodeString(part)
		if err != nil {
			continue
		}
		text := string(decoded)
		if batonToken.MatchString(text) {
			return true
		}
		for _, secret := range r.secrets {
			if strings.Contains(text, secret) {
				return true
			}
		}
	}
	return false
}
