package agent

import (
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

const redacted = "[REDACTED]"

type Redactor struct {
	pattern *regexp.Regexp
	tail    int
}

// NewRedactor matches literal secret values of at least four bytes and Baton
// tokens. Short environment values such as "1" are often ordinary settings.
func NewRedactor(secrets ...string) *Redactor {
	patterns := []string{`bat_(?:run_)?[0-9a-f]{40}`}
	seen := make(map[string]bool)
	tail := 48
	for _, secret := range secrets {
		if len(secret) >= 4 && !seen[secret] {
			seen[secret] = true
			// Go's regexp engine decodes invalid input bytes as RuneError.
			if !utf8.ValidString(secret) {
				secret = string([]rune(secret))
			}
			patterns = append(patterns, regexp.QuoteMeta(secret))
			tail = max(tail, len(secret)-1)
		}
	}
	sort.Strings(patterns)
	pattern := regexp.MustCompile(strings.Join(patterns, "|"))
	pattern.Longest()
	return &Redactor{pattern: pattern, tail: tail}
}

func (r *Redactor) RedactString(s string) string {
	return r.pattern.ReplaceAllLiteralString(s, redacted)
}

func (r *Redactor) Stream() *StreamRedactor {
	return &StreamRedactor{redactor: r}
}

// StreamRedactor holds back the suffix that could begin a secret. Use one per
// ordered stream and call Flush at its end.
type StreamRedactor struct {
	redactor *Redactor
	tail     string
}

func (s *StreamRedactor) Write(chunk string) string {
	input := s.tail + chunk
	cut := len(input) - s.redactor.tail
	if cut <= 0 {
		s.tail = input
		return ""
	}
	for cut > 0 && !utf8.RuneStart(input[cut]) {
		cut--
	}

	var output strings.Builder
	pos := 0
	for _, match := range s.redactor.pattern.FindAllStringIndex(input, -1) {
		if match[0] >= cut {
			break
		}
		output.WriteString(input[pos:match[0]])
		output.WriteString(redacted)
		pos = match[1]
	}
	cut = max(cut, pos)
	output.WriteString(input[pos:cut])
	s.tail = strings.Clone(input[cut:])
	return output.String()
}

func (s *StreamRedactor) Flush() string {
	tail := s.redactor.RedactString(s.tail)
	s.tail = ""
	return tail
}
