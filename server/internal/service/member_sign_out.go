package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

var (
	ErrSignOutSelf                = errors.New("sign yourself out from your own session list")
	ErrMemberOutranksActor        = errors.New("this member's role is above yours in a workspace they belong to")
	ErrMemberInUnmanagedWorkspace = errors.New("this member also belongs to a workspace you do not administer")
)

var workspaceRoleRank = map[string]int{RoleGuest: 0, RoleMember: 1, RoleAdmin: 2, RoleOwner: 3}

// SignOutMember revokes every session and personal token of a member's
// account. The account may belong to several workspaces, so the actor must
// administer each of them and the member must not outrank the actor in any.
func (s *WorkspaceService) SignOutMember(ctx context.Context, wsID, actorID, userID uuid.UUID) ([]uuid.UUID, error) {
	if actorID == userID {
		return nil, ErrSignOutSelf
	}
	var workspaces []uuid.UUID
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		rows, err := q.LockSignOutMemberships(ctx, db.LockSignOutMembershipsParams{TargetID: userID, ActorID: actorID})
		if err != nil {
			return fmt.Errorf("lock memberships for sign-out: %w", err)
		}
		target, actor := map[uuid.UUID]string{}, map[uuid.UUID]string{}
		workspaces = workspaces[:0]
		for _, row := range rows {
			if row.UserID == userID {
				target[row.WorkspaceID] = row.Role
				workspaces = append(workspaces, row.WorkspaceID)
			} else {
				actor[row.WorkspaceID] = row.Role
			}
		}
		if _, ok := target[wsID]; !ok {
			return ErrMemberNotFound
		}
		if !CanAdministerWorkspace(actor[wsID]) {
			return ErrMemberForbidden
		}
		for _, id := range append([]uuid.UUID{wsID}, workspaces...) {
			role, ok := actor[id]
			if !ok || !CanAdministerWorkspace(role) {
				return ErrMemberInUnmanagedWorkspace
			}
			if workspaceRoleRank[target[id]] > workspaceRoleRank[role] {
				return ErrMemberOutranksActor
			}
		}
		return revokeAccountAccessTx(ctx, q, userID, workspaces, s.now())
	})
	if err != nil {
		return nil, fmt.Errorf("sign out member: %w", err)
	}
	if s.OnAccountSignedOut != nil {
		s.OnAccountSignedOut(userID)
	}
	actor := Actor{Type: ActorMember, ID: actorID}
	for _, id := range workspaces {
		s.publish(id, actor, EventMemberChanged, userID)
	}
	return workspaces, nil
}

// revokeAccountAccessTx revokes every session and personal token of the
// account, and the unused daemon setup tokens it holds in workspaceIDs, which
// would otherwise mint a new personal token.
func revokeAccountAccessTx(ctx context.Context, q *db.Queries, userID uuid.UUID, workspaceIDs []uuid.UUID, now time.Time) error {
	if _, err := q.RevokeAllUserSessions(ctx, db.RevokeAllUserSessionsParams{UserID: userID, RevokedAt: pgconv.Timestamptz(now)}); err != nil {
		return fmt.Errorf("revoke account sessions: %w", err)
	}
	if err := q.CancelApprovedCLIRemoteLoginsForUser(ctx, db.CancelApprovedCLIRemoteLoginsForUserParams{
		UserID: pgconv.UUID(userID),
		Now:    pgconv.Timestamptz(now),
	}); err != nil {
		return fmt.Errorf("cancel approved remote logins: %w", err)
	}
	if _, err := q.RevokeAllAccessTokensForUser(ctx, userID); err != nil {
		return fmt.Errorf("revoke account tokens: %w", err)
	}
	if err := q.DeleteUnusedDaemonSetupTokensForUser(ctx, db.DeleteUnusedDaemonSetupTokensForUserParams{WorkspaceIds: workspaceIDs, UserID: userID}); err != nil {
		return fmt.Errorf("delete unused setup tokens: %w", err)
	}
	return nil
}
