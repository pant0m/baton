package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"baton/server/internal/auth"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

const workspaceInviteTokenPrefix = "bati_"

var (
	ErrInviteNotFound      = errors.New("workspace invitation not found")
	ErrInviteUnavailable   = errors.New("workspace invitation is no longer pending")
	ErrInviteEmailMismatch = errors.New("workspace invitation belongs to a different email address")
)

type CreateWorkspaceInviteInput struct {
	Email         string `json:"email"`
	Role          string `json:"role"`
	ExpiresInDays *int   `json:"expires_in_days"`
}

type PublicWorkspaceInvite struct {
	ID            uuid.UUID `json:"id"`
	WorkspaceID   uuid.UUID `json:"workspace_id"`
	WorkspaceName string    `json:"workspace_name"`
	WorkspaceSlug string    `json:"workspace_slug"`
	Email         string    `json:"email"`
	Role          string    `json:"role"`
	InviterName   string    `json:"inviter_name"`
	Status        string    `json:"status"`
	ExpiresAt     time.Time `json:"expires_at"`
}

func newScopedToken(prefix string) (string, string, error) {
	var secret [20]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return "", "", err
	}
	plain := prefix + hex.EncodeToString(secret[:])
	return plain, auth.HashAccessToken(plain), nil
}

func validScopedToken(plain, prefix string) bool {
	secret, ok := strings.CutPrefix(plain, prefix)
	if !ok || len(secret) != 40 {
		return false
	}
	_, err := hex.DecodeString(secret)
	return err == nil
}

func (s *WorkspaceService) CreateInvite(ctx context.Context, wsID, actorID uuid.UUID, in CreateWorkspaceInviteInput) (db.ListWorkspaceInvitesRow, string, error) {
	empty := db.ListWorkspaceInvitesRow{}
	email := strings.TrimSpace(in.Email)
	if email != "" {
		var err error
		email, err = validateEmail(email)
		if err != nil {
			return empty, "", err
		}
	}
	if in.Role != RoleAdmin && in.Role != RoleMember {
		return empty, "", ErrValidation{Field: "role", Message: "role must be admin or member"}
	}
	days := 7
	if in.ExpiresInDays != nil {
		days = *in.ExpiresInDays
		if days < 1 || days > 30 {
			return empty, "", ErrValidation{Field: "expires_in_days", Message: "expires_in_days must be between 1 and 30"}
		}
	}
	plain, hash, err := newScopedToken(workspaceInviteTokenPrefix)
	if err != nil {
		return empty, "", fmt.Errorf("generate workspace invite token: %w", err)
	}

	var invite db.ListWorkspaceInvitesRow
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if err := lockWorkspaceAdmin(ctx, q, wsID, actorID); err != nil {
			return err
		}
		inviter, err := q.GetUserByID(ctx, actorID)
		if err != nil {
			return err
		}
		now := s.statuses.now()
		row, err := q.CreateWorkspaceInvite(ctx, db.CreateWorkspaceInviteParams{
			WorkspaceID: wsID, Email: email, Role: in.Role, TokenHash: hash, TokenPrefix: plain[:12],
			InvitedBy: actorID, ExpiresAt: now.Add(time.Duration(days) * tokenDay), CreatedAt: now,
		})
		if err != nil {
			return err
		}
		invite = db.ListWorkspaceInvitesRow{
			ID: row.ID, WorkspaceID: wsID, Email: row.Email, Role: row.Role, TokenPrefix: row.TokenPrefix,
			InvitedBy: actorID, InviterName: inviter.Name, ExpiresAt: row.ExpiresAt, CreatedAt: row.CreatedAt,
		}
		return nil
	})
	if err != nil {
		return empty, "", fmt.Errorf("create workspace invite: %w", err)
	}
	s.publish(wsID, Actor{Type: ActorMember, ID: actorID}, EventInviteChanged, invite.ID)
	return invite, plain, nil
}

func (s *WorkspaceService) ListInvites(ctx context.Context, wsID uuid.UUID) ([]db.ListWorkspaceInvitesRow, bool, error) {
	rows, err := s.queries.ListWorkspaceInvites(ctx, db.ListWorkspaceInvitesParams{WorkspaceID: wsID, LimitRows: workspaceMembersLimit + 1})
	if err != nil {
		return nil, false, fmt.Errorf("list workspace invites: %w", err)
	}
	return rows[:min(len(rows), workspaceMembersLimit)], len(rows) > workspaceMembersLimit, nil
}

