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
	ErrInviteNotFound       = errors.New("workspace invitation not found")
	ErrInviteUnavailable    = errors.New("workspace invitation is no longer pending")
	ErrInviteEmailMismatch  = errors.New("workspace invitation belongs to a different email address")
	ErrInviteAlreadyMember  = errors.New("this user is already a workspace member. Manage their role in Team Members")
	ErrInviteAlreadyPending = errors.New("a pending invitation already exists for this email in this workspace")
	errInviteMemberAppeared = errors.New("invite recipient joined while acquiring member locks")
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

func isFullMember(role string) bool {
	return role == RoleOwner || role == RoleAdmin || role == RoleMember
}

func inviteRecipient(ctx context.Context, q *db.Queries, wsID uuid.UUID, email string) (db.GetInviteRecipientRow, error) {
	if email == "" {
		return db.GetInviteRecipientRow{}, nil
	}
	row, err := q.GetInviteRecipient(ctx, db.GetInviteRecipientParams{WorkspaceID: wsID, Email: email})
	if errors.Is(err, pgx.ErrNoRows) {
		return db.GetInviteRecipientRow{}, nil
	}
	return row, err
}

func (s *WorkspaceService) publishInviteChanges(wsID, actorID, recipientID uuid.UUID, ids ...uuid.UUID) {
	actor := Actor{Type: ActorMember, ID: actorID}
	for _, id := range ids {
		s.publish(wsID, actor, EventInviteChanged, id)
	}
	if recipientID != uuid.Nil {
		s.publishScoped(wsID, actor, &recipientID, EventPersonalInvitesChanged, nil)
	}
}

func wrapInviteOpError(op string, err error) error {
	var valErr ErrValidation
	if errors.Is(err, ErrInviteNotFound) ||
		errors.Is(err, ErrInviteUnavailable) ||
		errors.Is(err, ErrInviteEmailMismatch) ||
		errors.Is(err, ErrInviteAlreadyMember) ||
		errors.Is(err, ErrInviteAlreadyPending) ||
		errors.Is(err, ErrMemberForbidden) ||
		errors.As(err, &valErr) {
		return err
	}
	return fmt.Errorf("%s: %w", op, err)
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
	var recipientID uuid.UUID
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
		} else if err := lockActiveInviteWorkspace(ctx, q, wsID); err != nil {
			return err
		}
		inviter, err := q.GetUserByID(ctx, actorID)
		if err != nil {
			return err
		}
		now := s.statuses.now()
		if email != "" {
			recipient, err := inviteRecipient(ctx, q, wsID, email)
			if err != nil {
				return err
			}
			if isFullMember(recipient.Role) {
				return ErrInviteAlreadyMember
			}
			recipientID = recipient.ID
			pending, err := q.WorkspaceHasPendingEmailInvite(ctx, db.WorkspaceHasPendingEmailInviteParams{WorkspaceID: wsID, Email: email, Now: now})
			if err != nil {
				return err
			}
			if pending {
				return ErrInviteAlreadyPending
			}
		}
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
		return empty, "", wrapInviteOpError("create workspace invite", err)
	}
	s.publishInviteChanges(wsID, actorID, recipientID, invite.ID)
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
	var recipientID uuid.UUID
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if err := lockWorkspaceAdmin(ctx, q, wsID, actorID); err != nil {
			return err
		}
		if err := lockActiveInviteWorkspace(ctx, q, wsID); err != nil {
			return err
		}
		invite, err := q.RevokeWorkspaceInvite(ctx, db.RevokeWorkspaceInviteParams{
			WorkspaceID: wsID, ID: id, RevokedAt: pgconv.Timestamptz(s.statuses.now()),
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrInviteNotFound
		}
		if err != nil {
			return err
		}
		recipient, err := inviteRecipient(ctx, q, wsID, invite.Email)
		recipientID = recipient.ID
		return err
	})
	if err != nil {
		return wrapInviteOpError("revoke workspace invite", err)
	}
	s.publishInviteChanges(wsID, actorID, recipientID, id)
	return nil
}

func inviteStatus(now, expiresAt time.Time, accepted, revoked, declined bool) string {
	switch {
	case declined:
		return "declined"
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
		Status: inviteStatus(s.statuses.now(), row.ExpiresAt, exhausted, row.RevokedAt.Valid, row.DeclinedAt.Valid),
	}, nil
}

func (s *WorkspaceService) ListPersonalInvites(ctx context.Context, user db.User) ([]db.ListPersonalInvitesRow, error) {
	rows, err := s.queries.ListPersonalInvites(ctx, db.ListPersonalInvitesParams{Email: user.Email, UserID: user.ID, Now: s.statuses.now()})
	if err != nil {
		return nil, fmt.Errorf("list personal invites: %w", err)
	}
	return rows, nil
}

