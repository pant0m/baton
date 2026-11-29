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
	"github.com/jackc/pgx/v5"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

var ErrSessionNotFound = errors.New("session not found")

const (
	maxSessionUserAgentRunes = 512
	maxSessionIPRunes        = 128
	sessionTouchInterval     = time.Minute
)

func sanitizeSessionField(raw string, maxRunes int) string {
	cleaned := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, strings.ToValidUTF8(raw, ""))
	cleaned = strings.TrimSpace(cleaned)
	if utf8.RuneCountInString(cleaned) <= maxRunes {
		return cleaned
	}
	runes := []rune(cleaned)
	return strings.TrimSpace(string(runes[:maxRunes]))
}

func (s *AccountService) CreateSession(ctx context.Context, userID uuid.UUID, authMethod, userAgent, ipAddress string) (db.UserSession, error) {
	switch authMethod {
	case "email", "github", "oidc":
	default:
		return db.UserSession{}, ErrValidation{Field: "auth_method", Message: "unsupported session auth method"}
	}
	now := s.now()
	ttl := s.config.AuthTokenTTL
	if ttl <= 0 {
		ttl = 720 * time.Hour
	}
	sess, err := s.queries.CreateUserSession(ctx, db.CreateUserSessionParams{
		UserID:     userID,
		AuthMethod: authMethod,
		UserAgent:  sanitizeSessionField(userAgent, maxSessionUserAgentRunes),
		IpAddress:  sanitizeSessionField(ipAddress, maxSessionIPRunes),
		CreatedAt:  now,
		LastSeenAt: now,
		ExpiresAt:  now.Add(ttl),
	})
	if err != nil {
		return db.UserSession{}, fmt.Errorf("create user session: %w", err)
	}
	return sess, nil
}

func (s *AccountService) ValidateSession(ctx context.Context, userID, sessionID uuid.UUID, now time.Time) error {
	sess, err := s.queries.GetActiveUserSession(ctx, db.GetActiveUserSessionParams{
		ID:     sessionID,
		UserID: userID,
		Now:    now,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrSessionNotFound
	}
	if err != nil {
		return fmt.Errorf("load active user session: %w", err)
	}
	if now.Sub(sess.LastSeenAt) >= sessionTouchInterval {
		_ = s.queries.TouchUserSession(ctx, db.TouchUserSessionParams{
			ID:         sessionID,
			UserID:     userID,
			LastSeenAt: now,
			ExpiresAt:  sess.ExpiresAt,
		})
	}
	return nil
}

func (s *AccountService) RenewSession(ctx context.Context, userID, sessionID uuid.UUID, now, expiresAt time.Time) error {
	if err := s.queries.TouchUserSession(ctx, db.TouchUserSessionParams{
		ID:         sessionID,
		UserID:     userID,
		LastSeenAt: now,
		ExpiresAt:  expiresAt,
	}); err != nil {
		return fmt.Errorf("renew user session: %w", err)
	}
	return nil
}

func (s *AccountService) ListSessions(ctx context.Context, userID uuid.UUID) ([]db.UserSession, error) {
	rows, err := s.queries.ListActiveUserSessions(ctx, db.ListActiveUserSessionsParams{
		UserID: userID,
		Now:    s.now(),
	})
	if err != nil {
		return nil, fmt.Errorf("list active user sessions: %w", err)
	}
	return rows, nil
}

func (s *AccountService) RevokeSession(ctx context.Context, userID, sessionID uuid.UUID) error {
	now := s.now()
	rows, err := s.queries.RevokeUserSession(ctx, db.RevokeUserSessionParams{
		ID:        sessionID,
		UserID:    userID,
		RevokedAt: pgconv.Timestamptz(now),
	})
	if err != nil {
		return fmt.Errorf("revoke user session: %w", err)
	}
	if rows == 0 {
		return ErrSessionNotFound
	}
	return nil
}

func (s *AccountService) RevokeOtherSessions(ctx context.Context, userID, keepSessionID uuid.UUID) (int, error) {
	now := s.now()
	rows, err := s.queries.RevokeOtherUserSessions(ctx, db.RevokeOtherUserSessionsParams{
		UserID:    userID,
		KeepID:    keepSessionID,
		RevokedAt: pgconv.Timestamptz(now),
		Now:       now,
	})
	if err != nil {
		return 0, fmt.Errorf("revoke other user sessions: %w", err)
	}
	return int(rows), nil
}
