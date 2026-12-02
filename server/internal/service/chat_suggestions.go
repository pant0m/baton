package service

import (
	"context"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

type ChatSuggestion struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	Prompt string `json:"prompt"`
}

func (s *ChatService) Suggestions(ctx context.Context, wsID, userID, chatID uuid.UUID) ([]ChatSuggestion, error) {
	var chat db.Chat
	var latestAssistantBody string
	var hasAssistant bool
	var hasActiveRun bool

	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if _, err := chatMember(ctx, q, wsID, userID); err != nil {
			return err
		}
		loaded, err := q.GetChat(ctx, db.GetChatParams{
			WorkspaceID: wsID,
			OwnerUserID: userID,
			ID:          chatID,
		})
		if err != nil {
			return chatLookupError(err)
		}
		chat = loaded

		unfinished, err := q.ListUnfinishedChatRuns(ctx, db.ListUnfinishedChatRunsParams{
			WorkspaceID: wsID,
			ChatID:      pgconv.UUID(chatID),
		})
		if err != nil {
			return err
		}
		if len(unfinished) > 0 {
			hasActiveRun = true
			return nil
		}

		msgs, err := q.ListChatMessages(ctx, db.ListChatMessagesParams{
			WorkspaceID:   wsID,
			OwnerUserID:   userID,
			ID:            chatID,
			BeforeTurnSeq: pgtype.Int8{},
			PageSize:      10,
		})
		if err != nil {
			return err
		}
		if len(msgs) == 0 {
			return nil
		}
		// ListChatMessages orders DESC by turn_seq, created_at, id.
		// Within the same turn_seq, user and assistant messages may share the same timestamp;
		// locate the committed assistant reply on the latest turn_seq.
		latestTurnSeq := msgs[0].TurnSeq
		for _, m := range msgs {
			if m.TurnSeq != latestTurnSeq {
				break
			}
			if m.Role == "assistant" {
				if m.Status == "committed" {
					latestAssistantBody = NeutralDocMentions(m.Body)
					hasAssistant = true
				}
				break
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if hasActiveRun || !hasAssistant {
		return []ChatSuggestion{}, nil
	}
	body := strings.TrimSpace(latestAssistantBody)
	if body == "" {
		return []ChatSuggestion{}, nil
	}
	return buildContextualChatSuggestions(chat.Title, body), nil
}

func stripFencedCodeBlocks(s string) string {
	var b strings.Builder
	inFence := false
	for line := range strings.SplitSeq(s, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			inFence = !inFence
			continue
		}
		if !inFence {
			b.WriteString(line)
			b.WriteByte('\n')
		}
	}
	return b.String()
}

func isCJKText(s string) bool {
	prose := stripFencedCodeBlocks(s)
	cjk := 0
	for _, r := range prose {
		if unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hiragana, r) || unicode.Is(unicode.Katakana, r) || unicode.Is(unicode.Hangul, r) {
			cjk++
		}
	}
	return cjk >= 2 || (cjk == 1 && !hasLatinLetters(prose))
}

func extractAssistantTopic(chatTitle, body string) string {
	for line := range strings.SplitSeq(body, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "#") {
			heading := strings.TrimSpace(strings.TrimLeft(trimmed, "#"))
			if heading != "" && utf8.RuneCountInString(heading) <= 48 {
				return heading
			}
		}
	}
	title := strings.TrimSpace(chatTitle)
	if title != "" && utf8.RuneCountInString(title) <= 48 {
		return title
	}
	return ""
}

func buildContextualChatSuggestions(chatTitle, body string) []ChatSuggestion {
	cjk := isCJKText(body) || (!hasLatinLetters(body) && isCJKText(chatTitle))
	lower := strings.ToLower(body)
	hasCode := strings.Contains(body, "```") || strings.Contains(lower, "func ") || strings.Contains(lower, "function ") || strings.Contains(lower, "select ")
	hasPlan := strings.Contains(body, "\n1.") || strings.Contains(body, "\n- ") || strings.Contains(lower, "step ") || strings.Contains(body, "步骤") || strings.Contains(body, "方案")
	hasErrorOrBug := strings.Contains(lower, "error") || strings.Contains(lower, "bug") || strings.Contains(lower, "fix") || strings.Contains(body, "报错") || strings.Contains(body, "修复") || strings.Contains(body, "异常")
	topic := extractAssistantTopic(chatTitle, body)

	var out []ChatSuggestion
	add := func(id, label, prompt string) {
		if len(out) >= 3 {
			return
		}
		out = append(out, ChatSuggestion{ID: id, Label: label, Prompt: prompt})
	}

	if cjk {
		if hasCode {
			add("sug-tests", "补充单元测试", "请为上述代码实现补充完整的单元测试与边界异常用例。")
		}
		if hasErrorOrBug {
			add("sug-root-cause", "排查根因与回归", "请进一步分析该问题的根本原因，并给出防止回归的检查清单。")
		}
		if hasPlan {
			add("sug-issues", "拆分为可执行任务", "请将上述方案拆分为可独立交付的子任务，并明确每项的验收标准。")
		}
		if topic != "" {
			add("sug-risks", "评估边界与风险", "请针对「"+topic+"」检查潜在的并发、安全与性能边界风险。")
		} else {
			add("sug-risks", "评估边界与风险", "请检查上述内容是否存在潜在的并发、安全或性能边界风险。")
		}
		add("sug-doc", "整理为技术文档", "请将以上结论整理为结构清晰的工作区文档摘要。")
		add("sug-next", "给出下一步行动", "基于当前结论，请列出优先级最高的下一步执行计划。")
		return out
	}

	if hasCode {
		add("sug-tests", "Add unit tests", "Write comprehensive unit tests and edge-case coverage for the implementation above.")
	}
	if hasErrorOrBug {
		add("sug-root-cause", "Verify root cause", "Analyze potential regression paths for this fix and list verification steps.")
	}
	if hasPlan {
		add("sug-issues", "Break into issues", "Break the plan above into actionable issues with clear acceptance criteria.")
	}
	if topic != "" {
		add("sug-risks", "Review edge cases", "Check \""+topic+"\" for concurrency, security, and performance edge cases.")
	} else {
		add("sug-risks", "Review edge cases", "Review the response above for concurrency, security, and performance edge cases.")
	}
	add("sug-doc", "Draft documentation", "Summarize the conclusions above into a concise technical specification.")
	add("sug-next", "Recommend next steps", "List the highest-priority next steps to execute based on this discussion.")
	return out
}

func hasLatinLetters(s string) bool {
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
			return true
		}
	}
	return false
}
