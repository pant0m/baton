package service

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	db "baton/server/pkg/db/generated"
)

const (
	maxSynthesizeDefaultMessages = 12
	maxSynthesizeExplicitIDs     = 50
	maxSynthesizedSubtasks       = 8
	maxSynthesizedTitleRunes     = 160
)

var (
	mentionMarkupRe    = regexp.MustCompile(`@\[([^\]]+)\]\((?:member|agent|squad|issue|project|workflow):[0-9a-fA-F-]+\)`)
	numberedStepRe     = regexp.MustCompile(`^\s*(?:step\s+|步骤\s*)?(\d+)[\.\)\]:：、]\s+(.+)$`)
	bulletItemRe       = regexp.MustCompile(`^\s*[-*•]\s+(?:\[[ xX]\]\s+)?(.+)$`)
	checkboxItemRe     = regexp.MustCompile(`^\s*[-*]\s+\[[ xX]\]\s+(.+)$`)
	dependsOnClauseRe  = regexp.MustCompile(`(?i)(?:after|depends\s+on|requires|依赖)\s*(?:steps?|tasks?|步骤)?\s*(#?\d+(?:\s*(?:[,、]\s*(?:&|\band\b|和|与)?|&|\band\b|和|与)\s*(?:steps?|tasks?|步骤)?\s*#?\d+)*)`)
	depNumberTokenRe   = regexp.MustCompile(`\d+`)
	markdownHeadingRe  = regexp.MustCompile(`^\s*#{1,6}\s+(.+)$`)
	sequentialMarkerRe = regexp.MustCompile(`(?i)^(?:then|next|after\s+that|finally|verify|test|deploy|然后|接着|最后|验证|测试)\b`)
)

type SynthesizeChatDraftInput struct {
	MessageIDs []uuid.UUID `json:"message_ids"`
}

type SynthesizedSubtask struct {
	Title            string `json:"title"`
	Description      string `json:"description"`
	DependsOnIndices []int  `json:"depends_on_indices"`
}

type SynthesizedChatDraft struct {
	Title              string               `json:"title"`
	Description        string               `json:"description"`
	AcceptanceCriteria string               `json:"acceptance_criteria"`
	SuggestedSubtasks  []SynthesizedSubtask `json:"suggested_subtasks"`
	SourceMessageIDs   []uuid.UUID          `json:"source_message_ids"`
}

func (s *ChatService) SynthesizeDraft(ctx context.Context, ws, userID, chatID uuid.UUID, in SynthesizeChatDraftInput) (SynthesizedChatDraft, error) {
	if len(in.MessageIDs) > maxSynthesizeExplicitIDs {
		return SynthesizedChatDraft{}, ErrValidation{Field: "message_ids", Message: "at most 50 messages can be selected for synthesis"}
	}
	for _, id := range in.MessageIDs {
		if id == uuid.Nil {
			return SynthesizedChatDraft{}, ErrValidation{Field: "message_ids", Message: "message_ids must contain valid UUIDs"}
		}
	}

	var chat db.Chat
	var selected []db.ChatMessage
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if _, err := chatMember(ctx, q, ws, userID); err != nil {
			return err
		}
		var err error
		chat, err = q.GetChat(ctx, db.GetChatParams{WorkspaceID: ws, OwnerUserID: userID, ID: chatID})
		if err != nil {
			return chatLookupError(err)
		}
		if len(in.MessageIDs) > 0 {
			seen := make(map[uuid.UUID]struct{}, len(in.MessageIDs))
			selected = make([]db.ChatMessage, 0, len(in.MessageIDs))
			for _, msgID := range in.MessageIDs {
				if _, dup := seen[msgID]; dup {
					continue
				}
				seen[msgID] = struct{}{}
				msg, err := q.GetChatMessageInternal(ctx, db.GetChatMessageInternalParams{
					WorkspaceID: ws,
					ChatID:      chat.ID,
					ID:          msgID,
				})
				if errors.Is(err, pgx.ErrNoRows) {
					return ErrValidation{Field: "message_ids", Message: "one or more message_ids were not found in this chat"}
				}
				if err != nil {
					return fmt.Errorf("read chat message for synthesis: %w", err)
				}
				if strings.TrimSpace(msg.Body) != "" {
					msg.Body = NeutralDocMentions(msg.Body)
					selected = append(selected, msg)
				}
			}
			slices.SortFunc(selected, func(a, b db.ChatMessage) int {
				if a.TurnSeq != b.TurnSeq {
					if a.TurnSeq < b.TurnSeq {
						return -1
					}
					return 1
				}
				if !a.CreatedAt.Equal(b.CreatedAt) {
					if a.CreatedAt.Before(b.CreatedAt) {
						return -1
					}
					return 1
				}
				return slices.Compare(a.ID[:], b.ID[:])
			})
			return nil
		}
		msgs, _, err := listChatTurnPage(ctx, q, ws, userID, chat.ID, pgtype.Int8{}, 100)
		if err != nil {
			return fmt.Errorf("list chat messages for synthesis: %w", err)
		}
		nonEmpty := make([]db.ChatMessage, 0, len(msgs))
		for _, m := range msgs {
			if strings.TrimSpace(m.Body) != "" {
				nonEmpty = append(nonEmpty, m)
			}
		}
		if len(nonEmpty) > maxSynthesizeDefaultMessages {
			nonEmpty = nonEmpty[len(nonEmpty)-maxSynthesizeDefaultMessages:]
		}
		selected = nonEmpty
		return nil
	})
	if err != nil {
		return SynthesizedChatDraft{}, err
	}
	if len(selected) == 0 {
		return SynthesizedChatDraft{}, ErrValidation{Field: "message_ids", Message: "chat has no non-empty messages to synthesize"}
	}
	return buildSynthesizedChatDraft(chat.Title, selected), nil
}

