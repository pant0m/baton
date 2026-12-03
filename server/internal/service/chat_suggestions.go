package service

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

type ChatSuggestion struct {
	ID     string `json:"id"`
	Label  string `json:"label,omitempty"`
	Prompt string `json:"prompt,omitempty"`
	Action string `json:"action,omitempty"`
	Topic  string `json:"topic,omitempty"`
}

func (s *ChatService) Suggestions(ctx context.Context, wsID, userID, chatID uuid.UUID, refresh uint64) ([]ChatSuggestion, error) {
	var reply db.ChatMessage
	var topic string

	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if _, err := chatMember(ctx, q, wsID, userID); err != nil {
			return err
		}
		chat, err := q.GetChat(ctx, db.GetChatParams{
			WorkspaceID: wsID,
			OwnerUserID: userID,
			ID:          chatID,
		})
		if err != nil {
			return chatLookupError(err)
		}
		if chat.DocID.Valid || chat.ArchivedAt.Valid {
			return nil
		}
		unfinished, err := q.ListUnfinishedChatRuns(ctx, db.ListUnfinishedChatRunsParams{
			WorkspaceID: wsID,
			ChatID:      pgconv.UUID(chatID),
		})
		if err != nil {
			return fmt.Errorf("list unfinished runs for suggestions: %w", err)
		}
		if len(unfinished) > 0 {
			return nil
		}

		msgs, err := q.ListLatestChatTurnMessages(ctx, db.ListLatestChatTurnMessagesParams{
			WorkspaceID: wsID,
			ChatID:      chatID,
		})
		if err != nil {
			return fmt.Errorf("list messages for suggestions: %w", err)
		}
		if len(msgs) == 0 || msgs[0].Role != "assistant" {
			return nil
		}
		reply = msgs[0]
		if len(msgs) == 2 && msgs[1].TurnSeq == reply.TurnSeq && msgs[1].Role == "user" {
			topic = summarizeContextText(NeutralDocMentions(msgs[1].Body), 120)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	suggestions := make([]ChatSuggestion, 0, 3)
	if reply.Status != "committed" || strings.TrimSpace(reply.Body) == "" {
		return suggestions, nil
	}
	alternate := refresh%2 != 0
	if !alternate && len(reply.FollowUps) > 0 {
		for i, question := range reply.FollowUps[:min(3, len(reply.FollowUps))] {
			suggestions = append(suggestions, ChatSuggestion{ID: "followup-" + strconv.Itoa(i+1), Label: question, Prompt: question})
		}
		return suggestions, nil
	}
	if topic == "" {
		topic = summarizeContextText(NeutralDocMentions(reply.Body), 120)
	}
	actions := [3]string{"next_steps", "verify", "risks"}
	if alternate {
		actions = [3]string{"summarize", "alternatives", "example"}
	}
	for _, action := range actions {
		suggestions = append(suggestions, ChatSuggestion{ID: action, Action: action, Topic: topic})
	}
	return suggestions, nil
}

var followUpListPrefix = regexp.MustCompile(`^(?:[-*]|[0-9]+\.)(?:[ \t]+|$)|^[0-9]+\)`)

func splitChatFollowUps(body string) (string, []string) {
	const startTag, endTag = "<baton-followups>", "</baton-followups>"
	const maxFollowUps, maxQuestionRunes = 3, 200

	start := strings.LastIndex(body, startTag)
	if start < 0 {
		return body, nil
	}
	block, trailing, closed := strings.Cut(body[start+len(startTag):], endTag)
	if closed && strings.TrimSpace(trailing) != "" {
		return body, nil
	}
	clean := strings.TrimRightFunc(body[:start], unicode.IsSpace)
	if !closed {
		return clean, nil
	}

	followUps := make([]string, 0, maxFollowUps)
	for line := range strings.SplitSeq(block, "\n") {
		question := strings.TrimSpace(followUpListPrefix.ReplaceAllString(strings.TrimSpace(line), ""))
		if question == "" {
			continue
		}
		runes := []rune(question)
		if len(runes) > maxQuestionRunes {
			question = string(runes[:maxQuestionRunes])
		}
		if slices.Contains(followUps, question) {
			continue
		}
		followUps = append(followUps, question)
		if len(followUps) == maxFollowUps {
			break
		}
	}
	return clean, followUps
}
