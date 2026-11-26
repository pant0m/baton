package service

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"baton/server/internal/auth"
	"baton/server/internal/config"
	db "baton/server/pkg/db/generated"
)

const (
	CodeTTL       = 10 * time.Minute
	codeCooldown  = 60 * time.Second
	codeHourlyCap = 5
	codeCapWindow = time.Hour
)

var (
	ErrInvalidCode      = errors.New("invalid or expired code")
	ErrSignupNotAllowed = errors.New("signup not allowed")
)

type ErrValidation struct {
	Field   string
	Message string
}

func (e ErrValidation) Error() string { return e.Message }

type ErrRateLimited struct {
	RetryAfter time.Duration
}

func (e ErrRateLimited) Error() string { return "too many codes requested, try again later" }

type AccountService struct {
	pool    *pgxpool.Pool
	queries *db.Queries
	config  config.Config
	now     func() time.Time
	logger  *slog.Logger
}

func NewAccountService(pool *pgxpool.Pool, queries *db.Queries, cfg config.Config, now func() time.Time, logger *slog.Logger) *AccountService {
	return &AccountService{pool: pool, queries: queries, config: cfg, now: now, logger: logger}
}

func normalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

func (s *AccountService) SendCode(ctx context.Context, email string) (string, error) {
	email = normalizeEmail(email)
	if !strings.Contains(email, "@") {
		return "", ErrValidation{Field: "email", Message: "email must contain @"}
	}

	devCode := s.config.DevVerificationCode
	code := devCode
	if code == "" {
		var err error
		code, err = auth.NewCode()
		if err != nil {
			return "", err
		}
	}

	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		// Row locks cannot serialize issuance when the email has no code yet.
		if err := q.LockVerificationCodeIssuance(ctx, email); err != nil {
			return fmt.Errorf("lock code issuance: %w", err)
		}
		_, err := q.GetUserByEmail(ctx, email)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			if !SignupAllowed(s.config, email) {
				return ErrSignupNotAllowed
			}
		case err != nil:
			return fmt.Errorf("look up user by email: %w", err)
		}
		now := s.now()
		if devCode == "" {
			if err := checkCodeIssuanceLimit(ctx, q, email, now); err != nil {
				return err
			}
		}
		if err := q.InvalidateVerificationCodes(ctx, email); err != nil {
			return fmt.Errorf("invalidate previous codes: %w", err)
		}
		if _, err := q.CreateVerificationCode(ctx, db.CreateVerificationCodeParams{
			Email: email, CodeHash: auth.HashCode(code), ExpiresAt: now.Add(CodeTTL), CreatedAt: now,
		}); err != nil {
			return fmt.Errorf("store verification code: %w", err)
		}
		return nil
	})
	if errors.Is(err, ErrSignupNotAllowed) {
		return "", ErrSignupNotAllowed
	}
	if err != nil {
		return "", fmt.Errorf("issue verification code: %w", err)
	}
	if devCode == "" {
		s.logger.Info("email verification code", "email", email, "code", code)
	}
	return devCode, nil
}

func checkCodeIssuanceLimit(ctx context.Context, q *db.Queries, email string, now time.Time) error {
	issuance, err := q.GetVerificationCodeIssuance(ctx, db.GetVerificationCodeIssuanceParams{
		Email: email,
		// A code exactly one hour old has left the window at PostgreSQL's precision.
		WindowStart: now.Add(-codeCapWindow + time.Microsecond),
	})
	if err != nil {
		return fmt.Errorf("load verification code issuance: %w", err)
	}
	if issuance.IssuedCount == 0 {
		return nil
	}

	retry := issuance.Latest.Add(codeCooldown).Sub(now)
	if issuance.IssuedCount >= codeHourlyCap {
		// The fifth newest code must age out even if older rows also exist.
		capCode, err := q.GetVerificationCodeCreatedAt(ctx, db.GetVerificationCodeCreatedAtParams{
			Email: email, CodeOffset: codeHourlyCap - 1,
		})
		if err != nil {
			return fmt.Errorf("load verification code at issuance cap: %w", err)
		}
		retry = max(retry, capCode.Add(codeCapWindow).Sub(now))
	}
	if retry > 0 {
		return ErrRateLimited{RetryAfter: ((retry-1)/time.Second + 1) * time.Second}
	}
	return nil
}

func (s *AccountService) VerifyCode(ctx context.Context, email, code string) (db.User, bool, error) {
	email = normalizeEmail(email)
	name, _, ok := strings.Cut(email, "@")
	if !ok {
		return db.User{}, false, ErrInvalidCode
	}
	var user db.User
	var verified, isNew bool
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		record, err := q.GetLatestUsableVerificationCode(ctx, db.GetLatestUsableVerificationCodeParams{
			Email: email, Now: s.now(),
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("lock verification code: %w", err)
		}
		if record.Attempts >= 5 {
			return nil
		}
		if subtle.ConstantTimeCompare([]byte(record.CodeHash), []byte(auth.HashCode(code))) != 1 {
			if err := q.IncrementVerificationAttempts(ctx, record.ID); err != nil {
				return fmt.Errorf("increment verification attempts: %w", err)
			}
			// Commit the attempt before reporting the verification failure.
			return nil
		}

		user, err = q.GetUserByEmail(ctx, email)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			if !SignupAllowed(s.config, email) {
				return nil
			}
			user, err = q.CreateUser(ctx, db.CreateUserParams{Email: email, Name: name})
			if err != nil {
				return fmt.Errorf("create user: %w", err)
			}
			isNew = true
		case err != nil:
			return fmt.Errorf("look up user by email: %w", err)
		}
		if err := q.ConsumeVerificationCode(ctx, record.ID); err != nil {
			return fmt.Errorf("consume verification code: %w", err)
		}
		verified = true
		return nil
	})
	if err != nil {
		return db.User{}, false, fmt.Errorf("verify code: %w", err)
	}
	if !verified {
		return db.User{}, false, ErrInvalidCode
	}
	return user, isNew, nil
}

func (s *AccountService) UpdateName(ctx context.Context, userID uuid.UUID, name string) (db.User, error) {
	name = strings.TrimSpace(name)
	if count := utf8.RuneCountInString(name); count < 1 || count > 80 {
		return db.User{}, ErrValidation{Field: "name", Message: "name must be 1 to 80 characters"}
	}
	user, err := s.queries.UpdateUserName(ctx, db.UpdateUserNameParams{ID: userID, Name: name})
	if err != nil {
		return db.User{}, fmt.Errorf("update user name: %w", err)
	}
	return user, nil
}

func (s *AccountService) GetUserByID(ctx context.Context, id uuid.UUID) (db.User, error) {
	user, err := s.queries.GetUserByID(ctx, id)
	if err != nil {
		return db.User{}, fmt.Errorf("get user by ID: %w", err)
	}
	return user, nil
}

func (s *AccountService) ListWorkspacesForUser(ctx context.Context, id uuid.UUID) ([]db.ListWorkspacesForUserRow, error) {
	rows, err := s.queries.ListWorkspacesForUser(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("list user workspaces: %w", err)
	}
	return rows, nil
}