func buildSynthesizedChatDraft(chatTitle string, messages []db.ChatMessage) SynthesizedChatDraft {
	sourceIDs := make([]uuid.UUID, 0, len(messages))
	for _, m := range messages {
		sourceIDs = append(sourceIDs, m.ID)
	}

	title := extractDraftTitle(chatTitle, messages)
	description := buildDraftDescription(messages)
	acceptance := extractDraftAcceptanceCriteria(messages)
	subtasks := extractDraftSubtasks(messages)

	return SynthesizedChatDraft{
		Title:              title,
		Description:        description,
		AcceptanceCriteria: acceptance,
		SuggestedSubtasks:  subtasks,
		SourceMessageIDs:   sourceIDs,
	}
}

func cleanDraftTextLine(s string) string {
	s = mentionMarkupRe.ReplaceAllString(s, "$1")
	s = strings.ReplaceAll(s, "\x00", "")
	s = strings.TrimSpace(s)
	s = strings.TrimLeft(s, "#>*`-• ")
	s = strings.ReplaceAll(s, "**", "")
	s = strings.ReplaceAll(s, "__", "")
	s = strings.ReplaceAll(s, "`", "")
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

func clampRunes(s string, maxRunes int) string {
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	runes := []rune(s)
	return strings.TrimSpace(string(runes[:maxRunes]))
}

func extractDraftTitle(chatTitle string, messages []db.ChatMessage) string {
	// Prefer a top-level heading from the latest assistant turn if present.
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role != "assistant" {
			continue
		}
		for line := range strings.SplitSeq(messages[i].Body, "\n") {
			if m := markdownHeadingRe.FindStringSubmatch(line); m != nil {
				candidate := cleanDraftTextLine(m[1])
				lower := strings.ToLower(candidate)
				if candidate != "" && !isMetaHeading(lower) {
					return clampRunes(candidate, maxSynthesizedTitleRunes)
				}
			}
		}
	}
	// Otherwise use the first user message's opening line.
	for _, msg := range messages {
		if msg.Role != "user" {
			continue
		}
		for line := range strings.SplitSeq(msg.Body, "\n") {
			candidate := cleanDraftTextLine(line)
			if candidate != "" {
				return clampRunes(candidate, maxSynthesizedTitleRunes)
			}
		}
	}
	if cleaned := cleanDraftTextLine(chatTitle); cleaned != "" {
		return clampRunes(cleaned, maxSynthesizedTitleRunes)
	}
	for _, msg := range messages {
		for line := range strings.SplitSeq(msg.Body, "\n") {
			if candidate := cleanDraftTextLine(line); candidate != "" {
				return clampRunes(candidate, maxSynthesizedTitleRunes)
			}
		}
	}
	return "Untitled task"
}

