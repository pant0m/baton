package service

import (
	"context"
	"fmt"
	"slices"

	"github.com/google/uuid"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

const (
	AgentVisibilityWorkspace = "workspace"
	AgentVisibilityMembers   = "members"
	AgentVisibilityPrivate   = "private"
)

func agentRequester(ctx context.Context, actor Actor) uuid.UUID {
	if run, ok := RunPrincipalFrom(ctx); ok {
		return run.ActiveOriginUserID()
	}
	if actor.Type == ActorMember {
		return actor.ID
	}
	if viewer, ok := ViewerFromContext(ctx); ok {
		return viewer.UserID
	}
	return uuid.Nil
}

func canAccessAgent(ctx context.Context, q *db.Queries, agent db.Agent, userID uuid.UUID) (bool, error) {
	switch agent.Visibility {
	case AgentVisibilityWorkspace:
		return true, nil
	case AgentVisibilityPrivate:
		return userID != uuid.Nil && agent.CreatedBy == userID, nil
	case AgentVisibilityMembers:
		visible, err := q.AgentVisibleToMember(ctx, db.AgentVisibleToMemberParams{
			WorkspaceID: agent.WorkspaceID, AgentID: agent.ID, CreatorID: agent.CreatedBy, ViewerID: userID,
		})
		if err != nil {
			return false, fmt.Errorf("read named agent access: %w", err)
		}
		return visible, nil
	default:
		return false, nil
	}
}

func requireAgentAccess(ctx context.Context, q *db.Queries, agent db.Agent, userID uuid.UUID, denied error) error {
	visible, err := canAccessAgent(ctx, q, agent, userID)
	if err != nil {
		return err
	}
	if !visible {
		return denied
	}
	return nil
}

// Hold the proposed recipients before ranked locks so a departing member cannot leave a stale grant.
func lockAgentShareRecipients(ctx context.Context, q *db.Queries, wsID uuid.UUID, users *[]uuid.UUID) error {
	if users == nil || len(*users) == 0 {
		return nil
	}
	if _, err := q.LockAgentShareRecipients(ctx, db.LockAgentShareRecipientsParams{WorkspaceID: wsID, UserIds: *users}); err != nil {
		return fmt.Errorf("lock agent share recipients: %w", err)
	}
	return nil
}

func replaceAgentShares(ctx context.Context, q *db.Queries, row db.Agent, requested *[]uuid.UUID) error {
	if requested == nil && row.Visibility == AgentVisibilityMembers {
		return nil
	}
	if requested != nil && len(*requested) > 0 && row.Visibility != AgentVisibilityMembers {
		return ErrValidation{Field: "shared_user_ids", Message: "shared users require members visibility"}
	}
	if err := q.DeleteAgentSharedMembers(ctx, db.DeleteAgentSharedMembersParams{WorkspaceID: row.WorkspaceID, AgentID: row.ID}); err != nil {
		return fmt.Errorf("clear shared agent users: %w", err)
	}
	if requested == nil || len(*requested) == 0 {
		return nil
	}
	users := slices.Compact(sortUUIDs(slices.Clone(*requested)))
	users = slices.DeleteFunc(users, func(id uuid.UUID) bool { return id == row.CreatedBy })
	found, err := q.ListShareableMemberUserIDs(ctx, db.ListShareableMemberUserIDsParams{WorkspaceID: row.WorkspaceID, UserIds: users})
	if err != nil {
		return fmt.Errorf("check agent share recipients: %w", err)
	}
	if len(found) != len(users) {
		return ErrValidation{Field: "shared_user_ids", Message: "each user must be a non-guest member of this workspace"}
	}
	if err := q.InsertAgentSharedMembers(ctx, db.InsertAgentSharedMembersParams{WorkspaceID: row.WorkspaceID, AgentID: row.ID, UserIds: users}); err != nil {
		return fmt.Errorf("insert shared agent users: %w", err)
	}
	return nil
}

func (s *AgentService) agentDetailResponse(ctx context.Context, q *db.Queries, row db.Agent) (AgentResponse, error) {
	online, err := runtimeOnline(ctx, q, row.WorkspaceID, pgconv.PtrUUID(row.RuntimeID), s.now())
	if err != nil {
		return AgentResponse{}, err
	}
	view, err := agentResponse(row, online)
	if err != nil || row.Visibility != AgentVisibilityMembers {
		return view, err
	}
	actor, _ := ActorFromContext(ctx)
	userID := agentRequester(ctx, actor)
	role, err := memberRole(ctx, q, row.WorkspaceID, userID)
	if err != nil {
		return AgentResponse{}, err
	}
	if userID == row.CreatedBy || CanAdministerWorkspace(role) {
		ids, err := q.ListAgentSharedUserIDs(ctx, db.ListAgentSharedUserIDsParams{WorkspaceID: row.WorkspaceID, AgentID: row.ID})
		if err != nil {
			return AgentResponse{}, fmt.Errorf("read agent share recipients: %w", err)
		}
		view.SharedUserIDs = &ids
	}
	return view, nil
}
