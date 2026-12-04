package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	db "baton/server/pkg/db/generated"
)

func (s *ChatService) startAssistTitle(ctx context.Context, chat db.Chat, body string) {
	if !s.assist.Enabled() || chat.DocID.Valid || strings.TrimSpace(body) == "" {
		return
	}
	s.runChatAssist(ctx, "title", func(ctx context.Context) error {
		title, err := s.assist.Title(ctx, chat.ID, body)
		if err != nil {
			return err
		}
		updated, err := s.queries.SetChatAutomaticTitle(ctx, db.SetChatAutomaticTitleParams{
			WorkspaceID: chat.WorkspaceID, ID: chat.ID, OldTitle: chat.Title, NewTitle: title,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("save assist title: %w", err)
		}
		s.publishChat(updated, updated.OwnerUserID)
		return nil
	})
}