func isMetaHeading(lower string) bool {
	switch lower {
	case "acceptance criteria", "requirements", "checklist", "steps", "plan", "subtasks", "tasks",
		"summary", "overview", "验收标准", "步骤", "子任务", "计划", "总结":
		return true
	default:
		return false
	}
}

func buildDraftDescription(messages []db.ChatMessage) string {
	var b strings.Builder
	b.WriteString("## Conversation Summary\n\n")
	for _, msg := range messages {
		body := strings.TrimSpace(mentionMarkupRe.ReplaceAllString(msg.Body, "$1"))
		if body == "" {
			continue
		}
		roleLabel := "User"
		if msg.Role == "assistant" {
			roleLabel = "Assistant"
		}
		fmt.Fprintf(&b, "### %s (Turn %d)\n%s\n\n", roleLabel, msg.TurnSeq, body)
	}
	out := strings.TrimSpace(b.String())
	return clampRunes(out, 90000)
}

func extractDraftAcceptanceCriteria(messages []db.ChatMessage) string {
	seen := make(map[string]struct{})
	var items []string
	addItem := func(raw string) {
		text := cleanDraftTextLine(raw)
		if text == "" {
			return
		}
		key := strings.ToLower(text)
		if _, dup := seen[key]; dup {
			return
		}
		seen[key] = struct{}{}
		items = append(items, "- [ ] "+clampRunes(text, 300))
	}

	for _, msg := range messages {
		inACSection := false
		for rawLine := range strings.SplitSeq(msg.Body, "\n") {
			trimmed := strings.TrimSpace(rawLine)
			if m := markdownHeadingRe.FindStringSubmatch(trimmed); m != nil {
				heading := strings.ToLower(cleanDraftTextLine(m[1]))
				inACSection = strings.Contains(heading, "acceptance") ||
					strings.Contains(heading, "criteria") ||
					strings.Contains(heading, "checklist") ||
					strings.Contains(heading, "requirement") ||
					strings.Contains(heading, "verification") ||
					strings.Contains(heading, "验收") ||
					strings.Contains(heading, "要求")
				continue
			}
			if m := checkboxItemRe.FindStringSubmatch(trimmed); m != nil {
				addItem(m[1])
				continue
			}
			if inACSection {
				if m := bulletItemRe.FindStringSubmatch(trimmed); m != nil {
					addItem(m[1])
					continue
				}
				if m := numberedStepRe.FindStringSubmatch(trimmed); m != nil {
					addItem(m[2])
					continue
				}
			}
			if strings.HasPrefix(strings.ToLower(trimmed), "ac:") {
				addItem(trimmed[3:])
			}
		}
	}
	if len(items) == 0 {
		return ""
	}
	return clampRunes(strings.Join(items, "\n"), 7500)
}