type inviteAddress struct {
	token      string
	personalID uuid.UUID
}

type lockedInvite struct {
	db.WorkspaceInvite
	member       db.Member
	forRecipient bool
	otherIDs     []uuid.UUID
	now          time.Time
}

func lockActiveInviteWorkspace(ctx context.Context, q *db.Queries, wsID uuid.UUID) error {
	_, err := q.LockActiveWorkspaceForShare(ctx, wsID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrInviteNotFound
	}
	return err
}

func (s *WorkspaceService) lockInvite(ctx context.Context, q *db.Queries, address inviteAddress, user db.User, accepting bool) (lockedInvite, error) {
	var wsID uuid.UUID
	id := address.personalID
	var err error
	if id != uuid.Nil {
		wsID, err = q.GetPersonalInviteWorkspaceID(ctx, db.GetPersonalInviteWorkspaceIDParams{ID: id, Email: user.Email})
	} else {
		if !validScopedToken(address.token, workspaceInviteTokenPrefix) {
			return lockedInvite{}, ErrInviteNotFound
		}
		var found db.GetWorkspaceInviteByTokenHashRow
		found, err = q.GetWorkspaceInviteByTokenHash(ctx, auth.HashAccessToken(address.token))
		wsID, id = found.WorkspaceID, found.ID
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return lockedInvite{}, ErrInviteNotFound
	}
	if err != nil {
		return lockedInvite{}, err
	}
	members, err := q.LockWorkspaceMembersForUpdate(ctx, wsID)
	if err != nil {
		return lockedInvite{}, err
	}
	var result lockedInvite
	if accepting {
		result.member = findWorkspaceMember(members, user.ID)
		if result.member.ID == uuid.Nil {
			// A row inserted while the ordered scan waited may sort before one it already locked.
			_, err := q.GetMember(ctx, db.GetMemberParams{WorkspaceID: wsID, UserID: user.ID})
			if err == nil {
				return lockedInvite{}, errInviteMemberAppeared
			}
			if !errors.Is(err, pgx.ErrNoRows) {
				return lockedInvite{}, err
			}
		}
	}
	if err := lockActiveInviteWorkspace(ctx, q, wsID); err != nil {
		return lockedInvite{}, err
	}
	// Lock legacy duplicates together with the chosen invite in ID order.
	result.now = s.statuses.now()
	rows, err := q.LockWorkspaceInvitesForResponse(ctx, db.LockWorkspaceInvitesForResponseParams{
		WorkspaceID: wsID, ID: id, RecipientEmail: user.Email, IncludeOthers: accepting && !isFullMember(result.member.Role), Now: result.now,
	})
	if err != nil {
		return lockedInvite{}, err
	}
	for _, row := range rows {
		if row.WorkspaceInvite.ID == id {
			result.WorkspaceInvite = row.WorkspaceInvite
			result.forRecipient = row.ForRecipient
		} else {
			result.otherIDs = append(result.otherIDs, row.WorkspaceInvite.ID)
		}
	}
	if result.ID == uuid.Nil || (address.personalID != uuid.Nil && !result.forRecipient) {
		return lockedInvite{}, ErrInviteNotFound
	}
	return result, nil
}

func (invite lockedInvite) status() string {
	return inviteStatus(invite.now, invite.ExpiresAt, isInviteExhausted(invite.AcceptedAt, invite.MaxUses, invite.UseCount), invite.RevokedAt.Valid, invite.DeclinedAt.Valid)
}

func (s *WorkspaceService) AcceptInvite(ctx context.Context, token string, user db.User) (db.Workspace, db.Member, error) {
	return s.acceptInvite(ctx, inviteAddress{token: token}, user)
}

func (s *WorkspaceService) AcceptPersonalInvite(ctx context.Context, id uuid.UUID, user db.User) (db.Workspace, db.Member, error) {
	return s.acceptInvite(ctx, inviteAddress{personalID: id}, user)
}

