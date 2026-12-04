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

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

type ChatSuggestion struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	Prompt string `json:"prompt"`
}

func (s *ChatService) Suggestions(ctx context.Context, wsID, userID, chatID uuid.UUID) ([]ChatSuggestion, error) {
	var reply db.ChatMessage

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

		reply, err = q.GetLatestChatTurnMessage(ctx, db.GetLatestChatTurnMessageParams{
			WorkspaceID: wsID,
			ChatID:      chatID,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read latest chat turn for suggestions: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	suggestions := make([]ChatSuggestion, 0, 3)
	if reply.Role != "assistant" || reply.Status != "committed" || strings.TrimSpace(reply.Body) == "" {
		return suggestions, nil
	}
	for i, prompt := range reply.FollowUps[:min(3, len(reply.FollowUps))] {
		suggestions = append(suggestions, ChatSuggestion{ID: "followup-" + strconv.Itoa(i+1), Label: prompt, Prompt: prompt})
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
