package service

import (
	"context"

	"github.com/google/uuid"
)

type Actor struct {
	Type string
	ID   uuid.UUID
}

type actorContextKey struct{}

func WithMemberActor(ctx context.Context, userID uuid.UUID) context.Context {
	return context.WithValue(ctx, actorContextKey{}, userID)
}

func ActorFromContext(ctx context.Context) Actor {
	id, _ := ctx.Value(actorContextKey{}).(uuid.UUID)
	return Actor{Type: "member", ID: id}
}