func (s *WorkspaceService) acceptInvite(ctx context.Context, address inviteAddress, user db.User) (db.Workspace, db.Member, error) {
	var workspace db.Workspace
	var member db.Member
	var changed []uuid.UUID
	var promoted bool
	accept := func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		invite, err := s.lockInvite(ctx, q, address, user, true)
		if err != nil {
			return err
		}
		workspace, err = q.GetWorkspaceByID(ctx, invite.WorkspaceID)
		if err != nil {
			return err
		}
		member = invite.member
		fullMember := isFullMember(member.Role)
		status := invite.status()
		if status != "pending" {
			// A retry by a member can follow the last successful use of a share link.
			if fullMember && invite.Email == "" && status == "accepted" && invite.now.Before(invite.ExpiresAt) {
				return nil
			}
			return ErrInviteUnavailable
		}
		if invite.Email != "" && !invite.forRecipient {
			return ErrInviteEmailMismatch
		}
		if fullMember {
			return nil
		}
		switch {
		case member.ID == uuid.Nil:
			member, err = q.CreateMember(ctx, db.CreateMemberParams{WorkspaceID: workspace.ID, UserID: user.ID, Role: invite.Role})
		case member.Role == RoleGuest && invite.Role != RoleGuest:
			promoted = true
			member, err = q.UpdateMemberRole(ctx, db.UpdateMemberRoleParams{WorkspaceID: workspace.ID, UserID: user.ID, Role: invite.Role})
		}
		if err != nil {
			return err
		}
		if invite.Role == RoleGuest {
			existing, err := lockGuestProjects(ctx, q, workspace.ID, invite.ProjectIds)
			if err != nil && !errors.Is(err, errGuestProjectMissing) {
				return err
			}
			if err := q.AddMemberProjects(ctx, db.AddMemberProjectsParams{
				WorkspaceID: workspace.ID, UserID: user.ID, AddedBy: invite.InvitedBy, CreatedAt: invite.now, ProjectIds: existing,
			}); err != nil {
				return fmt.Errorf("grant guest invite projects: %w", err)
			}
		}
		use := db.RecordWorkspaceInviteUseParams{WorkspaceID: workspace.ID, ID: invite.ID, UseCount: invite.UseCount + 1}
		if invite.Email != "" || (invite.MaxUses.Valid && use.UseCount >= invite.MaxUses.Int32) {
			use.AcceptedBy = pgconv.UUID(user.ID)
			use.AcceptedAt = pgconv.Timestamptz(invite.now)
		}
		if _, err := q.RecordWorkspaceInviteUse(ctx, use); err != nil {
			return err
		}
		changed = append(changed, invite.ID)
		if isFullMember(member.Role) {
			for _, id := range invite.otherIDs {
				if _, err := q.RevokeWorkspaceInvite(ctx, db.RevokeWorkspaceInviteParams{WorkspaceID: workspace.ID, ID: id, RevokedAt: pgconv.Timestamptz(invite.now)}); err != nil {
					return err
				}
			}
			changed = append(changed, invite.otherIDs...)
		}
		return nil
	}
	for {
		err := pgx.BeginFunc(ctx, s.pool, accept)
		if errors.Is(err, errInviteMemberAppeared) {
			continue
		}
		if err != nil {
			return db.Workspace{}, db.Member{}, wrapInviteOpError("accept workspace invite", err)
		}
		break
	}
	if promoted && s.OnMemberAccessChanged != nil {
		s.OnMemberAccessChanged(workspace.ID, user.ID)
	}
	if len(changed) > 0 {
		s.publish(workspace.ID, Actor{Type: ActorMember, ID: user.ID}, EventMemberChanged, user.ID)
		s.publishInviteChanges(workspace.ID, user.ID, user.ID, changed...)
	}
	return workspace, member, nil
}

func (s *WorkspaceService) DeclineInvite(ctx context.Context, token string, user db.User) error {
	return s.declineInvite(ctx, inviteAddress{token: token}, user)
}

func (s *WorkspaceService) DeclinePersonalInvite(ctx context.Context, id uuid.UUID, user db.User) error {
	return s.declineInvite(ctx, inviteAddress{personalID: id}, user)
}

func (s *WorkspaceService) declineInvite(ctx context.Context, address inviteAddress, user db.User) error {
	var invite lockedInvite
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		var err error
		invite, err = s.lockInvite(ctx, q, address, user, false)
		if err != nil {
			return err
		}
		if !invite.forRecipient {
			return ErrInviteEmailMismatch
		}
		if invite.status() != "pending" {
			return ErrInviteUnavailable
		}
		return q.DeclineWorkspaceInvite(ctx, db.DeclineWorkspaceInviteParams{WorkspaceID: invite.WorkspaceID, ID: invite.ID, DeclinedAt: pgconv.Timestamptz(invite.now)})
	})
	if err != nil {
		return wrapInviteOpError("decline workspace invite", err)
	}
	s.publishInviteChanges(invite.WorkspaceID, user.ID, user.ID, invite.ID)
	return nil
}
