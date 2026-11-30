package service

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	db "baton/server/pkg/db/generated"
)

var (
	ErrMemberNotFound  = errors.New("workspace member not found")
	ErrMemberForbidden = errors.New("workspace member change is forbidden")
	ErrLastOwner       = errors.New("workspace must retain at least one owner")
)

func (s *WorkspaceService) UpdateMemberRole(ctx context.Context, wsID, actorID, userID uuid.UUID, role string) (db.ListWorkspaceMembersRow, error) {
	if role != RoleOwner && role != RoleAdmin && role != RoleMember {
		return db.ListWorkspaceMembersRow{}, ErrValidation{Field: "role", Message: "role must be owner, admin, or member"}
	}
	var result db.ListWorkspaceMembersRow
	err := s.changeMember(ctx, wsID, actorID, userID, role, func(q *db.Queries, member db.Member) error {
		user, err := q.GetUserByID(ctx, userID)
		if err != nil {
			return err
		}
		if member.Role != role {
			member, err = q.UpdateMemberRole(ctx, db.UpdateMemberRoleParams{WorkspaceID: wsID, UserID: userID, Role: role})
			if err != nil {
				return err
			}
		}
		result = db.ListWorkspaceMembersRow{UserID: userID, Name: user.Name, Email: user.Email, Avatar: user.Avatar, Role: role, CreatedAt: member.CreatedAt}
		return nil
	})
	return result, err
}

func (s *WorkspaceService) RemoveMember(ctx context.Context, wsID, actorID, userID uuid.UUID) error {
	return s.changeMember(ctx, wsID, actorID, userID, "", func(q *db.Queries, _ db.Member) error {
		_, err := q.DeleteMember(ctx, db.DeleteMemberParams{WorkspaceID: wsID, UserID: userID})
		return err
	})
}

func (s *WorkspaceService) changeMember(ctx context.Context, wsID, actorID, userID uuid.UUID, role string, change func(*db.Queries, db.Member) error) error {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		members, err := q.LockWorkspaceMembersForUpdate(ctx, wsID)
		if err != nil {
			return err
		}
		actor := findWorkspaceMember(members, actorID)
		if actor.Role == "" || (!CanAdministerWorkspace(actor.Role) && (role != "" || actorID != userID)) {
			return ErrMemberForbidden
		}
		target := findWorkspaceMember(members, userID)
		if target.Role == "" {
			return ErrMemberNotFound
		}
		if actor.Role != RoleOwner && (role == RoleOwner || target.Role == RoleOwner) {
			return ErrMemberForbidden
		}
		if target.Role == RoleOwner && role != RoleOwner {
			owners := 0
			for _, member := range members {
				if member.Role == RoleOwner {
					owners++
				}
			}
			if owners == 1 {
				return ErrLastOwner
			}
		}
		return change(q, target)
	})
	if err != nil {
		return fmt.Errorf("change workspace member: %w", err)
	}
	if role == "" && s.OnMemberRemoved != nil {
		s.OnMemberRemoved(wsID, userID)
	}
	s.publish(wsID, Actor{Type: ActorMember, ID: actorID}, EventMemberChanged, userID)
	return nil
}

func findWorkspaceMember(members []db.Member, userID uuid.UUID) db.Member {
	for _, member := range members {
		if member.UserID == userID {
			return member
		}
	}
	return db.Member{}
}

func lockWorkspaceAdmin(ctx context.Context, q *db.Queries, wsID, userID uuid.UUID) error {
	members, err := q.LockWorkspaceMembersForUpdate(ctx, wsID)
	if err != nil {
		return err
	}
	if !CanAdministerWorkspace(findWorkspaceMember(members, userID).Role) {
		return ErrMemberForbidden
	}
	return nil
}
