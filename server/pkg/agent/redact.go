package agent

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

const redacted = "[REDACTED]"

var batonToken = regexp.MustCompile(`bat_(?:run_)?[0-9a-f]{40}`)

// ContainsBatonToken reports whether text contains a personal or run token.
func ContainsBatonToken(text string) bool { return batonToken.MatchString(text) }

// IsBatonToken reports whether value is exactly one personal or run token.
func IsBatonToken(value string) bool {
	match := batonToken.FindStringIndex(value)
	return match != nil && match[0] == 0 && match[1] == len(value)
}

type Redactor struct {
	literals *strings.Replacer
	secrets  []string
	tail     int
	// Set only on a redactor for one run event; see forEvent.
	encodedBudget *int
}

// NewRedactor matches literal secret values of at least four bytes and Baton
// tokens. Short environment values such as "1" are often ordinary settings.
func NewRedactor(secrets ...string) *Redactor {
	seen := make(map[string]struct{})
	var literals []string
	tail := 48
	add := func(secret string) {
		if _, duplicate := seen[secret]; !duplicate {
			seen[secret] = struct{}{}
			literals = append(literals, secret)
			tail = max(tail, len(secret)-1)
		}
	}
	for _, secret := range secrets {
		if len(secret) < 4 {
			continue
		}
		add(secret)
		if !utf8.ValidString(secret) {
			// JSON encodes invalid UTF-8 bytes as replacement characters.
			add(string([]rune(secret)))
		}
	}
	r := &Redactor{tail: tail, secrets: literals}
	if len(literals) == 0 {
		return r
	}
	sort.Slice(literals, func(i, j int) bool { return len(literals[i]) > len(literals[j]) })
	// NUL followed by a length records the offsets needed for streamed blocks.
	pairs := make([]string, 0, 2*(len(literals)+1))
	for _, secret := range literals {
		pairs = append(pairs, secret, string(binary.AppendUvarint([]byte{0}, uint64(len(secret)))))
	}
	pairs = append(pairs, "\x00", "\x00\x00")
	r.literals = strings.NewReplacer(pairs...)
	return r
}

func (r *Redactor) RedactString(s string) string {
	s = r.maskEncoded(s)
	stream := StreamRedactor{redactor: r}
	return stream.redact(s, len(s))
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
	redactor       *Redactor
	tail           string
	parts          []redactionPart
	literalPending int
	tokenPending   int
}

type redactionKind int

const (
	keep redactionKind = iota
	mask
	omit
)

type redactionPart struct {
	size int
	emit func(string)
}

func (s *StreamRedactor) Write(chunk string) string {
	input := s.tail + chunk
	return s.redact(input, s.redactor.safePrefix(input))
}

func (s *StreamRedactor) redact(input string, cut int) string {
	var output strings.Builder
	s.redactPrefix(input, cut, func(start, end int, kind redactionKind) {
		switch kind {
		case mask:
			output.WriteString(redacted)
		case keep:
			output.WriteString(input[start:end])
		}
	})
	s.tail = strings.Clone(input[cut:])
	return output.String()
}

func (s *StreamRedactor) Flush() string {
	return s.redact(s.tail, len(s.tail))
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
	s.redactPrefix(s.tail, cut, func(start, end int, kind redactionKind) {
		if kind == mask {
			output.WriteString(redacted)
		}
		for start < end {
			part := &s.parts[index]
			n := min(end-start, part.size)
			if kind == keep {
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
	s.tail = strings.Clone(s.tail[cut:])
}

func (r *Redactor) safePrefix(input string) int {
	cut := max(0, len(input)-r.tail)
	for cut > 0 && !utf8.RuneStart(input[cut]) {
		cut--
	}
	return cut
}

func (s *StreamRedactor) redactPrefix(input string, cut int, emit func(start, end int, kind redactionKind)) {
	if cut == 0 {
		return
	}
	continuation := max(s.literalPending, s.tokenPending)
	matches := s.findMatches(input, cut)
	pos := 0
	for i := 0; i < len(matches); i++ {
		start, end := matches[i][0], matches[i][1]
		for i+1 < len(matches) && matches[i+1][0] < end {
			i++
			end = max(end, matches[i][1])
		}
		kind := mask
		if start == 0 && continuation != 0 {
			kind = omit
		}
		end = min(end, cut)
		emit(pos, start, keep)
		emit(start, end, kind)
		pos = end
	}
	if pos < cut {
		emit(pos, cut, keep)
	}
}

func (s *StreamRedactor) findMatches(input string, cut int) [][2]int {
	var matches [][2]int
	// Track each matcher's continuation so overlapping matches leave a bounded tail.
	if pending := max(s.literalPending, s.tokenPending); pending > 0 {
		matches = append(matches, [2]int{0, pending})
	}
	tokenOffset := s.tokenPending
	s.tokenPending = max(0, tokenOffset-cut)
	for _, match := range batonToken.FindAllStringIndex(input[tokenOffset:], -1) {
		start, end := match[0]+tokenOffset, match[1]+tokenOffset
		if start >= cut {
			break
		}
		matches = append(matches, [2]int{start, end})
		s.tokenPending = max(0, end-cut)
	}
	if s.redactor.literals == nil {
		return matches
	}
	tokenCount := len(matches)
	offset := s.literalPending
	s.literalPending = max(0, offset-cut)
	marked := s.redactor.literals.Replace(input[offset:])
	for marker := strings.IndexByte(marked, 0); marker >= 0; marker = strings.IndexByte(marked, 0) {
		offset += marker
		if offset >= cut {
			break
		}
		marked = marked[marker+1:]
		length, width := binary.Uvarint([]byte(marked[:min(len(marked), binary.MaxVarintLen64)]))
		marked = marked[width:]
		if length == 0 {
			offset++ // Escaped NUL from the input.
			continue
		}
		end := offset + int(length)
		matches = append(matches, [2]int{offset, end})
		s.literalPending = max(0, end-cut)
		offset = end
	}
	if tokenCount != 0 && len(matches) > tokenCount {
		sort.Slice(matches, func(i, j int) bool { return matches[i][0] < matches[j][0] })
	}
	return matches
}

// RedactJSON marshals a value and redacts every string key and value of the
// result, including numbers whose digits spell a secret. NUL characters are
// removed from strings.
func (r *Redactor) RedactJSON(value any) (json.RawMessage, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var decoded any
	if err := decoder.Decode(&decoded); err != nil {
		return nil, err
	}
	return json.Marshal(r.RedactValue(decoded))
}

// RedactValue redacts a value decoded from JSON with json.Decoder.UseNumber.
func (r *Redactor) RedactValue(value any) any {
	switch value := value.(type) {
	case string:
		return r.RedactString(strings.ReplaceAll(value, "\x00", ""))
	case json.Number:
		if redacted := r.RedactString(string(value)); redacted != string(value) {
			return redacted
		}
	case []any:
		for i, item := range value {
			value[i] = r.RedactValue(item)
		}
	case map[string]any:
		result := make(map[string]any, len(value))
		for key, item := range value {
			result[r.RedactString(strings.ReplaceAll(key, "\x00", ""))] = r.RedactValue(item)
		}
		return result
	}
	return value
}
