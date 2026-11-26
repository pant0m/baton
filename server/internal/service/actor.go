package service

import (
	"context"
	"errors"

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

var errMissingActor = errors.New("missing authenticated actor")

func ActorFromContext(ctx context.Context) (Actor, error) {
	id, _ := ctx.Value(actorContextKey{}).(uuid.UUID)
	if id == uuid.Nil {
		return Actor{}, errMissingActor
	}
	return Actor{Type: "member", ID: id}, nil
}
