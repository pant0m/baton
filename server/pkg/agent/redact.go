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

// RedactParts redacts joined text while retaining its original block layout.
func (r *Redactor) RedactParts(parts []string) []string {
	result := make([]string, len(parts))
	stream := StreamRedactor{redactor: r, tail: strings.Join(parts, "")}
	for i, part := range parts {
		if part != "" {
			stream.parts = append(stream.parts, redactionPart{size: len(part), emit: func(text string) { result[i] = text }})
		}
	}
	stream.FlushParts()
	return result
}

// StreamRedactor holds back the suffix that could begin a secret. Use Write
// and Flush for plain text, or WritePart and FlushParts to retain block boundaries.
type StreamRedactor struct {
	redactor *Redactor
	tail     string
	parts    []redactionPart
}

type redactionPart struct {
	size int
	emit func(string)
}

func (s *StreamRedactor) Write(chunk string) string {
	input := s.tail + chunk
	var output strings.Builder
	consumed := s.redactor.redactPrefix(input, s.redactor.safePrefix(input), func(start, end int, replace bool) {
		if replace {
			output.WriteString(redacted)
		} else {
			output.WriteString(input[start:end])
		}
	})
	s.tail = strings.Clone(input[consumed:])
	return output.String()
}

func (s *StreamRedactor) Flush() string {
	tail := s.redactor.RedactString(s.tail)
	s.tail = ""
	return tail
}

// WritePart emits available text through each part's callback, which may be
// called on later writes while a potential match spans multiple parts.
func (s *StreamRedactor) WritePart(chunk string, emit func(string)) {
	s.addPart(chunk, emit)
	s.drainParts(s.redactor.safePrefix(s.tail))
}

func (s *StreamRedactor) addPart(chunk string, emit func(string)) {
	if chunk != "" {
		s.tail += chunk
		s.parts = append(s.parts, redactionPart{size: len(chunk), emit: emit})
	}
}

func (s *StreamRedactor) FlushParts() {
	s.drainParts(len(s.tail))
}

func (s *StreamRedactor) drainParts(cut int) {
	var output strings.Builder
	index := 0
	consumed := s.redactor.redactPrefix(s.tail, cut, func(start, end int, replace bool) {
		if replace {
			output.WriteString(redacted)
		}
		for start < end {
			part := &s.parts[index]
			n := min(end-start, part.size)
			if !replace {
				output.WriteString(s.tail[start : start+n])
			}
			start += n
			part.size -= n
			if part.size == 0 {
				if output.Len() != 0 {
					part.emit(output.String())
					output.Reset()
				}
				index++
			}
		}
	})
	if output.Len() != 0 {
		s.parts[index].emit(output.String())
	}
	clear(s.parts[:index])
	s.parts = s.parts[index:]
	s.tail = strings.Clone(s.tail[consumed:])
}

func (r *Redactor) safePrefix(input string) int {
	cut := max(0, len(input)-r.tail)
	for cut > 0 && !utf8.RuneStart(input[cut]) {
		cut--
	}
	return cut
}

func (r *Redactor) redactPrefix(input string, cut int, emit func(start, end int, replace bool)) int {
	if cut == 0 {
		return 0
	}
	pos := 0
	for _, match := range r.pattern.FindAllStringIndex(input, -1) {
		if match[0] >= cut {
			break
		}
		emit(pos, match[0], false)
		emit(match[0], match[1], true)
		pos = match[1]
	}
	if pos < cut {
		emit(pos, cut, false)
	}
	return max(cut, pos)
}
