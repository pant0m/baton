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
	"github.com/jackc/pgx/v5/pgtype"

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
	Email         string      `json:"email"`
	Role          string      `json:"role"`
	ExpiresInDays *int        `json:"expires_in_days"`
	MaxUses       *int        `json:"max_uses"`
	ProjectIDs    []uuid.UUID `json:"project_ids"`
}

// maxGuestProjects caps the projects one guest invite or grant lists.
const maxGuestProjects = 100

type PublicWorkspaceInvite struct {
	ID            uuid.UUID `json:"id"`
	WorkspaceID   uuid.UUID `json:"workspace_id"`
	WorkspaceName string    `json:"workspace_name"`
	WorkspaceSlug string    `json:"workspace_slug"`
	Email         string    `json:"email"`
	Role          string    `json:"role"`
	InviterName   string    `json:"inviter_name"`
	Status        string    `json:"status"`
	MaxUses       *int32    `json:"max_uses"`
	UseCount      int32     `json:"use_count"`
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

func isInviteExhausted(acceptedAt pgtype.Timestamptz, maxUses pgtype.Int4, useCount int32) bool {
	return acceptedAt.Valid || (maxUses.Valid && useCount >= maxUses.Int32)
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
	if in.Role != RoleAdmin && in.Role != RoleMember && in.Role != RoleGuest {
		return empty, "", ErrValidation{Field: "role", Message: "role must be admin, member, or guest"}
	}
	projectIDs, err := guestProjectIDs(in.Role, in.ProjectIDs)
	if err != nil {
		return empty, "", err
	}
	days := 7
	if in.ExpiresInDays != nil {
		days = *in.ExpiresInDays
		if days < 1 || days > 30 {
			return empty, "", ErrValidation{Field: "expires_in_days", Message: "expires_in_days must be between 1 and 30"}
		}
	}
	maxUses := pgconv.Int4(1)
	if in.MaxUses != nil {
		v := *in.MaxUses
		switch {
		case v == 0:
			maxUses = pgtype.Int4{}
		case v >= 1 && v <= 1000:
			maxUses = pgconv.Int4(int32(v))
		default:
			return empty, "", ErrValidation{Field: "max_uses", Message: "max_uses must be 0 (unlimited) or between 1 and 1000"}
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
		if len(projectIDs) > 0 {
			if _, err := lockGuestProjects(ctx, q, wsID, projectIDs); err != nil {
				if errors.Is(err, errGuestProjectMissing) {
					return ErrValidation{Field: "project_ids", Message: "every project must exist in this workspace"}
				}
				return err
			}
		}
		inviter, err := q.GetUserByID(ctx, actorID)
		if err != nil {
			return err
		}
		now := s.statuses.now()
		row, err := q.CreateWorkspaceInvite(ctx, db.CreateWorkspaceInviteParams{
			WorkspaceID: wsID, Email: email, Role: in.Role, TokenHash: hash, TokenPrefix: plain[:12],
			InvitedBy: actorID, MaxUses: maxUses, ExpiresAt: now.Add(time.Duration(days) * tokenDay), CreatedAt: now,
			ProjectIds: projectIDs,
		})
		if err != nil {
			return err
		}
		invite = db.ListWorkspaceInvitesRow{
			ID: row.ID, WorkspaceID: wsID, Email: row.Email, Role: row.Role, TokenPrefix: row.TokenPrefix,
			InvitedBy: actorID, InviterName: inviter.Name, MaxUses: row.MaxUses, UseCount: row.UseCount,
			ExpiresAt: row.ExpiresAt, CreatedAt: row.CreatedAt, ProjectIds: row.ProjectIds,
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
	exhausted := isInviteExhausted(row.AcceptedAt, row.MaxUses, row.UseCount)
	return PublicWorkspaceInvite{
		ID: row.ID, WorkspaceID: row.WorkspaceID, WorkspaceName: row.WorkspaceName, WorkspaceSlug: row.WorkspaceSlug,
		Email: row.Email, Role: row.Role, InviterName: row.InviterName,
		MaxUses: pgconv.PtrInt4(row.MaxUses), UseCount: row.UseCount, ExpiresAt: row.ExpiresAt,
		Status: inviteStatus(s.statuses.now(), row.ExpiresAt, exhausted, row.RevokedAt.Valid),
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
		if _, err := q.LockActiveWorkspaceForShare(ctx, found.WorkspaceID); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrInviteNotFound
			}
			return fmt.Errorf("lock invite workspace: %w", err)
		}
		invite, err := q.LockWorkspaceInviteByTokenHash(ctx, auth.HashAccessToken(plain))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrInviteNotFound
		}
		if err != nil {
			return err
		}
		now := s.statuses.now()
		exhausted := isInviteExhausted(invite.AcceptedAt, invite.MaxUses, invite.UseCount)
		if inviteStatus(now, invite.ExpiresAt, exhausted, invite.RevokedAt.Valid) != "pending" {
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
		// A guest invite adds its projects to a guest; a member keeps the access they have.
		if invite.Role == RoleGuest && member.Role == RoleGuest && len(invite.ProjectIds) > 0 {
			existing, err := lockGuestProjects(ctx, q, workspace.ID, invite.ProjectIds)
			if errors.Is(err, errGuestProjectMissing) {
				err = nil
			}
			if err != nil {
				return err
			}
			if err := q.AddMemberProjects(ctx, db.AddMemberProjectsParams{
				WorkspaceID: workspace.ID, UserID: user.ID, AddedBy: invite.InvitedBy, CreatedAt: now, ProjectIds: existing,
			}); err != nil {
				return fmt.Errorf("grant guest invite projects: %w", err)
			}
		}
		nextUseCount := invite.UseCount + 1
		var acceptedBy pgtype.UUID
		var acceptedAt pgtype.Timestamptz
		if invite.MaxUses.Valid && nextUseCount >= invite.MaxUses.Int32 {
			acceptedBy = pgconv.UUID(user.ID)
			acceptedAt = pgconv.Timestamptz(now)
		}
		_, err = q.RecordWorkspaceInviteUse(ctx, db.RecordWorkspaceInviteUseParams{
			UseCount:   nextUseCount,
			AcceptedBy: acceptedBy,
			AcceptedAt: acceptedAt,
			ID:         invite.ID,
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
