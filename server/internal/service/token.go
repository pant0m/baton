package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"baton/server/internal/auth"
	db "baton/server/pkg/db/generated"
)

const (
	DefaultAccessTokenExpiryDays = 90
	tokenDay                     = 24 * time.Hour
	tokenRenewalWindow           = 7 * tokenDay
)

var ErrAccessTokenNotFound = errors.New("access token not found")

type TokenService struct {
	queries *db.Queries
	now     func() time.Time
}

func NewTokenService(queries *db.Queries, now func() time.Time) *TokenService {
	return &TokenService{queries: queries, now: now}
}

func (s *TokenService) Create(ctx context.Context, userID uuid.UUID, name string, days *int) (db.AccessToken, string, error) {
	if strings.ContainsFunc(name, unicode.IsControl) {
		return db.AccessToken{}, "", ErrValidation{Field: "name", Message: "name must not contain control characters"}
	}
	name = strings.TrimSpace(name)
	if count := utf8.RuneCountInString(name); count < 1 || count > 80 {
		return db.AccessToken{}, "", ErrValidation{Field: "name", Message: "name must be 1 to 80 characters"}
	}

	var expiry pgtype.Timestamptz
	if days != nil {
		switch *days {
		case 30, DefaultAccessTokenExpiryDays, 365:
			expiry = pgtype.Timestamptz{Time: s.now().Add(time.Duration(*days) * tokenDay), Valid: true}
		default:
			return db.AccessToken{}, "", ErrValidation{Field: "expires_in_days", Message: "expires_in_days must be 30, 90, 365, or null"}
		}
	}

	plain, hash, prefix, err := auth.NewAccessToken()
	if err != nil {
		return db.AccessToken{}, "", err
	}
	token, err := s.queries.CreateAccessToken(ctx, db.CreateAccessTokenParams{
		UserID: userID, Name: name, TokenHash: hash, TokenPrefix: prefix, ExpiresAt: expiry,
	})
	if err != nil {
		return db.AccessToken{}, "", fmt.Errorf("store access token: %w", err)
	}
	return token, plain, nil
}

func (s *TokenService) List(ctx context.Context, userID uuid.UUID) ([]db.AccessToken, error) {
	tokens, err := s.queries.ListAccessTokensForUser(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("list access tokens: %w", err)
	}
	return tokens, nil
}

func (s *TokenService) Revoke(ctx context.Context, userID, tokenID uuid.UUID) error {
	rows, err := s.queries.RevokeAccessToken(ctx, db.RevokeAccessTokenParams{ID: tokenID, UserID: userID})
	if err != nil {
		return fmt.Errorf("revoke access token: %w", err)
	}
	if rows == 0 {
		return ErrAccessTokenNotFound
	}
	return nil
}

func (s *TokenService) GetUsable(ctx context.Context, hash string, now time.Time) (db.AccessToken, error) {
	token, err := s.queries.GetUsableAccessTokenByHash(ctx, db.GetUsableAccessTokenByHashParams{TokenHash: hash, Now: now})
	if err != nil {
		return db.AccessToken{}, fmt.Errorf("load usable access token: %w", err)
	}
	return token, nil
}

func (s *TokenService) Touch(ctx context.Context, id uuid.UUID) error {
	if err := s.queries.TouchAccessToken(ctx, id); err != nil {
		return fmt.Errorf("touch access token: %w", err)
	}
	return nil
}

func (s *TokenService) Renew(ctx context.Context, authenticatedToken db.AccessToken) (pgtype.Timestamptz, error) {
	now := s.now()
	expiry := authenticatedToken.ExpiresAt
	if !expiry.Valid || expiry.Time.Sub(now) >= tokenRenewalWindow {
		return expiry, nil
	}
	token, err := s.queries.ExtendAccessToken(ctx, db.ExtendAccessTokenParams{
		ID: authenticatedToken.ID, ExpiresAt: pgtype.Timestamptz{Time: now.Add(DefaultAccessTokenExpiryDays * tokenDay), Valid: true},
	})
	if err != nil {
		return pgtype.Timestamptz{}, fmt.Errorf("extend access token: %w", err)
	}
	return token.ExpiresAt, nil
}
