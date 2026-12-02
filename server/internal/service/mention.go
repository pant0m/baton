package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode"

	"baton/server/pkg/db/pgconv"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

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
// an HTML block. An ordered list that interrupts a paragraph must start with
// 1. or 1). The block includes the entire closing line and ends at the
// containing quote or list item's boundary or at EOF if unclosed. Block-level
// <!--> and <!---> contain --> on the opening line, so Markdown resumes on
// the next line. Within a paragraph and outside code spans, unescaped <!-->
// and <!---> are complete inline comments. Other inline comments require a
// --> before the paragraph ends.
//
// It does not recognize indented code blocks, list-item fence structure, other HTML,
// image alt text, link titles or destinations, autolinks, or reference definitions.
// Quoted fence detection supports space indentation only.
// It also matches backtick runs without adjusting for escapes or for block
// boundaries such as headings, quote boundaries, and list items. The stored
// list can contain a mention that does not render as a link, and in these
// cases it can also miss a mention that does.
func ParseMentions(body string) []Mention {
	return scanMentions(body, nil)
}

// NeutralDocMentions removes stored titles from real document references. The
// UI resolves the stable reference with the current reader's credentials.
func NeutralDocMentions(body string) string {
	if !strings.Contains(body, "](mention://doc/") {
		return body
	}
	var out strings.Builder
	from := 0
	scanMentions(body, func(start, end int) {
		if body[start:end] == "doc" {
			return
		}
		out.WriteString(body[from:start])
		out.WriteString("doc")
		from = end
	})
	if from == 0 {
		return body
	}
	out.WriteString(body[from:])
	return out.String()
}

func scanMentions(body string, docLabel func(int, int)) []Mention {
	mentions := make([]Mention, 0)
	seen := make(map[Mention]bool)
	walkMentions(body, docLabel, func(m Mention, _ string) {
		if !seen[m] {
			mentions = append(mentions, m)
			seen[m] = true
		}
	})
	return mentions
}

