package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"baton/server/pkg/assist"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

type ChatSuggestion struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Prompt  string `json:"prompt"`
	Primary bool   `json:"primary"`
}

type ChatSuggestionBatch struct {
	MessageID   *uuid.UUID       `json:"message_id"`
	Suggestions []ChatSuggestion `json:"suggestions"`
	CanRefresh  bool             `json:"can_refresh"`
	Pending     bool             `json:"pending,omitempty"`
}

func (s *ChatService) Suggestions(ctx context.Context, wsID, userID, chatID uuid.UUID) (ChatSuggestionBatch, error) {
	reply, err := s.suggestionReply(ctx, wsID, userID, chatID)
	if err != nil {
		return ChatSuggestionBatch{}, err
	}
	batch, err := chatSuggestionBatch(reply, s.assist.Enabled())
	if err != nil {
		return ChatSuggestionBatch{}, err
	}
	if s.assist.Enabled() && reply.ID != uuid.Nil && len(batch.Suggestions) == 0 {
		if _, pending := s.assistPending.Load(reply.ID); pending {
			batch.Pending = true
		}
	}
	return batch, nil
}

func (s *ChatService) suggestionReply(ctx context.Context, wsID, userID, chatID uuid.UUID) (db.ChatMessage, error) {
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
	if reply.Role != "assistant" || reply.Status != "committed" || strings.TrimSpace(reply.Body) == "" {
		return db.ChatMessage{}, err
	}
	return reply, err
}

func chatSuggestionBatch(reply db.ChatMessage, enabled bool) (ChatSuggestionBatch, error) {
	batch := ChatSuggestionBatch{Suggestions: make([]ChatSuggestion, 0, 3)}
	if reply.ID == uuid.Nil {
		return batch, nil
	}
	batch.MessageID = &reply.ID
	if enabled {
		if len(reply.AssistFollowUps) == 0 {
			return batch, nil
		}
		var suggestions []assist.Suggestion
		if json.Unmarshal(reply.AssistFollowUps, &suggestions) != nil {
			return ChatSuggestionBatch{}, errors.New("decode saved assist suggestions")
		}
		for i, suggestion := range suggestions {
			batch.Suggestions = append(batch.Suggestions, ChatSuggestion{
				ID: "followup-" + strconv.Itoa(i+1), Label: suggestion.Label, Prompt: suggestion.Prompt, Primary: suggestion.Primary,
			})
		}
		batch.CanRefresh = len(batch.Suggestions) > 0
		return batch, nil
	}
	for i, prompt := range reply.FollowUps[:min(3, len(reply.FollowUps))] {
		batch.Suggestions = append(batch.Suggestions, ChatSuggestion{ID: "followup-" + strconv.Itoa(i+1), Label: prompt, Prompt: prompt})
	}
	return batch, nil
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
