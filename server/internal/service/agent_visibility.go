package service

import (
	"context"

	"github.com/google/uuid"

	db "baton/server/pkg/db/generated"
)

const (
	AgentVisibilityWorkspace = "workspace"
	AgentVisibilityPrivate   = "private"
)

func agentRequester(ctx context.Context, actor Actor) uuid.UUID {
	if run, ok := RunPrincipalFrom(ctx); ok {
		return run.TriggerUserID
	}
	if actor.Type == ActorMember {
		return actor.ID
	}
	if viewer, ok := ViewerFromContext(ctx); ok {
		return viewer.UserID
	}
	return uuid.Nil
}

func canAccessAgent(agent db.Agent, userID uuid.UUID) bool {
	return agent.Visibility != AgentVisibilityPrivate || (userID != uuid.Nil && agent.CreatedBy == userID)
}
