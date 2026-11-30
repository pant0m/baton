package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"baton/server/internal/auth"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

const DaemonSetupTokenPrefix = "bat_setup_"
const daemonSetupTokenTTL = 30 * time.Minute

var ErrInvalidSetupToken = errors.New("invalid daemon setup token")

type SetupTokenService struct {
	pool    *pgxpool.Pool
	queries *db.Queries
	now     func() time.Time
}

func NewSetupTokenService(pool *pgxpool.Pool, queries *db.Queries, now func() time.Time) *SetupTokenService {
	return &SetupTokenService{pool: pool, queries: queries, now: now}
}

type SetupTokenPrincipal struct {
	Workspace db.Workspace
	UserID    uuid.UUID
	ExpiresAt time.Time
	tokenHash string
}

func (s *SetupTokenService) Create(ctx context.Context, workspaceID, userID uuid.UUID) (db.DaemonSetupToken, string, error) {
	plain, hash, err := newScopedToken(DaemonSetupTokenPrefix)
	if err != nil {
		return db.DaemonSetupToken{}, "", fmt.Errorf("generate daemon setup token: %w", err)
	}
	now := s.now()
	row, err := s.queries.CreateDaemonSetupToken(ctx, db.CreateDaemonSetupTokenParams{
		WorkspaceID: workspaceID, UserID: userID, TokenHash: hash, TokenPrefix: plain[:16],
		CreatedAt: now, ExpiresAt: now.Add(daemonSetupTokenTTL),
	})
	if err != nil {
		return db.DaemonSetupToken{}, "", fmt.Errorf("store daemon setup token: %w", err)
	}
	return row, plain, nil
}

func (s *SetupTokenService) Authenticate(ctx context.Context, plain string) (SetupTokenPrincipal, error) {
	if !validScopedToken(plain, DaemonSetupTokenPrefix) {
		return SetupTokenPrincipal{}, ErrInvalidSetupToken
	}
	token, err := s.queries.GetDaemonSetupTokenByHash(ctx, auth.HashAccessToken(plain))
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return SetupTokenPrincipal{}, ErrInvalidSetupToken
	case err != nil:
		return SetupTokenPrincipal{}, fmt.Errorf("load daemon setup token: %w", err)
	case token.UsedAt.Valid || !s.now().Before(token.ExpiresAt):
		return SetupTokenPrincipal{}, ErrInvalidSetupToken
	}
	if _, err := s.queries.GetMember(ctx, db.GetMemberParams{WorkspaceID: token.WorkspaceID, UserID: token.UserID}); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return SetupTokenPrincipal{}, ErrInvalidSetupToken
		}
		return SetupTokenPrincipal{}, fmt.Errorf("check daemon setup token membership: %w", err)
	}
	workspace, err := s.queries.GetWorkspaceByID(ctx, token.WorkspaceID)
	if errors.Is(err, pgx.ErrNoRows) {
		return SetupTokenPrincipal{}, ErrInvalidSetupToken
	}
	if err != nil {
		return SetupTokenPrincipal{}, fmt.Errorf("load daemon setup workspace: %w", err)
	}
	return SetupTokenPrincipal{Workspace: workspace, UserID: token.UserID, ExpiresAt: token.ExpiresAt, tokenHash: token.TokenHash}, nil
}

func (s *SetupTokenService) Exchange(ctx context.Context, principal SetupTokenPrincipal, machineName string) (db.AccessToken, string, error) {
	machineName = strings.TrimSpace(machineName)
	if machineName == "" {
		machineName = "unknown machine"
	}
	const namePrefix = "Daemon setup · "
	machineName, err := validateName(machineName, "machine_name", maxDisplayNameRunes-len([]rune(namePrefix)))
	if err != nil {
		return db.AccessToken{}, "", err
	}
	var token db.AccessToken
	var plain string
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if _, err := q.LockPinMember(ctx, db.LockPinMemberParams{WorkspaceID: principal.Workspace.ID, UserID: principal.UserID}); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrInvalidSetupToken
			}
			return err
		}
		setup, err := q.ConsumeDaemonSetupToken(ctx, db.ConsumeDaemonSetupTokenParams{TokenHash: principal.tokenHash, Now: pgconv.Timestamptz(s.now())})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrInvalidSetupToken
		}
		if err != nil {
			return err
		}
		days := DefaultAccessTokenExpiryDays
		token, plain, err = NewTokenService(q, s.now).Create(ctx, setup.UserID, namePrefix+machineName, &days)
		return err
	})
	if err != nil {
		return db.AccessToken{}, "", fmt.Errorf("exchange daemon setup token: %w", err)
	}
	return token, plain, nil
}
