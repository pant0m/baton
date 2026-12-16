package service

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"baton/server/internal/config"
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

// maxStoredIDTokenBytes bounds the ID token kept for provider sign-out; a
// larger one is dropped and the session signs out locally only.
const maxStoredIDTokenBytes = 16 << 10

// CreateSession records a signed-in device. idToken is kept only for OIDC
// sessions, to sign the person out of the provider later.
func (s *AccountService) CreateSession(ctx context.Context, userID uuid.UUID, authMethod, userAgent, ipAddress, idToken string) (db.UserSession, error) {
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
		OidcIDToken: pgtype.Text{
			String: idToken,
			Valid:  authMethod == "oidc" && idToken != "" && len(idToken) <= maxStoredIDTokenBytes,
		},
	})
	if err != nil {
		return db.UserSession{}, fmt.Errorf("create user session: %w", err)
	}
	return sess, nil
}

func (s *AccountService) IsSessionActive(ctx context.Context, userID, sessionID uuid.UUID, now time.Time) bool {
	if s == nil || s.queries == nil || userID == uuid.Nil || sessionID == uuid.Nil {
		return true
	}
	_, err := s.queries.GetActiveUserSession(ctx, db.GetActiveUserSessionParams{
		ID:     sessionID,
		UserID: userID,
		Now:    now,
	})
	return err == nil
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
	run := func(q *db.Queries) error {
		rows, err := q.RevokeUserSession(ctx, db.RevokeUserSessionParams{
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
		if err := q.CancelApprovedCLIRemoteLoginsForSession(ctx, db.CancelApprovedCLIRemoteLoginsForSessionParams{
			SessionID: pgconv.UUID(sessionID),
			Now:       pgconv.Timestamptz(now),
		}); err != nil {
			return fmt.Errorf("cancel session remote logins: %w", err)
		}
		return nil
	}
	if s.pool == nil {
		return run(s.queries)
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		return run(s.queries.WithTx(tx))
	})
}

func (s *AccountService) RevokeOtherSessions(ctx context.Context, userID, keepSessionID uuid.UUID) (int, error) {
	now := s.now()
	var revoked int
	run := func(q *db.Queries) error {
		rows, err := q.RevokeOtherUserSessions(ctx, db.RevokeOtherUserSessionsParams{
			UserID:    userID,
			KeepID:    keepSessionID,
			RevokedAt: pgconv.Timestamptz(now),
			Now:       now,
		})
		if err != nil {
			return fmt.Errorf("revoke other user sessions: %w", err)
		}
		if keepSessionID == uuid.Nil {
			if err := q.CancelApprovedCLIRemoteLoginsForUser(ctx, db.CancelApprovedCLIRemoteLoginsForUserParams{
				UserID: pgconv.UUID(userID),
				Now:    pgconv.Timestamptz(now),
			}); err != nil {
				return fmt.Errorf("cancel user remote logins: %w", err)
			}
		} else {
			if err := q.CancelApprovedCLIRemoteLoginsForOtherSessions(ctx, db.CancelApprovedCLIRemoteLoginsForOtherSessionsParams{
				UserID:        pgconv.UUID(userID),
				KeepSessionID: pgconv.UUID(keepSessionID),
				Now:           pgconv.Timestamptz(now),
			}); err != nil {
				return fmt.Errorf("cancel other sessions remote logins: %w", err)
			}
		}
		revoked = int(rows)
		return nil
	}
	if s.pool == nil {
		return revoked, run(s.queries)
	}
	if err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		return run(s.queries.WithTx(tx))
	}); err != nil {
		return 0, err
	}
	return revoked, nil
}

// SignOut revokes the session. For a session created through OIDC whose
// provider advertises an end_session_endpoint, it returns the URL that signs
// the person out of the provider too; otherwise it returns "".
func (s *AccountService) SignOut(ctx context.Context, userID, sessionID uuid.UUID) (string, error) {
	now := s.now()
	var ended db.EndUserSessionRow
	run := func(q *db.Queries) error {
		var err error
		ended, err = q.EndUserSession(ctx, db.EndUserSessionParams{
			ID: sessionID, UserID: userID, RevokedAt: pgconv.Timestamptz(now),
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrSessionNotFound
		}
		if err != nil {
			return fmt.Errorf("end user session: %w", err)
		}
		if err := q.CancelApprovedCLIRemoteLoginsForSession(ctx, db.CancelApprovedCLIRemoteLoginsForSessionParams{
			SessionID: pgconv.UUID(sessionID),
			Now:       pgconv.Timestamptz(now),
		}); err != nil {
			return fmt.Errorf("cancel session remote logins: %w", err)
		}
		return nil
	}
	var err error
	if s.pool == nil {
		err = run(s.queries)
	} else {
		err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			return run(s.queries.WithTx(tx))
		})
	}
	if err != nil {
		return "", err
	}
	if ended.AuthMethod != "oidc" || !ended.OidcIDToken.Valid || !s.oidcConfigured() {
		return "", nil
	}
	doc, err := s.discoverOIDC(ctx)
	if err != nil {
		// The Baton session is already gone; the person signs out locally.
		s.logger.WarnContext(ctx, "read OIDC discovery for sign-out", "error", err)
		return "", nil
	}
	endpoint, err := url.Parse(strings.TrimSpace(doc.EndSessionEndpoint))
	if err != nil || doc.EndSessionEndpoint == "" || (endpoint.Scheme != "https" && endpoint.Scheme != "http") || endpoint.Host == "" {
		return "", nil
	}
	q := endpoint.Query()
	q.Set("id_token_hint", ended.OidcIDToken.String)
	q.Set("client_id", s.config.OIDCClientID)
	q.Set("post_logout_redirect_uri", config.Origin(s.config.AppURL)+"/login")
	endpoint.RawQuery = q.Encode()
	return endpoint.String(), nil
}
