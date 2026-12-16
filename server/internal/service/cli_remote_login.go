package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"baton/server/internal/auth"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

const (
	CLIRemoteLoginTTL           = 10 * time.Minute
	maxCLIRemoteDeviceNameRunes = 74
	cliRemoteCodeAlphabet       = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	cliRemoteCodeRawLen         = 16
	cliRemoteCreateLimitPerMin  = 10
	cliRemotePollLimitPerMin    = 60
	cliRemoteRateWindow         = time.Minute
)

var (
	ErrCLIRemoteLoginNotFound  = errors.New("remote login request not found")
	ErrCLIRemoteLoginInactive  = errors.New("remote login request has expired or is no longer active")
	ErrCLIRemoteLoginCancelled = errors.New("remote login request was cancelled")
)

type CLIRemoteLoginCreated struct {
	Code       string    `json:"code"`
	PollSecret string    `json:"poll_secret"`
	ExpiresAt  time.Time `json:"expires_at"`
	ExpiresIn  int       `json:"expires_in"`
}

type CLIRemoteLoginView struct {
	DeviceName string    `json:"device_name"`
	Status     string    `json:"status"`
	ExpiresAt  time.Time `json:"expires_at"`
}

type CLIRemoteExchangeResult struct {
	Status    string     `json:"status"`
	Token     string     `json:"token,omitempty"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
}

type ipRateWindow struct {
	mu      sync.Mutex
	entries map[string][]time.Time
}

func (l *ipRateWindow) allow(bucket, ip string, limit int, window time.Duration, now time.Time) (time.Duration, bool) {
	ip = strings.TrimSpace(ip)
	if ip == "" || limit <= 0 {
		return 0, true
	}
	key := bucket + ":" + ip
	cutoff := now.Add(-window)

	l.mu.Lock()
	defer l.mu.Unlock()
	if l.entries == nil {
		l.entries = make(map[string][]time.Time)
	}
	if len(l.entries) > 256 {
		for k, ts := range l.entries {
			kept := ts[:0]
			for _, t := range ts {
				if t.After(cutoff) {
					kept = append(kept, t)
				}
			}
			if len(kept) == 0 {
				delete(l.entries, k)
			} else {
				l.entries[k] = kept
			}
		}
	}
	recent := l.entries[key][:0]
	for _, t := range l.entries[key] {
		if t.After(cutoff) {
			recent = append(recent, t)
		}
	}
	if len(recent) >= limit {
		l.entries[key] = recent
		wait := recent[0].Add(window).Sub(now)
		if wait < time.Second {
			wait = time.Second
		} else {
			wait = ((wait - 1) / time.Second * time.Second) + time.Second
		}
		return wait, false
	}
	l.entries[key] = append(recent, now)
	return 0, true
}

func validateCLIRemoteDeviceName(raw string) (string, error) {
	return validateName(raw, "device_name", maxCLIRemoteDeviceNameRunes)
}

func generateCLIRemoteCode() (string, error) {
	var random [cliRemoteCodeRawLen]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", fmt.Errorf("generate remote login code: %w", err)
	}
	var raw [cliRemoteCodeRawLen]byte
	for i, b := range random {
		raw[i] = cliRemoteCodeAlphabet[int(b)&31]
	}
	return formatCLIRemoteCode(string(raw[:])), nil
}

func formatCLIRemoteCode(raw16 string) string {
	return raw16[0:4] + "-" + raw16[4:8] + "-" + raw16[8:12] + "-" + raw16[12:16]
}

func normalizeCLIRemoteCode(raw string) (string, bool) {
	var b strings.Builder
	b.Grow(cliRemoteCodeRawLen)
	for _, r := range strings.ToUpper(strings.TrimSpace(raw)) {
		if r == '-' || r == ' ' {
			continue
		}
		if !strings.ContainsRune(cliRemoteCodeAlphabet, r) {
			return "", false
		}
		b.WriteRune(r)
		if b.Len() > cliRemoteCodeRawLen {
			return "", false
		}
	}
	if b.Len() != cliRemoteCodeRawLen {
		return "", false
	}
	return formatCLIRemoteCode(b.String()), true
}

func generateCLIRemotePollSecret() (string, error) {
	var random [32]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", fmt.Errorf("generate remote login poll secret: %w", err)
	}
	return hex.EncodeToString(random[:]), nil
}

func normalizeCLIRemotePollSecret(raw string) (string, bool) {
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	if len(trimmed) != 64 {
		return "", false
	}
	if _, err := hex.DecodeString(trimmed); err != nil {
		return "", false
	}
	return trimmed, true
}

func cliRemoteSHA256(value string) []byte {
	sum := sha256.Sum256([]byte(value))
	return sum[:]
}

func (s *AccountService) checkCLIRemoteRateLimit(bucket, ip string, limit int, now time.Time) error {
	if retry, ok := s.remoteLoginLimiter.allow(bucket, ip, limit, cliRemoteRateWindow, now); !ok {
		return ErrRateLimited{RetryAfter: retry}
	}
	return nil
}

func (s *AccountService) CreateCLIRemoteLogin(ctx context.Context, deviceName, clientIP string) (CLIRemoteLoginCreated, error) {
	cleanName, err := validateCLIRemoteDeviceName(deviceName)
	if err != nil {
		return CLIRemoteLoginCreated{}, err
	}
	now := s.now()
	if err := s.checkCLIRemoteRateLimit("create", clientIP, cliRemoteCreateLimitPerMin, now); err != nil {
		return CLIRemoteLoginCreated{}, err
	}
	if err := s.queries.DeleteExpiredCLIRemoteLogins(ctx, now.Add(-24*time.Hour)); err != nil {
		return CLIRemoteLoginCreated{}, fmt.Errorf("prune expired cli remote logins: %w", err)
	}

	code, err := generateCLIRemoteCode()
	if err != nil {
		return CLIRemoteLoginCreated{}, err
	}
	pollSecret, err := generateCLIRemotePollSecret()
	if err != nil {
		return CLIRemoteLoginCreated{}, err
	}
	expiresAt := now.Add(CLIRemoteLoginTTL)
	row, err := s.queries.CreateCLIRemoteLogin(ctx, db.CreateCLIRemoteLoginParams{
		CodeSha256:       cliRemoteSHA256(code),
		PollSecretSha256: cliRemoteSHA256(pollSecret),
		DeviceName:       cleanName,
		ExpiresAt:        expiresAt,
		CreatedAt:        now,
	})
	if err != nil {
		return CLIRemoteLoginCreated{}, fmt.Errorf("create remote login request: %w", err)
	}
	return CLIRemoteLoginCreated{
		Code:       code,
		PollSecret: pollSecret,
		ExpiresAt:  row.ExpiresAt,
		ExpiresIn:  int(CLIRemoteLoginTTL / time.Second),
	}, nil
}

func cliRemoteViewStatus(row db.CliRemoteLogin, viewerUserID uuid.UUID, now time.Time) string {
	status := row.Status
	if (status == "pending" || status == "approved") && !now.Before(row.ExpiresAt) {
		return "expired"
	}
	if status == "approved" && (!row.ApprovedByUserID.Valid || row.ApprovedByUserID.Bytes != viewerUserID) {
		return "consumed"
	}
	return status
}

func (s *AccountService) GetCLIRemoteLogin(ctx context.Context, userID, sessionID uuid.UUID, rawCode string) (CLIRemoteLoginView, error) {
	if userID == uuid.Nil || sessionID == uuid.Nil {
		return CLIRemoteLoginView{}, ErrSessionNotFound
	}
	now := s.now()
	if _, err := s.queries.GetActiveUserSession(ctx, db.GetActiveUserSessionParams{
		ID:     sessionID,
		UserID: userID,
		Now:    now,
	}); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return CLIRemoteLoginView{}, ErrSessionNotFound
		}
		return CLIRemoteLoginView{}, fmt.Errorf("verify session for remote login: %w", err)
	}
	code, ok := normalizeCLIRemoteCode(rawCode)
	if !ok {
		return CLIRemoteLoginView{}, ErrCLIRemoteLoginNotFound
	}
	row, err := s.queries.GetCLIRemoteLoginByCodeHash(ctx, cliRemoteSHA256(code))
	if errors.Is(err, pgx.ErrNoRows) {
		return CLIRemoteLoginView{}, ErrCLIRemoteLoginNotFound
	}
	if err != nil {
		return CLIRemoteLoginView{}, fmt.Errorf("load remote login request: %w", err)
	}
	return CLIRemoteLoginView{
		DeviceName: row.DeviceName,
		Status:     cliRemoteViewStatus(row, userID, now),
		ExpiresAt:  row.ExpiresAt,
	}, nil
}

func (s *AccountService) ApproveCLIRemoteLogin(ctx context.Context, userID, sessionID uuid.UUID, rawCode string) (CLIRemoteLoginView, error) {
	if userID == uuid.Nil || sessionID == uuid.Nil {
		return CLIRemoteLoginView{}, ErrSessionNotFound
	}
	code, ok := normalizeCLIRemoteCode(rawCode)
	if !ok {
		return CLIRemoteLoginView{}, ErrCLIRemoteLoginNotFound
	}
	codeHash := cliRemoteSHA256(code)

	var out CLIRemoteLoginView
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		now := s.now()
		if _, err := q.LockActiveUserSession(ctx, db.LockActiveUserSessionParams{
			ID:     sessionID,
			UserID: userID,
			Now:    now,
		}); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrSessionNotFound
			}
			return fmt.Errorf("lock approving session: %w", err)
		}
		row, err := q.LockCLIRemoteLoginByCodeHash(ctx, codeHash)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrCLIRemoteLoginNotFound
		}
		if err != nil {
			return fmt.Errorf("lock remote login request: %w", err)
		}
		if !now.Before(row.ExpiresAt) {
			return ErrCLIRemoteLoginInactive
		}
		if row.Status == "approved" &&
			row.ApprovedByUserID.Valid && row.ApprovedByUserID.Bytes == userID &&
			row.ApprovedSessionID.Valid && row.ApprovedSessionID.Bytes == sessionID {
			out = CLIRemoteLoginView{
				DeviceName: row.DeviceName,
				Status:     "approved",
				ExpiresAt:  row.ExpiresAt,
			}
			return nil
		}
		if row.Status != "pending" {
			return ErrCLIRemoteLoginInactive
		}
		updated, err := q.ApproveCLIRemoteLogin(ctx, db.ApproveCLIRemoteLoginParams{
			ID:        row.ID,
			UserID:    pgconv.UUID(userID),
			SessionID: pgconv.UUID(sessionID),
			Now:       pgconv.Timestamptz(now),
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrCLIRemoteLoginInactive
		}
		if err != nil {
			return fmt.Errorf("approve remote login request: %w", err)
		}
		out = CLIRemoteLoginView{
			DeviceName: updated.DeviceName,
			Status:     updated.Status,
			ExpiresAt:  updated.ExpiresAt,
		}
		return nil
	})
	return out, err
}

func (s *AccountService) CancelCLIRemoteLogin(ctx context.Context, userID, sessionID uuid.UUID, rawCode string) (CLIRemoteLoginView, error) {
	if userID == uuid.Nil || sessionID == uuid.Nil {
		return CLIRemoteLoginView{}, ErrSessionNotFound
	}
	code, ok := normalizeCLIRemoteCode(rawCode)
	if !ok {
		return CLIRemoteLoginView{}, ErrCLIRemoteLoginNotFound
	}
	codeHash := cliRemoteSHA256(code)

	var out CLIRemoteLoginView
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		now := s.now()
		if _, err := q.LockActiveUserSession(ctx, db.LockActiveUserSessionParams{
			ID:     sessionID,
			UserID: userID,
			Now:    now,
		}); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrSessionNotFound
			}
			return fmt.Errorf("lock session for remote login cancel: %w", err)
		}
		row, err := q.LockCLIRemoteLoginByCodeHash(ctx, codeHash)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrCLIRemoteLoginNotFound
		}
		if err != nil {
			return fmt.Errorf("lock remote login request for cancel: %w", err)
		}
		if row.Status == "cancelled" {
			out = CLIRemoteLoginView{
				DeviceName: row.DeviceName,
				Status:     "cancelled",
				ExpiresAt:  row.ExpiresAt,
			}
			return nil
		}
		if !now.Before(row.ExpiresAt) || row.Status == "consumed" {
			return ErrCLIRemoteLoginInactive
		}
		if row.Status == "approved" && (!row.ApprovedByUserID.Valid || row.ApprovedByUserID.Bytes != userID) {
			return ErrCLIRemoteLoginInactive
		}
		if _, err := q.CancelCLIRemoteLogin(ctx, db.CancelCLIRemoteLoginParams{
			ID:  row.ID,
			Now: pgconv.Timestamptz(now),
		}); err != nil {
			return fmt.Errorf("cancel remote login request: %w", err)
		}
		out = CLIRemoteLoginView{
			DeviceName: row.DeviceName,
			Status:     "cancelled",
			ExpiresAt:  row.ExpiresAt,
		}
		return nil
	})
	return out, err
}

func (s *AccountService) ExchangeCLIRemoteLogin(ctx context.Context, rawCode, rawSecret, clientIP string) (CLIRemoteExchangeResult, error) {
	if strings.TrimSpace(rawCode) == "" {
		return CLIRemoteExchangeResult{}, ErrValidation{Field: "code", Message: "code is required"}
	}
	if strings.TrimSpace(rawSecret) == "" {
		return CLIRemoteExchangeResult{}, ErrValidation{Field: "poll_secret", Message: "poll_secret is required"}
	}
	now := s.now()
	if err := s.checkCLIRemoteRateLimit("exchange", clientIP, cliRemotePollLimitPerMin, now); err != nil {
		return CLIRemoteExchangeResult{}, err
	}
	code, okCode := normalizeCLIRemoteCode(rawCode)
	secret, okSecret := normalizeCLIRemotePollSecret(rawSecret)
	if !okCode || !okSecret {
		return CLIRemoteExchangeResult{}, ErrCLIRemoteLoginInactive
	}
	codeHash := cliRemoteSHA256(code)
	secretHash := cliRemoteSHA256(secret)

	row, err := s.queries.GetCLIRemoteLoginByCodeHash(ctx, codeHash)
	if errors.Is(err, pgx.ErrNoRows) {
		return CLIRemoteExchangeResult{}, ErrCLIRemoteLoginInactive
	}
	if err != nil {
		return CLIRemoteExchangeResult{}, fmt.Errorf("load remote login for exchange: %w", err)
	}
	if subtle.ConstantTimeCompare(row.PollSecretSha256, secretHash) != 1 {
		return CLIRemoteExchangeResult{}, ErrCLIRemoteLoginInactive
	}
	if !now.Before(row.ExpiresAt) {
		return CLIRemoteExchangeResult{}, ErrCLIRemoteLoginInactive
	}
	switch row.Status {
	case "pending":
		return CLIRemoteExchangeResult{Status: "pending"}, nil
	case "cancelled":
		return CLIRemoteExchangeResult{}, ErrCLIRemoteLoginCancelled
	case "consumed":
		return CLIRemoteExchangeResult{}, ErrCLIRemoteLoginInactive
	case "approved":
	default:
		return CLIRemoteExchangeResult{}, ErrCLIRemoteLoginInactive
	}
	if !row.ApprovedByUserID.Valid || !row.ApprovedSessionID.Valid {
		return CLIRemoteExchangeResult{}, ErrCLIRemoteLoginInactive
	}
	approvedUserID := row.ApprovedByUserID.Bytes
	approvedSessionID := row.ApprovedSessionID.Bytes

	var out CLIRemoteExchangeResult
	var sessionRevoked bool
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		txNow := s.now()
		_, sessErr := q.LockActiveUserSession(ctx, db.LockActiveUserSessionParams{
			ID:     approvedSessionID,
			UserID: approvedUserID,
			Now:    txNow,
		})
		if sessErr != nil && !errors.Is(sessErr, pgx.ErrNoRows) {
			return fmt.Errorf("lock approving session for exchange: %w", sessErr)
		}
		locked, err := q.LockCLIRemoteLoginByCodeHash(ctx, codeHash)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrCLIRemoteLoginInactive
		}
		if err != nil {
			return fmt.Errorf("lock remote login for exchange: %w", err)
		}
		if subtle.ConstantTimeCompare(locked.PollSecretSha256, secretHash) != 1 {
			return ErrCLIRemoteLoginInactive
		}
		if locked.Status == "cancelled" {
			return ErrCLIRemoteLoginCancelled
		}
		if locked.Status != "approved" || !txNow.Before(locked.ExpiresAt) {
			return ErrCLIRemoteLoginInactive
		}
		if !locked.ApprovedByUserID.Valid || locked.ApprovedByUserID.Bytes != approvedUserID ||
			!locked.ApprovedSessionID.Valid || locked.ApprovedSessionID.Bytes != approvedSessionID {
			return ErrCLIRemoteLoginInactive
		}
		if errors.Is(sessErr, pgx.ErrNoRows) {
			if _, cancelErr := q.CancelCLIRemoteLogin(ctx, db.CancelCLIRemoteLoginParams{
				ID:  locked.ID,
				Now: pgconv.Timestamptz(txNow),
			}); cancelErr != nil {
				return fmt.Errorf("cancel remote login after session revocation: %w", cancelErr)
			}
			sessionRevoked = true
			return nil
		}

		tokenName := "CLI (" + locked.DeviceName + ")"
		plain, tokenHash, prefix, err := auth.NewAccessToken()
		if err != nil {
			return err
		}
		expiresAt := txNow.Add(DefaultAccessTokenExpiryDays * tokenDay)
		createdToken, err := q.CreateAccessToken(ctx, db.CreateAccessTokenParams{
			UserID:      approvedUserID,
			Name:        tokenName,
			TokenHash:   tokenHash,
			TokenPrefix: prefix,
			ExpiresAt:   pgconv.Timestamptz(expiresAt),
		})
		if err != nil {
			return fmt.Errorf("mint remote login access token: %w", err)
		}
		consumed, err := q.ConsumeCLIRemoteLogin(ctx, db.ConsumeCLIRemoteLoginParams{
			ID:  locked.ID,
			Now: pgconv.Timestamptz(txNow),
		})
		if err != nil {
			return fmt.Errorf("consume remote login request: %w", err)
		}
		if consumed != 1 {
			return ErrCLIRemoteLoginInactive
		}
		out = CLIRemoteExchangeResult{
			Status:    "approved",
			Token:     plain,
			ExpiresAt: pgconv.PtrTimestamptz(createdToken.ExpiresAt),
		}
		return nil
	})
	if err != nil {
		return CLIRemoteExchangeResult{}, err
	}
	if sessionRevoked {
		return CLIRemoteExchangeResult{}, ErrCLIRemoteLoginInactive
	}
	return out, nil
}
