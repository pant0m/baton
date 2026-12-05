package service

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

var (
	ErrMemberNotFound  = errors.New("workspace member not found")
	ErrMemberForbidden = errors.New("workspace member change is forbidden")
	ErrLastOwner       = errors.New("workspace must retain at least one owner")
)

func (s *WorkspaceService) UpdateMemberRole(ctx context.Context, wsID, actorID, userID uuid.UUID, role string) (db.ListWorkspaceMembersRow, error) {
	if role != RoleOwner && role != RoleAdmin && role != RoleMember && role != RoleGuest {
		return db.ListWorkspaceMembersRow{}, ErrValidation{Field: "role", Message: "role must be owner, admin, member, or guest"}
	}
	var result db.ListWorkspaceMembersRow
	promoted := false
	err := s.changeMember(ctx, wsID, actorID, userID, role, func(q *db.Queries, member db.Member) error {
		// Guests join through a guest invite; a member keeps the work they already own.
		if role == RoleGuest && member.Role != RoleGuest {
			return ErrValidation{Field: "role", Message: "a member cannot become a guest; invite a guest instead"}
		}
		user, err := q.GetUserByID(ctx, userID)
		if err != nil {
			return err
		}
		promoted = member.Role == RoleGuest && role != RoleGuest
		if member.Role != role {
			member, err = q.UpdateMemberRole(ctx, db.UpdateMemberRoleParams{WorkspaceID: wsID, UserID: userID, Role: role})
			if err != nil {
				return err
			}
		}
		result = db.ListWorkspaceMembersRow{UserID: userID, Name: user.Name, Email: user.Email, Avatar: user.Avatar, Role: role, CreatedAt: member.CreatedAt}
		if role == RoleGuest {
			result.ProjectCount, err = q.CountMemberProjects(ctx, db.CountMemberProjectsParams{WorkspaceID: wsID, UserID: userID})
		}
		return err
	})
	if err == nil && promoted && s.OnMemberAccessChanged != nil {
		s.OnMemberAccessChanged(wsID, userID)
	}
	return result, err
}

func (s *WorkspaceService) RemoveMember(ctx context.Context, wsID, actorID, userID uuid.UUID) error {
	var issues, types []uuid.UUID
	var cancelled []archivedRun
	err := s.changeMember(ctx, wsID, actorID, userID, "", func(q *db.Queries, _ db.Member) error {
		if _, err := q.DeleteMember(ctx, db.DeleteMemberParams{WorkspaceID: wsID, UserID: userID}); err != nil {
			return err
		}
		if err := q.DeleteProjectSubscribersByUser(ctx, db.DeleteProjectSubscribersByUserParams{WorkspaceID: wsID, UserID: userID}); err != nil {
			return fmt.Errorf("delete removed member's project subscriptions: %w", err)
		}
		if err := q.DeleteChatPinnedAgentsByUser(ctx, db.DeleteChatPinnedAgentsByUserParams{WorkspaceID: wsID, UserID: userID}); err != nil {
			return fmt.Errorf("delete removed member's pinned chat agents: %w", err)
		}
		if err := q.DeleteProjectMembersByUser(ctx, db.DeleteProjectMembersByUserParams{WorkspaceID: wsID, UserID: userID}); err != nil {
			return fmt.Errorf("delete removed member's project access: %w", err)
		}
		// The workspace serializes owner and type-default writes with member cleanup.
		if err := lockIssueWorkspace(ctx, q, wsID); err != nil {
			return err
		}
		now := s.now()
		var err error
		issues, err = q.ClearIssueOwners(ctx, db.ClearIssueOwnersParams{
			WorkspaceID: wsID, OwnerID: pgconv.UUID(userID), UpdatedAt: now,
		})
		if err != nil {
			return fmt.Errorf("clear removed member's issue owners: %w", err)
		}
		reassigned, err := q.ReplaceDepartedReviewers(ctx, db.ReplaceDepartedReviewersParams{WorkspaceID: wsID, Departed: userID, UpdatedAt: now})
		if err != nil {
			return fmt.Errorf("reassign departed reviewer: %w", err)
		}
		issues = append(issues, reassigned...)
		types, err = q.ClearIssueTypeAssignee(ctx, db.ClearIssueTypeAssigneeParams{
			WorkspaceID: wsID, ActorType: pgconv.Text(ActorMember), ActorID: pgconv.UUID(userID), UpdatedAt: now,
		})
		if err != nil {
			return err
		}
		rows, err := q.LockUnfinishedMemberRuns(ctx, db.LockUnfinishedMemberRunsParams{WorkspaceID: wsID, TriggeredByID: userID})
		if err != nil {
			return err
		}
		ids := make([]uuid.UUID, 0, len(rows))
		for _, row := range rows {
			audience, err := runAudience(ctx, q, row)
			if err != nil {
				return err
			}
			saved, err := terminateRunTx(ctx, q, row, "cancelled", "cancelled", "trigger_member_removed", row.SessionID, "", "", "", now)
			if err != nil {
				return err
			}
			cancelled = append(cancelled, archivedRun{run: saved, audience: audience})
			ids = append(ids, row.ID)
		}
		if len(ids) > 0 {
			_, err = q.TerminalizePendingRunInputs(ctx, db.TerminalizePendingRunInputsParams{WorkspaceID: wsID, RunIds: ids, Status: "failed", FailureReason: "trigger_member_removed", UpdatedAt: now})
		}
		return err
	})
	if err != nil {
		return err
	}
	actor := Actor{Type: ActorMember, ID: actorID}
	for _, r := range cancelled {
		s.Runs.publishCancelled(actor, r.run, r.audience)
	}
	for _, id := range types {
		s.publish(wsID, actor, EventIssueTypeChanged, id)
	}
	for batch := range slices.Chunk(issues, maxIndividualIssueEvents) {
		s.publishBulkIssues(wsID, actor, nil, s.readIssueEventSnapshots(ctx, s.pool, s.queries, wsID, batch))
	}
	return nil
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
