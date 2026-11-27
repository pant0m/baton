package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	db "baton/server/pkg/db/generated"
)

var (
	runTokenFormat     = regexp.MustCompile(`^bat_run_[0-9a-f]{40}$`)
	ErrInvalidRunToken = errors.New("invalid or inactive run token")
)

type RunTokenIdentity struct {
	RunID, AgentID, IssueID, WorkspaceID uuid.UUID
}

func runTokenHash(raw string) string {
	digest := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(digest[:])
}

func mintRunTokenTx(ctx context.Context, q *db.Queries, wsID, runID, agentID, issueID uuid.UUID, now time.Time, ttl time.Duration) (string, time.Time, error) {
	if ttl <= 0 {
		ttl = 4 * time.Hour
	}
	var random [20]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", time.Time{}, fmt.Errorf("generate run token: %w", err)
	}
	raw := "bat_run_" + hex.EncodeToString(random[:])
	expires := now.Add(min(ttl, 24*time.Hour))
	err := q.InsertRunToken(ctx, db.InsertRunTokenParams{
		WorkspaceID: wsID, RunID: runID, AgentID: agentID, IssueID: issueID,
		TokenHash: runTokenHash(raw), ExpiresAt: expires, CreatedAt: now,
	})
	if err != nil {
		return "", time.Time{}, fmt.Errorf("store run token: %w", err)
	}
	return raw, expires, nil
}

func revokeRunTokensTx(ctx context.Context, q *db.Queries, wsID, runID uuid.UUID, now time.Time) error {
	if err := q.RevokeRunTokens(ctx, db.RevokeRunTokensParams{WorkspaceID: wsID, RunID: runID, RevokedAt: runTimestamp(now)}); err != nil {
		return fmt.Errorf("revoke run tokens: %w", err)
	}
	return nil
}

func (s *RunService) AuthenticateRunToken(ctx context.Context, raw string) (RunTokenIdentity, error) {
	if !runTokenFormat.MatchString(raw) {
		return RunTokenIdentity{}, ErrInvalidRunToken
	}
	row, err := s.queries.FindActiveRunToken(ctx, db.FindActiveRunTokenParams{TokenHash: runTokenHash(raw), Now: s.now()})
	if errors.Is(err, pgx.ErrNoRows) {
		return RunTokenIdentity{}, ErrInvalidRunToken
	}
	if err != nil {
		return RunTokenIdentity{}, fmt.Errorf("authenticate run token: %w", err)
	}
	return RunTokenIdentity{RunID: row.RunID, AgentID: row.AgentID, IssueID: row.IssueID, WorkspaceID: row.WorkspaceID}, nil
}
