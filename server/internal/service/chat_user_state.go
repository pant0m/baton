package service

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

func (s *ChatService) Summary(ctx context.Context, wsID, userID uuid.UUID) (db.GetChatSummaryRow, error) {
	if _, err := chatMember(ctx, s.queries, wsID, userID); err != nil {
		return db.GetChatSummaryRow{}, err
	}
	summary, err := s.queries.GetChatSummary(ctx, db.GetChatSummaryParams{WorkspaceID: wsID, UserID: userID})
	if err != nil {
		return summary, fmt.Errorf("get chat summary: %w", err)
	}
	return summary, nil
}

func (s *ChatService) MarkRead(ctx context.Context, wsID, userID, chatID, messageID uuid.UUID) error {
	return s.updateUserState(ctx, wsID, userID, chatID, func(q *db.Queries) (int64, error) {
		msg, err := q.GetChatMessageInternal(ctx, db.GetChatMessageInternalParams{WorkspaceID: wsID, ChatID: chatID, ID: messageID})
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && (msg.Role != "assistant" || msg.Status != "committed")) {
			return 0, ErrValidation{Field: "message_id", Message: "expected a committed assistant reply in this chat"}
		}
		if err != nil {
			return 0, fmt.Errorf("read chat message: %w", err)
		}
		updated, err := q.MarkChatRead(ctx, db.MarkChatReadParams{
			WorkspaceID: wsID, ChatID: chatID, UserID: userID,
			LastReadAt: pgconv.Timestamptz(msg.CreatedAt), LastReadTurnSeq: pgconv.Int8(msg.TurnSeq),
		})
		if err != nil {
			return 0, fmt.Errorf("mark chat read: %w", err)
		}
		return updated, nil
	})
}

func (s *ChatService) SetPinned(ctx context.Context, wsID, userID, chatID uuid.UUID, pinned bool) error {
	return s.updateUserState(ctx, wsID, userID, chatID, func(q *db.Queries) (int64, error) {
		updated, err := q.SetChatPinned(ctx, db.SetChatPinnedParams{
			WorkspaceID: wsID, ChatID: chatID, UserID: userID, PinnedAt: pgconv.TimestamptzIf(s.now(), pinned),
		})
		if err != nil {
			return 0, fmt.Errorf("set chat pin: %w", err)
		}
		return updated, nil
	})
}

func (s *ChatService) updateUserState(ctx context.Context, wsID, userID, chatID uuid.UUID, update func(*db.Queries) (int64, error)) error {
	var updated int64
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if _, _, err := lockMemberChat(ctx, q, wsID, userID, chatID); err != nil {
			return err
		}
		var err error
		updated, err = update(q)
		return err
	})
	if err == nil && updated > 0 {
		s.publishScoped(wsID, Actor{Type: ActorMember, ID: userID}, &userID, EventChatViewChanged, nil)
	}
	return err
}
