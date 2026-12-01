package service

import (
	"context"
	"errors"

	"github.com/google/uuid"
)

type Actor struct {
	Type string    `json:"type"`
	ID   uuid.UUID `json:"id"`
}

type RunPrincipal struct {
	RunID, AgentID, IssueID, ChatID, WorkspaceID, SquadID uuid.UUID
	Scope                                                 string
	IsGuest                                               bool
	IsChiefOfStaff                                        bool
	IsSquadLeader                                         bool
	TriggerUserID                                         uuid.UUID
	TriggerUserRole                                       string
}

type actorContextKey struct{}
type runPrincipalContextKey struct{}

type runAuthentication struct {
	principal RunPrincipal
	tokenHash string
}

func WithRunPrincipal(ctx context.Context, principal RunPrincipal, rawToken string) context.Context {
	return context.WithValue(ctx, runPrincipalContextKey{}, runAuthentication{principal, runTokenHash(rawToken)})
}

func RunPrincipalFrom(ctx context.Context) (RunPrincipal, bool) {
	authenticated, ok := ctx.Value(runPrincipalContextKey{}).(runAuthentication)
	return authenticated.principal, ok
}

func WithMemberActor(ctx context.Context, userID uuid.UUID) context.Context {
	return context.WithValue(ctx, actorContextKey{}, userID)
}

var errMissingActor = errors.New("missing authenticated actor")

func ActorFromContext(ctx context.Context) (Actor, error) {
	if run, ok := RunPrincipalFrom(ctx); ok {
		return Actor{Type: ActorAgent, ID: run.AgentID}, nil
	}
	id, _ := ctx.Value(actorContextKey{}).(uuid.UUID)
	if id == uuid.Nil {
		return Actor{}, errMissingActor
	}
	return Actor{Type: ActorMember, ID: id}, nil
}
