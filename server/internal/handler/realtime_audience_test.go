package handler

import (
	"testing"

	"github.com/google/uuid"

	"baton/server/internal/service"
	db "baton/server/pkg/db/generated"
)

func TestRealtimeEncoderDropsChatEventsWithoutAnAudience(t *testing.T) {
	t.Parallel()
	chatID := uuid.New()
	owner := uuid.New()
	for _, event := range []service.Event{
		{Type: service.EventChatChanged, Value: db.Chat{ID: chatID}},
		{Type: service.EventChatDeleted, Value: chatID},
		{Type: service.EventChatMessageChanged, Value: db.ChatMessage{ChatID: chatID}},
		{Type: service.EventRunChanged, Value: service.RunChanged{Scope: "chat", ChatID: &chatID}},
		{Type: service.EventRunEventCreated, Value: service.RunEventCreated{ChatID: &chatID}},
		{Type: service.EventRunInputChanged, Value: service.RunInputChanged{Scope: "chat", ChatID: &chatID}},
	} {
		t.Run(event.Type, func(t *testing.T) {
			if payload, err := realtimePayload(event); err == nil || payload != nil {
				t.Fatalf("encoded chat event without an audience: %+v (%v)", payload, err)
			}
			event.UserID = &owner
			if payload, err := realtimePayload(event); err != nil || payload == nil {
				t.Fatalf("failed to encode chat event with an audience: %+v (%v)", payload, err)
			}
		})
	}
}
