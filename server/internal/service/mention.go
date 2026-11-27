package service

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"unicode"

	"github.com/google/uuid"

	db "baton/server/pkg/db/generated"
)

type Mention struct {
	Type string    `json:"type"`
	ID   uuid.UUID `json:"id"`
}

// ParseMentions recognizes the exact inline link form [text](mention://kind/uuid).
// It skips fenced code blocks, including quoted fences that end when quote
// depth drops. A closer permits only trailing spaces and tabs. A backtick
// opener requires an info string without backticks. Matching backtick runs
// form inline code spans within a paragraph. Image openers and escaped brackets
// cannot serve as link delimiters.
//
// Outside fences, <!-- at the start of a line, blockquote, or list item starts
// an HTML block and interrupts the paragraph. The block includes the entire
// closing line and ends at the containing quote or list item's boundary or
// at EOF if unclosed. Within a paragraph and outside code spans, unescaped
// <!--> and <!---> are complete inline comments. Other inline comments
// require a --> before the paragraph ends.
//
// It does not recognize indented code blocks, list-item fence structure, other HTML,
// image alt text, link titles or destinations, autolinks, reference definitions,
// or tabs as indentation after a quote marker (including between nested markers).
// It also matches backtick runs without adjusting for escapes or for block
// boundaries such as headings, quote boundaries, and list items. The stored
// list can contain a mention that does not render as a link, and in these
// cases it can also miss a mention that does.
func ParseMentions(body string) []Mention {
	mentions := make([]Mention, 0)
	if !strings.Contains(body, "mention://") {
		return mentions
	}
	seen := make(map[Mention]struct{})
	var fence, fenceDepth int
	var marker byte
	commentDepth := -1
	commentIndent := 0
	paragraph := 0
	for start := 0; start < len(body); {
		end, next := mentionLineEnd(body, start)
		line := body[start:end]
		depth, content := mentionBlockPrefix(line, commentDepth)
		if commentDepth >= 0 {
			// A quote marker inside the comment is text, so only consume
			// the quote prefixes belonging to its opening line.
			width, indent := mentionLeadingIndent(content, len(line)-len(content))
			if depth == commentDepth && (commentIndent == 0 || width == len(content) || indent >= commentIndent) {
				if strings.Contains(content, "-->") {
					commentDepth, commentIndent = -1, 0
				}
				paragraph = next
				start = next
				continue
			}
			commentDepth, commentIndent = -1, 0
			moreDepth, rest := mentionBlockPrefix(content, -1)
			depth, content = depth+moreDepth, rest
		}
		block := content[mentionBlockSpaces(content):]
		char, run, tail := mentionFence(block)
		listIndent := mentionListCommentIndent(content, len(line)-len(content))
		if fence > 0 && depth < fenceDepth {
			fence = 0
		}
		switch {
		case fence > 0:
			if depth == fenceDepth && char == marker && run >= fence && strings.Trim(tail, " \t") == "" {
				fence = 0
			}
			paragraph = next
		case strings.HasPrefix(block, "<!--"), listIndent > 0:
			mentions = scanMentionParagraph(body[paragraph:start], mentions, seen)
			if !strings.Contains(content, "-->") {
				commentDepth, commentIndent = depth, listIndent
			}
			paragraph = next
		case run >= 3 && (char != '`' || strings.IndexByte(tail, '`') < 0),
			strings.Trim(content, " \t") == "":
			mentions = scanMentionParagraph(body[paragraph:start], mentions, seen)
			fence, fenceDepth, marker = run, depth, char
			paragraph = next
		}
		start = next
	}
	return scanMentionParagraph(body[paragraph:], mentions, seen)
}

func mentionLineEnd(body string, start int) (int, int) {
	end := len(body)
	if width := strings.IndexAny(body[start:], "\r\n"); width >= 0 {
		end = start + width
	}
	next := end
	if next < len(body) {
		next++
		if body[end] == '\r' && next < len(body) && body[next] == '\n' {
			next++
		}
	}
	return end, next
}

func mentionBlockSpaces(line string) (spaces int) {
	for spaces < 3 && spaces < len(line) && line[spaces] == ' ' {
		spaces++
	}
	return spaces
}

// A negative limit consumes all quote prefixes. Preserve the indentation
// after the last prefix for list-item continuation checks.
func mentionBlockPrefix(line string, limit int) (depth int, content string) {
	for depth != limit {
		rest := line[mentionBlockSpaces(line):]
		if len(rest) == 0 || rest[0] != '>' {
			break
		}
		depth++
		line = rest[1:]
		if len(line) > 0 && line[0] == ' ' {
			line = line[1:]
		}
	}
	return depth, line
}

func mentionLeadingIndent(line string, column int) (width, indent int) {
	for width < len(line) {
		switch line[width] {
		case ' ':
			indent++
		case '\t':
			indent += 4 - (column+indent)%4
		default:
			return width, indent
		}
		width++
	}
	return width, indent
}

func mentionListCommentIndent(line string, column int) int {
	start, indent := mentionLeadingIndent(line, column)
	if indent > 3 || start == len(line) {
		return 0
	}
	end := start
	switch line[end] {
	case '-', '*', '+':
		end++
	default:
		for end < len(line) && end-start < 9 && line[end] >= '0' && line[end] <= '9' {
			end++
		}
		if end == start || end == len(line) || (line[end] != '.' && line[end] != ')') {
			return 0
		}
		end++
	}
	markerIndent := indent + end - start
	width, padding := mentionLeadingIndent(line[end:], column+markerIndent)
	// Five or more spaces give one column of list padding and leave at
	// least four columns of indented code before the opener.
	if padding >= 1 && padding <= 4 && strings.HasPrefix(line[end+width:], "<!--") {
		return markerIndent + padding
	}
	return 0
}

