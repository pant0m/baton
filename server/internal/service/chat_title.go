package service

import (
	"context"
	"errors"
	"fmt"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	db "baton/server/pkg/db/generated"
)

func (s *ChatService) SetAutomaticTitle(ctx context.Context, ws, id uuid.UUID, title string) (bool, error) {
	run, ok := RunPrincipalFrom(ctx)
	if !ok || run.Scope != "chat" || run.WorkspaceID != ws || run.ChatID != id {
		return false, ErrRunForbidden
	}
	title, err := chatTitle(title)
	if err != nil || title == "" || utf8.RuneCountInString(title) > 20 {
		return false, ErrValidation{Field: "title", Message: "expected 1 to 20 characters without controls"}
	}

	var updated db.Chat
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		chat, err := q.LockChatInternal(ctx, db.LockChatInternalParams{WorkspaceID: ws, ID: id})
		if err != nil {
			return chatLookupError(err)
		}
		if chat.DocID.Valid {
			return ErrRunForbidden
		}
		if chat.ArchivedAt.Valid {
			return ErrChatArchived
		}
		if err := fenceRunTokenWrite(ctx, q, ws, s.now); err != nil {
			return err
		}
		updated, err = q.SetChatAutomaticTitle(ctx, db.SetChatAutomaticTitleParams{WorkspaceID: ws, ID: id, Title: title})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("set automatic chat title: %w", err)
		}
		return nil
	})
	if err != nil {
		return false, err
	}
	if updated.ID == uuid.Nil {
		return false, nil
	}
	s.publishScoped(ws, Actor{Type: ActorAgent, ID: run.AgentID}, chatAudience(updated), EventChatChanged, updated)
	return true, nil
}
