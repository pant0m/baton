package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"baton/server/pkg/assist"
	db "baton/server/pkg/db/generated"
)

var (
	ErrChatSuggestionsUnavailable = errors.New("chat suggestions are unavailable for this reply")
	ErrChatAssistFailed           = errors.New("chat assist could not generate suggestions")
)

func (s *ChatService) SetAssist(client *assist.Client) {
	s.assist = client
	if client.Enabled() && s.Runs != nil {
		s.Runs.OnCommittedChatReply = s.startAssistSuggestions
	}
}

func (s *ChatService) runChatAssist(ctx context.Context, operation string, work func(context.Context) error) {
	go func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 25*time.Second)
		defer cancel()
		defer func() {
			if r := recover(); r != nil && s.logger != nil {
				s.logger.Error("automatic chat assist panicked", "operation", operation, "panic", fmt.Sprint(r))
			}
		}()
		if err := work(ctx); err != nil && s.logger != nil {
			s.logger.Warn("automatic chat assist failed", "operation", operation, "reason", assist.FailureReason(err))
		}
	}()
}

func (s *ChatService) startAssistSuggestions(ctx context.Context, reply db.ChatMessage) {
	if strings.TrimSpace(reply.Body) == "" {
		return
	}
	s.assistPending.Store(reply.ID, struct{}{})
	s.runChatAssist(ctx, "suggestions", func(ctx context.Context) error {
		var loadedChat db.Chat
		var savedOK bool
		defer func() {
			s.assistPending.Delete(reply.ID)
			// On failure or early exit, still notify subscribed clients so pending skeletons clear immediately.
			if !savedOK && loadedChat.ID != uuid.Nil {
				s.publishScoped(loadedChat.WorkspaceID, Actor{Type: ActorAgent, ID: reply.AuthorID}, chatAudience(loadedChat), EventChatMessageChanged, reply)
			}
		}()
		chat, err := s.queries.GetChatInternal(ctx, db.GetChatInternalParams{WorkspaceID: reply.WorkspaceID, ID: reply.ChatID})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read chat for assist suggestions: %w", err)
		}
		if chat.DocID.Valid || chat.ArchivedAt.Valid {
			return nil
		}
		loadedChat = chat
		items, err := s.generateAssistSuggestions(ctx, reply, nil)
		if err != nil {
			return err
		}
		if _, err := s.saveAssistSuggestions(ctx, uuid.Nil, reply, items); err != nil {
			return err
		}
		savedOK = true
		return nil
	})
}

func (s *ChatService) generateAssistSuggestions(ctx context.Context, reply db.ChatMessage, previous []string) ([]assist.Suggestion, error) {
	message, err := s.queries.GetChatAssistUserBody(ctx, db.GetChatAssistUserBodyParams{
		WorkspaceID: reply.WorkspaceID, ChatID: reply.ChatID, TurnSeq: reply.TurnSeq, RunID: reply.RunID,
	})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("read member message for assist suggestions: %w", err)
	}
	return s.assist.Suggestions(ctx, reply.ChatID, message, reply.Body, previous)
}

func (s *ChatService) RefreshSuggestions(ctx context.Context, wsID, userID, chatID, messageID uuid.UUID) (ChatSuggestionBatch, error) {
	if !s.assist.Enabled() {
		return ChatSuggestionBatch{}, ErrChatSuggestionsUnavailable
	}
	reply, err := s.suggestionReply(ctx, wsID, userID, chatID)
	if err != nil {
		return ChatSuggestionBatch{}, err
	}
	if reply.ID != messageID || len(reply.AssistFollowUps) == 0 {
		return ChatSuggestionBatch{}, ErrChatSuggestionsUnavailable
	}
	batch, err := chatSuggestionBatch(reply, true)
	if err != nil {
		return ChatSuggestionBatch{}, err
	}
	previous := make([]string, 0, len(batch.Suggestions))
	for _, item := range batch.Suggestions {
		previous = append(previous, item.Label)
	}
	items, err := s.generateAssistSuggestions(ctx, reply, previous)
	if err != nil {
		if s.logger != nil {
			s.logger.Warn("manual chat assist failed", "operation", "suggestions")
		}
		return ChatSuggestionBatch{}, ErrChatAssistFailed
	}
	saved, err := s.saveAssistSuggestions(ctx, userID, reply, items)
	if err != nil {
		return ChatSuggestionBatch{}, err
	}
	return chatSuggestionBatch(saved, true)
}

func (s *ChatService) saveAssistSuggestions(ctx context.Context, userID uuid.UUID, reply db.ChatMessage, items []assist.Suggestion) (db.ChatMessage, error) {
	payload, err := json.Marshal(items)
	if err != nil {
		return db.ChatMessage{}, fmt.Errorf("encode assist suggestions: %w", err)
	}
	var chat db.Chat
	var saved db.ChatMessage
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		var err error
		if userID == uuid.Nil {
			chat, err = q.LockChatInternal(ctx, db.LockChatInternalParams{WorkspaceID: reply.WorkspaceID, ID: reply.ChatID})
		} else {
			chat, _, err = lockMemberChat(ctx, q, reply.WorkspaceID, userID, reply.ChatID)
		}
		if err != nil {
			return chatLookupError(err)
		}
		if chat.DocID.Valid || chat.ArchivedAt.Valid {
			return ErrChatSuggestionsUnavailable
		}
		if userID != uuid.Nil {
			latest, err := q.GetLatestChatTurnMessage(ctx, db.GetLatestChatTurnMessageParams{WorkspaceID: reply.WorkspaceID, ChatID: reply.ChatID})
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("recheck latest chat reply: %w", err)
			}
			if latest.ID != reply.ID {
				return ErrChatSuggestionsUnavailable
			}
		}
		saved, err = q.SetChatAssistFollowUps(ctx, db.SetChatAssistFollowUpsParams{
			WorkspaceID: reply.WorkspaceID, ChatID: reply.ChatID, ID: reply.ID, Suggestions: payload, Previous: reply.AssistFollowUps,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrChatSuggestionsUnavailable
		}
		if err != nil {
			return fmt.Errorf("save assist suggestions: %w", err)
		}
		return nil
	})
	if err != nil {
		return db.ChatMessage{}, err
	}
	s.publishScoped(chat.WorkspaceID, Actor{Type: ActorAgent, ID: reply.AuthorID}, chatAudience(chat), EventChatMessageChanged, saved)
	return saved, nil
}
