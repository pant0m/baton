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

type RunTokenIdentity = RunPrincipal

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
		WorkspaceID: wsID, RunID: runID, AgentID: agentID, IssueID: issueUUID(issueID), Scope: "issue",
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

func (s *RunService) AuthenticateRunToken(ctx context.Context, raw string) (RunPrincipal, error) {
	if !runTokenFormat.MatchString(raw) {
		return RunPrincipal{}, ErrInvalidRunToken
	}
	row, err := s.queries.FindActiveRunToken(ctx, db.FindActiveRunTokenParams{TokenHash: runTokenHash(raw), Now: s.now()})
	if errors.Is(err, pgx.ErrNoRows) {
		return RunPrincipal{}, ErrInvalidRunToken
	}
	if err != nil {
		return RunPrincipal{}, fmt.Errorf("authenticate run token: %w", err)
	}
	return RunPrincipal{RunID: row.RunID, AgentID: row.AgentID, IssueID: row.IssueID.Bytes, WorkspaceID: row.WorkspaceID}, nil
}

var (
	ErrRunTokenRevoked = errors.New("run token is no longer active")
	ErrRunForbidden    = errors.New("forbidden")
)

func fenceRunWrite(ctx context.Context, q *db.Queries, workspaceID uuid.UUID, now func() time.Time) error {
	authenticated, ok := ctx.Value(runPrincipalContextKey{}).(runAuthentication)
	if !ok {
		return nil
	}
	run := authenticated.principal
	if run.WorkspaceID != workspaceID {
		return ErrRunForbidden
	}
	status, err := q.LockRunStatusForShare(ctx, db.LockRunStatusForShareParams{WorkspaceID: workspaceID, ID: run.RunID})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return ErrRunTokenRevoked
	case err != nil:
		return fmt.Errorf("lock source run: %w", err)
	case !activeRun(status):
		return ErrRunTokenRevoked
	}
	// Read the token in a fresh statement after acquiring the run lock.
	valid, err := q.CheckRunTokenForWrite(ctx, db.CheckRunTokenForWriteParams{
		WorkspaceID: workspaceID, RunID: run.RunID, TokenHash: authenticated.tokenHash, Now: now(),
	})
	if err != nil {
		return fmt.Errorf("recheck run token: %w", err)
	}
	if !valid {
		return ErrRunTokenRevoked
	}
	return nil
}