func mentionFence(line string) (marker byte, run int, tail string) {
	if len(line) > 0 && (line[0] == '`' || line[0] == '~') {
		marker = line[0]
		for run < len(line) && line[run] == marker {
			run++
		}
	}
	return marker, run, line[run:]
}

func scanMentionParagraph(body string, mentions []Mention, seen map[Mention]struct{}) []Mention {
	// Index the next compatible closer for each run so unmatched runs
	// never have to search ahead through the paragraph.
	last := make(map[int]int)
	closers := make(map[int]int)
	for i := 0; i < len(body); {
		offset := strings.IndexByte(body[i:], '`')
		if offset < 0 {
			break
		}
		start := i + offset
		i = start + 1
		for i < len(body) && body[i] == '`' {
			i++
		}
		width := i - start
		if previous, ok := last[width]; ok {
			closers[previous] = i
		}
		last[width] = start
	}

	label := false
	escaped := false
	imageOpener := false
	noCommentClose := false
	for i := 0; i < len(body); i++ {
		switch body[i] {
		case '<':
			if escaped {
				break
			}
			switch {
			case strings.HasPrefix(body[i:], "<!-->"):
				i += len("<!-->") - 1
			case strings.HasPrefix(body[i:], "<!--->"):
				i += len("<!--->") - 1
			case !noCommentClose && strings.HasPrefix(body[i:], "<!--"):
				close := strings.Index(body[i+len("<!--"):], "-->")
				if close < 0 {
					noCommentClose = true
					break
				}
				end := i + len("<!--") + close + len("-->")
				if label && strings.ContainsAny(body[i:end], "\r\n") {
					label = false
				}
				i = end - 1
			}
		case '`':
			if end, ok := closers[i]; ok {
				if label && strings.ContainsAny(body[i:end], "]\r\n") {
					label = false
				}
				i = end - 1
			}
		case '[':
			if !escaped {
				label = !imageOpener
			}
		case '\r', '\n':
			label = false
		case ']':
			if escaped {
				break
			}
			if label {
				if mention, ok := inlineMention(body[i+1:]); ok {
					if _, found := seen[mention]; !found {
						seen[mention] = struct{}{}
						mentions = append(mentions, mention)
					}
				}
			}
			label = false
		}
		imageOpener = !escaped && body[i] == '!'
		escaped = !escaped && body[i] == '\\'
	}
	return mentions
}

func inlineMention(suffix string) (Mention, bool) {
	target, ok := strings.CutPrefix(suffix, "(mention://")
	if !ok {
		return Mention{}, false
	}
	kind, _, ok := strings.Cut(target[:min(len(target), len("member/"))], "/")
	if !ok {
		return Mention{}, false
	}
	switch kind {
	case "member", "agent", "squad", "issue":
	default:
		return Mention{}, false
	}
	const uuidLength = 36
	start := len(kind) + 1
	end := start + uuidLength
	if len(target) <= end || target[end] != ')' {
		return Mention{}, false
	}
	id, err := uuid.Parse(target[start:end])
	return Mention{Type: kind, ID: id}, err == nil
}

func IsNote(body string) bool {
	token := strings.TrimLeftFunc(body, unicode.IsSpace)
	if end := strings.IndexFunc(token, unicode.IsSpace); end >= 0 {
		token = token[:end]
	}
	return strings.EqualFold(token, "/note")
}

func parseCommentMentions(body string) ([]Mention, []byte, error) {
	mentions := ParseMentions(body)
	payload, err := json.Marshal(mentions)
	if err != nil {
		return nil, nil, fmt.Errorf("encode comment mentions: %w", err)
	}
	return mentions, payload, nil
}

func validateCommentMentions(ctx context.Context, q *db.Queries, wsID uuid.UUID, mentions, stored []Mention) error {
	existing := make(map[Mention]struct{}, len(stored))
	for _, mention := range stored {
		existing[mention] = struct{}{}
	}
	var members, issues []uuid.UUID
	for _, mention := range mentions {
		if _, ok := existing[mention]; ok {
			continue
		}
		switch mention.Type {
		case "member":
			members = append(members, mention.ID)
		case "issue":
			issues = append(issues, mention.ID)
		case "agent", "squad":
			return ErrNotSupportedYet
		}
	}
	invalid := ErrValidation{Field: "body", Message: "mentions must refer to members or issues of this workspace"}
	if len(members) > 0 {
		exists, err := q.AllCommentMentionMembersExist(ctx, db.AllCommentMentionMembersExistParams{WorkspaceID: wsID, Ids: members})
		if err != nil {
			return fmt.Errorf("validate comment member mentions: %w", err)
		}
		if !exists {
			return invalid
		}
	}
	if len(issues) > 0 {
		exists, err := q.AllCommentMentionIssuesExist(ctx, db.AllCommentMentionIssuesExistParams{WorkspaceID: wsID, Ids: issues})
		if err != nil {
			return fmt.Errorf("validate comment issue mentions: %w", err)
		}
		if !exists {
			return invalid
		}
	}
	return nil
}