func extractDraftSubtasks(messages []db.ChatMessage) []SynthesizedSubtask {
	type rawStep struct {
		num      int
		text     string
		numbered bool
	}

	parseFromMessage := func(body string) []rawStep {
		var inTaskSection bool
		var sectionSteps []rawStep
		var numberedSteps []rawStep
		for rawLine := range strings.SplitSeq(body, "\n") {
			trimmed := strings.TrimSpace(rawLine)
			if m := markdownHeadingRe.FindStringSubmatch(trimmed); m != nil {
				heading := strings.ToLower(cleanDraftTextLine(m[1]))
				inTaskSection = strings.Contains(heading, "subtask") ||
					strings.Contains(heading, "task") ||
					strings.Contains(heading, "step") ||
					strings.Contains(heading, "plan") ||
					strings.Contains(heading, "breakdown") ||
					strings.Contains(heading, "implementation") ||
					strings.Contains(heading, "子任务") ||
					strings.Contains(heading, "步骤") ||
					strings.Contains(heading, "计划") ||
					strings.Contains(heading, "拆解")
				continue
			}
			if checkboxItemRe.MatchString(trimmed) && !inTaskSection {
				continue
			}
			if m := numberedStepRe.FindStringSubmatch(trimmed); m != nil {
				num, _ := strconv.Atoi(m[1])
				step := rawStep{num: num, text: m[2], numbered: true}
				numberedSteps = append(numberedSteps, step)
				if inTaskSection {
					sectionSteps = append(sectionSteps, step)
				}
				continue
			}
			if inTaskSection {
				if m := bulletItemRe.FindStringSubmatch(trimmed); m != nil {
					sectionSteps = append(sectionSteps, rawStep{text: m[1]})
				}
			}
		}
		if len(sectionSteps) > 0 {
			return sectionSteps
		}
		if len(numberedSteps) >= 2 {
			return numberedSteps
		}
		return nil
	}

	var chosen []rawStep
	// Prefer the most recent assistant message with structured steps, else scan backwards across all turns.
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role != "assistant" {
			continue
		}
		if steps := parseFromMessage(messages[i].Body); len(steps) > 0 {
			chosen = steps
			break
		}
	}
	if len(chosen) == 0 {
		for i := len(messages) - 1; i >= 0; i-- {
			if steps := parseFromMessage(messages[i].Body); len(steps) > 0 {
				chosen = steps
				break
			}
		}
	}
	if len(chosen) == 0 {
		return []SynthesizedSubtask{}
	}
	subtasks := make([]SynthesizedSubtask, 0, min(len(chosen), maxSynthesizedSubtasks))
	explicitStepNums := make(map[int]bool, len(chosen))
	for _, step := range chosen {
		if step.numbered && step.num > 0 {
			explicitStepNums[step.num] = true
		}
	}
	stepNumToIdx := make(map[int]int, len(chosen))
	for i, step := range chosen {
		if len(subtasks) >= maxSynthesizedSubtasks {
			break
		}
		rawText := strings.TrimSpace(mentionMarkupRe.ReplaceAllString(step.text, "$1"))
		title, desc := splitSubtaskTitleDescription(rawText)
		if title == "" {
			continue
		}
		deps := []int{}
		for _, m := range dependsOnClauseRe.FindAllStringSubmatch(rawText, -1) {
			for _, numStr := range depNumberTokenRe.FindAllString(m[1], -1) {
				refNum, err := strconv.Atoi(numStr)
				if err == nil {
					if depIdx, ok := stepNumToIdx[refNum]; ok {
						if !slices.Contains(deps, depIdx) {
							deps = append(deps, depIdx)
						}
					}
				}
			}
		}
		if len(deps) == 0 && len(subtasks) > 0 && step.numbered && sequentialMarkerRe.MatchString(title) {
			deps = append(deps, len(subtasks)-1)
		}
		retainedIdx := len(subtasks)
		if step.numbered && step.num > 0 {
			if _, exists := stepNumToIdx[step.num]; !exists {
				stepNumToIdx[step.num] = retainedIdx
			}
		} else {
			posNum := i + 1
			if !explicitStepNums[posNum] {
				if _, exists := stepNumToIdx[posNum]; !exists {
					stepNumToIdx[posNum] = retainedIdx
				}
			}
		}
		subtasks = append(subtasks, SynthesizedSubtask{
			Title:            clampRunes(title, maxSynthesizedTitleRunes),
			Description:      clampRunes(desc, 4000),
			DependsOnIndices: deps,
		})
	}
	return subtasks
}

func splitSubtaskTitleDescription(raw string) (string, string) {
	cleaned := strings.TrimSpace(raw)
	if cleaned == "" {
		return "", ""
	}
	for _, sep := range []string{" — ", " - ", ": ", "："} {
		if left, right, ok := strings.Cut(cleaned, sep); ok {
			t := cleanDraftTextLine(left)
			d := strings.TrimSpace(right)
			if t != "" && utf8.RuneCountInString(t) <= 120 {
				return t, d
			}
		}
	}
	return cleanDraftTextLine(cleaned), ""
}