func walkMentions(body string, docLabel func(int, int), visit func(Mention, string)) {
	if !strings.Contains(body, "mention://") {
		return
	}
	var fence, fenceDepth int
	var marker byte
	commentDepth := -1
	commentIndent := 0
	var paragraph, paragraphDepth, paragraphIndent int
	for start := 0; start < len(body); {
		end, next := mentionLineEnd(body, start)
		line := body[start:end]
		blockLine := mentionBlockLine{text: line}
		depth, content := blockLine.quotePrefix(commentDepth, true)
		width, indent := content.leadingIndent()
		if commentDepth >= 0 {
			// A quote marker inside the comment is text, so only consume
			// the quote prefixes belonging to its opening line.
			if depth == commentDepth && (commentIndent == 0 || width == len(content.text) || indent >= commentIndent) {
				if strings.Contains(content.text, "-->") {
					commentDepth, commentIndent = -1, 0
				}
				paragraph = next
				start = next
				continue
			}
			commentDepth, commentIndent = -1, 0
			moreDepth, rest := content.quotePrefix(-1, true)
			depth, content = depth+moreDepth, rest
			width, indent = content.leadingIndent()
		}
		block := content.text[width:]
		// A dedent can start a sibling item without interrupting its paragraph.
		interrupts := paragraph < start && depth >= paragraphDepth &&
			(paragraphIndent == 0 || depth > paragraphDepth || indent >= paragraphIndent)
		itemIndent, listComment := mentionListItem(block, content.column+indent, indent, interrupts)
		lineFenceDepth, fenceContent := depth, content
		// Fence recognition uses the original space-only quote prefixes.
		if strings.IndexByte(line, '\t') >= 0 {
			lineFenceDepth, fenceContent = blockLine.quotePrefix(-1, false)
		}
		char, run, tail := mentionFence(fenceContent.text[mentionBlockSpaces(fenceContent.text):])
		if fence > 0 && lineFenceDepth < fenceDepth {
			fence = 0
		}
		switch {
		case fence > 0:
			if lineFenceDepth == fenceDepth && char == marker && run >= fence && strings.Trim(tail, " \t") == "" {
				fence = 0
			}
			paragraph = next
		case indent <= 3 && strings.HasPrefix(block, "<!--"), listComment:
			scanMentionParagraph(body[paragraph:start], paragraph, docLabel, visit)
			if !strings.Contains(block, "-->") {
				commentDepth, commentIndent = depth, itemIndent
			}
			paragraph = next
		case run >= 3 && (char != '`' || strings.IndexByte(tail, '`') < 0),
			block == "":
			scanMentionParagraph(body[paragraph:start], paragraph, docLabel, visit)
			fence, fenceDepth, marker = run, lineFenceDepth, char
			paragraph = next
		default:
			if paragraph == start || depth > paragraphDepth || itemIndent > 0 {
				paragraphDepth, paragraphIndent = depth, itemIndent
			}
		}
		start = next
	}
	scanMentionParagraph(body[paragraph:], paragraph, docLabel, visit)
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

type mentionBlockLine struct {
	text        string
	column      int
	extraIndent int
}

func (line mentionBlockLine) leadingIndent() (width, indent int) {
	width, indent = mentionLeadingIndent(line.text, line.column+line.extraIndent)
	return width, indent + line.extraIndent
}

// A negative limit consumes all quote prefixes. A tab can supply the quote
// delimiter's optional space and leave virtual indentation in its content.
func (line mentionBlockLine) quotePrefix(limit int, expandTabs bool) (depth int, content mentionBlockLine) {
	for depth != limit {
		var width, indent int
		if expandTabs {
			width, indent = line.leadingIndent()
		} else {
			width = mentionBlockSpaces(line.text)
			indent = width
		}
		if indent > 3 || width == len(line.text) || line.text[width] != '>' {
			break
		}
		depth++
		line.text = line.text[width+1:]
		line.column += indent + 1
		line.extraIndent = 0
		if len(line.text) == 0 {
			break
		}
		switch {
		case line.text[0] == ' ':
			line.text = line.text[1:]
			line.column++
		case expandTabs && line.text[0] == '\t':
			line.extraIndent = 3 - line.column%4
			line.text = line.text[1:]
			line.column++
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

func mentionListItem(line string, column, indent int, interrupts bool) (int, bool) {
	if indent > 3 || len(line) == 0 {
		return 0, false
	}
	end := 0
	switch line[0] {
	case '-', '*', '+':
		end++
	default:
		for end < len(line) && end < 9 && line[end] >= '0' && line[end] <= '9' {
			end++
		}
		if end == 0 || end == len(line) || (line[end] != '.' && line[end] != ')') ||
			(interrupts && line[:end] != "1") {
			return 0, false
		}
		end++
	}
	markerIndent := indent + end
	width, padding := mentionLeadingIndent(line[end:], column+end)
	if padding == 0 || end+width == len(line) {
		return 0, false
	}
	// Five or more spaces give one column of list padding and leave at
	// least four columns of indented code before the opener.
	if padding > 4 {
		return markerIndent + 1, false
	}
	return markerIndent + padding, strings.HasPrefix(line[end+width:], "<!--")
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

func scanMentionParagraph(body string, offset int, docLabel func(int, int), visit func(Mention, string)) {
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
	labelStart := 0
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
				labelStart = i
			}
		case '\r', '\n':
			label = false
		case ']':
			if escaped {
				break
			}
			if label {
				if mention, ok := inlineMention(body[i+1:]); ok {
					end := i + 1 + len("(mention://") + len(mention.Type) + 1 + 36 + 1
					if mention.Type == "doc" && docLabel != nil {
						docLabel(offset+labelStart+1, offset+i)
					}
					visit(mention, body[labelStart:end])
				}
			}
			label = false
		}
		imageOpener = !escaped && body[i] == '!'
		escaped = !escaped && body[i] == '\\'
	}
}

func inlineMention(suffix string) (Mention, bool) {
	target, ok := strings.CutPrefix(suffix, "(mention://")
	if !ok {
		return Mention{}, false
	}
	kind, _, ok := strings.Cut(target[:min(len(target), len("workflow/"))], "/")
	if !ok {
		return Mention{}, false
	}
	switch kind {
	case ActorMember, ActorAgent, ActorSquad, "issue", "project", "workflow", "doc":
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
	return validateMentionTargets(ctx, q, wsID, mentions, stored, true)
}

func validateMentionTargets(ctx context.Context, q *db.Queries, wsID uuid.UUID, mentions, stored []Mention, checkRouting bool) error {
	if err := validateDocMentions(ctx, q, wsID, mentions); err != nil {
		return err
	}
	existing := make(map[Mention]struct{}, len(stored))
	for _, mention := range stored {
		existing[mention] = struct{}{}
	}
	var members, issues, projects, workflows, squads, agents []uuid.UUID
	for _, mention := range mentions {
		if _, ok := existing[mention]; ok {
			continue
		}
		switch mention.Type {
		case ActorMember:
			members = append(members, mention.ID)
		case "issue":
			issues = append(issues, mention.ID)
		case "project":
			projects = append(projects, mention.ID)
		case "workflow":
			workflows = append(workflows, mention.ID)
		case ActorAgent:
			agents = append(agents, mention.ID)
		case ActorSquad:
			squads = append(squads, mention.ID)
		}
	}
	invalid := ErrValidation{Field: "body", Message: "mentions must refer to valid targets in this workspace"}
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
	if len(projects) > 0 {
		exists, err := q.AllCommentMentionProjectsExist(ctx, db.AllCommentMentionProjectsExistParams{WorkspaceID: wsID, Ids: projects})
		if err != nil {
			return fmt.Errorf("validate comment project mentions: %w", err)
		}
		if !exists {
			return invalid
		}
	}
	if len(workflows) > 0 {
		exists, err := q.AllCommentMentionWorkflowsExist(ctx, db.AllCommentMentionWorkflowsExistParams{WorkspaceID: wsID, Ids: workflows})
		if err != nil {
			return fmt.Errorf("validate comment workflow mentions: %w", err)
		}
		if !exists {
			return invalid
		}
	}
	if checkRouting && len(squads)+len(agents) > 0 {
		locked, err := q.LockActiveSquadsForUse(ctx, db.LockActiveSquadsForUseParams{WorkspaceID: wsID, Ids: squads})
		if err != nil {
			return err
		}
		if len(locked) != len(squads) {
			return invalid
		}
		for _, squad := range locked {
			agents = append(agents, squad.LeaderAgentID)
		}
		active, err := lockCollaborationAgents(ctx, q, wsID, agents, false)
		if err != nil {
			return err
		}
		for _, id := range agents {
			if active[id].ID == uuid.Nil {
				return invalid
			}
		}
	}
	return nil
}

func validateDocMentions(ctx context.Context, q *db.Queries, ws uuid.UUID, mentions []Mention) error {
	for _, m := range mentions {
		if m.Type != "doc" {
			continue
		}
		if _, err := visibleDoc(ctx, q, ws, m.ID, false); err != nil {
			if errors.Is(err, ErrDocNotFound) {
				return ErrValidation{Field: "body", Message: "document mention must refer to a visible workspace document"}
			}
			return err
		}
	}
	return nil
}

// Match exact link occurrences under the document lock. An extra copy or a
// changed label must pass the same visibility check as a newly added link.
func addedBodyMentions(stored, body string) []Mention {
	if body == stored || !strings.Contains(body, "mention://") {
		return nil
	}
	counts := map[string]int{}
	walkMentions(stored, nil, func(_ Mention, raw string) { counts[raw]++ })
	var added []Mention
	seen := map[Mention]bool{}
	walkMentions(body, nil, func(m Mention, raw string) {
		if counts[raw] > 0 {
			counts[raw]--
			return
		}
		if !seen[m] {
			added = append(added, m)
			seen[m] = true
		}
	})
	return added
}

func validateBodyMentions(ctx context.Context, q *db.Queries, ws uuid.UUID, mentions []Mention) error {
	if err := validateMentionTargets(ctx, q, ws, mentions, nil, false); err != nil {
		return err
	}
	invalid := ErrValidation{Field: "body", Message: "mentions must refer to valid targets in this workspace"}
	for _, m := range mentions {
		var err error
		switch m.Type {
		case "project":
			err = visibleDocProject(ctx, q, ws, pgconv.UUID(m.ID))
		case "issue":
			var row db.Issue
			row, err = q.GetIssue(ctx, db.GetIssueParams{WorkspaceID: ws, ID: m.ID})
			if err == nil {
				err = visibleDocProject(ctx, q, ws, row.ProjectID)
			}
		case ActorAgent:
			var row db.Agent
			row, err = q.GetAgent(ctx, db.GetAgentParams{WorkspaceID: ws, ID: m.ID})
			if err == nil && row.ArchivedAt.Valid {
				return invalid
			}
		case ActorSquad:
			var row db.Squad
			row, err = q.GetSquad(ctx, db.GetSquadParams{WorkspaceID: ws, ID: m.ID})
			if err == nil && row.ArchivedAt.Valid {
				return invalid
			}
		}
		if errors.Is(err, ErrDocNotFound) || errors.Is(err, pgx.ErrNoRows) {
			return invalid
		}
		if err != nil {
			return err
		}
	}
	return nil
}