func (s *WorkspaceService) RevokeInvite(ctx context.Context, wsID, actorID, id uuid.UUID) error {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if err := lockWorkspaceAdmin(ctx, q, wsID, actorID); err != nil {
			return err
		}
		_, err := q.RevokeWorkspaceInvite(ctx, db.RevokeWorkspaceInviteParams{
			WorkspaceID: wsID, ID: id, RevokedAt: pgconv.Timestamptz(s.statuses.now()),
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrInviteNotFound
		}
		return err
	})
	if err != nil {
		return fmt.Errorf("revoke workspace invite: %w", err)
	}
	s.publish(wsID, Actor{Type: ActorMember, ID: actorID}, EventInviteChanged, id)
	return nil
}

func inviteStatus(now, expiresAt time.Time, accepted, revoked bool) string {
	switch {
	case accepted:
		return "accepted"
	case revoked:
		return "revoked"
	case !now.Before(expiresAt):
		return "expired"
	default:
		return "pending"
	}
}

func (s *WorkspaceService) GetInvite(ctx context.Context, plain string) (PublicWorkspaceInvite, error) {
	if !validScopedToken(plain, workspaceInviteTokenPrefix) {
		return PublicWorkspaceInvite{}, ErrInviteNotFound
	}
	row, err := s.queries.GetWorkspaceInviteByTokenHash(ctx, auth.HashAccessToken(plain))
	if errors.Is(err, pgx.ErrNoRows) {
		return PublicWorkspaceInvite{}, ErrInviteNotFound
	}
	if err != nil {
		return PublicWorkspaceInvite{}, fmt.Errorf("load workspace invite: %w", err)
	}
	return PublicWorkspaceInvite{
		ID: row.ID, WorkspaceID: row.WorkspaceID, WorkspaceName: row.WorkspaceName, WorkspaceSlug: row.WorkspaceSlug,
		Email: row.Email, Role: row.Role, InviterName: row.InviterName, ExpiresAt: row.ExpiresAt,
		Status: inviteStatus(s.statuses.now(), row.ExpiresAt, row.AcceptedAt.Valid, row.RevokedAt.Valid),
	}, nil
}

func (s *WorkspaceService) AcceptInvite(ctx context.Context, plain string, user db.User) (db.Workspace, db.Member, error) {
	found, err := s.GetInvite(ctx, plain)
	if err != nil {
		return db.Workspace{}, db.Member{}, err
	}
	var workspace db.Workspace
	var member db.Member
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if _, err := q.LockWorkspaceMembersForUpdate(ctx, found.WorkspaceID); err != nil {
			return err
		}
		invite, err := q.LockWorkspaceInviteByTokenHash(ctx, auth.HashAccessToken(plain))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrInviteNotFound
		}
		if err != nil {
			return err
		}
		now := s.statuses.now()
		if inviteStatus(now, invite.ExpiresAt, invite.AcceptedAt.Valid, invite.RevokedAt.Valid) != "pending" {
			return ErrInviteUnavailable
		}
		if invite.Email != "" && !strings.EqualFold(invite.Email, user.Email) {
			return ErrInviteEmailMismatch
		}
		workspace, err = q.GetWorkspaceByID(ctx, invite.WorkspaceID)
		if err != nil {
			return err
		}
		// A concurrent accept can insert a row while the member lock waits.
		member, err = q.GetMember(ctx, db.GetMemberParams{WorkspaceID: workspace.ID, UserID: user.ID})
		if errors.Is(err, pgx.ErrNoRows) {
			member, err = q.CreateMember(ctx, db.CreateMemberParams{WorkspaceID: workspace.ID, UserID: user.ID, Role: invite.Role})
		}
		if err != nil {
			return err
		}
		_, err = q.MarkWorkspaceInviteAccepted(ctx, db.MarkWorkspaceInviteAcceptedParams{
			ID: invite.ID, AcceptedBy: pgconv.UUID(user.ID), AcceptedAt: pgconv.Timestamptz(now),
		})
		return err
	})
	if err != nil {
		return db.Workspace{}, db.Member{}, fmt.Errorf("accept workspace invite: %w", err)
	}
	actor := Actor{Type: ActorMember, ID: user.ID}
	s.publish(workspace.ID, actor, EventMemberChanged, user.ID)
	s.publish(workspace.ID, actor, EventInviteChanged, found.ID)
	return workspace, member, nil
}
