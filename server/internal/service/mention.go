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
// form inline code spans within a paragraph, where only empty or space/tab
// lines break the paragraph. Image openers and escaped brackets cannot serve
// as link delimiters. Outside code, HTML comments end at the first --> or EOF.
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
	paragraph := 0
	for start := 0; start < len(body); {
		end, next := mentionLineEnd(body, start)
		line := body[start:end]
		depth, char, run, tail := mentionFence(line)
		if fence > 0 && depth < fenceDepth {
			fence = 0
		}
		switch {
		case fence > 0:
			if depth == fenceDepth && char == marker && run >= fence && strings.Trim(tail, " \t") == "" {
				fence = 0
			}
			paragraph = next
		case run >= 3 && (char != '`' || strings.IndexByte(tail, '`') < 0),
			strings.Trim(line, " \t") == "":
			var unclosedComment bool
			mentions, unclosedComment = scanMentionParagraph(body[paragraph:start], mentions, seen)
			if unclosedComment {
				// Blank lines and fence markers inside comments have no effect.
				close := strings.Index(body[start:], "-->")
				if close < 0 {
					return mentions
				}
				paragraph = start + close + len("-->")
				_, start = mentionLineEnd(body, paragraph)
				continue
			}
			fence, fenceDepth, marker = run, depth, char
			paragraph = next
		}
		start = next
	}
	mentions, _ = scanMentionParagraph(body[paragraph:], mentions, seen)
	return mentions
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

// Fence recognition also accepts block quote prefixes for quoted code blocks.
func mentionFence(line string) (depth int, marker byte, run int, tail string) {
	for {
		spaces := 0
		for spaces < 3 && spaces < len(line) && line[spaces] == ' ' {
			spaces++
		}
		line = line[spaces:]
		if len(line) == 0 || line[0] != '>' {
			break
		}
		depth++
		line = line[1:]
		if len(line) > 0 && line[0] == ' ' {
			line = line[1:]
		}
	}
	if len(line) > 0 && (line[0] == '`' || line[0] == '~') {
		marker = line[0]
		for run < len(line) && line[run] == marker {
			run++
		}
	}
	return depth, marker, run, line[run:]
}

func scanMentionParagraph(body string, mentions []Mention, seen map[Mention]struct{}) ([]Mention, bool) {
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
	for i := 0; i < len(body); i++ {
		switch body[i] {
		case '<':
			if strings.HasPrefix(body[i:], "<!--") {
				close := strings.Index(body[i+len("<!--"):], "-->")
				if close < 0 {
					return mentions, true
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
	return mentions, false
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
