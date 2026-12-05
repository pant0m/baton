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
	"baton/server/pkg/db/pgconv"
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

func mintRunTokenTx(ctx context.Context, q *db.Queries, run db.Run, now time.Time, ttl time.Duration) (string, time.Time, error) {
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
		WorkspaceID: run.WorkspaceID, RunID: run.ID, AgentID: run.AgentID, IssueID: run.IssueID, ChatID: run.ChatID, Scope: runScope(run),
		TokenHash: runTokenHash(raw), ExpiresAt: expires, CreatedAt: now,
	})
	if err != nil {
		return "", time.Time{}, fmt.Errorf("store run token: %w", err)
	}
	return raw, expires, nil
}

func revokeRunTokensTx(ctx context.Context, q *db.Queries, wsID, runID uuid.UUID, now time.Time) error {
	if err := q.RevokeRunTokens(ctx, db.RevokeRunTokensParams{WorkspaceID: wsID, RunID: runID, RevokedAt: pgconv.Timestamptz(now)}); err != nil {
		return fmt.Errorf("revoke run tokens: %w", err)
	}
	return nil
}

func (s *RunService) AuthenticateRunToken(ctx context.Context, raw string) (RunPrincipal, error) {
	if !runTokenFormat.MatchString(raw) {
		return RunPrincipal{}, ErrInvalidRunToken
	}
	row, err := s.queries.FindActiveRunTokenInternal(ctx, db.FindActiveRunTokenInternalParams{TokenHash: runTokenHash(raw), Now: s.now()})
	if errors.Is(err, pgx.ErrNoRows) {
		return RunPrincipal{}, ErrInvalidRunToken
	}
	if err != nil {
		return RunPrincipal{}, fmt.Errorf("authenticate run token: %w", err)
	}
	run, err := s.queries.GetRunInternal(ctx, db.GetRunInternalParams{WorkspaceID: row.WorkspaceID, ID: row.RunID})
	if errors.Is(err, pgx.ErrNoRows) {
		return RunPrincipal{}, ErrInvalidRunToken
	}
	if err != nil {
		return RunPrincipal{}, fmt.Errorf("verify run token scope: %w", err)
	}
	if !activeRun(run.Status) || row.Scope != runScope(run) || row.AgentID != run.AgentID || row.IssueID != run.IssueID || row.ChatID != run.ChatID {
		return RunPrincipal{}, ErrInvalidRunToken
	}
	agent, err := s.queries.GetAgent(ctx, db.GetAgentParams{WorkspaceID: row.WorkspaceID, ID: row.AgentID})
	if errors.Is(err, pgx.ErrNoRows) || agent.ArchivedAt.Valid {
		return RunPrincipal{}, ErrInvalidRunToken
	}
	if err != nil {
		return RunPrincipal{}, fmt.Errorf("verify run token agent: %w", err)
	}
	var triggerUserID uuid.UUID
	var triggerUserRole string
	if run.TriggeredByType == ActorMember {
		triggerUserID = run.TriggeredByID
		member, err := s.queries.GetMember(ctx, db.GetMemberParams{WorkspaceID: row.WorkspaceID, UserID: run.TriggeredByID})
		if errors.Is(err, pgx.ErrNoRows) {
			return RunPrincipal{}, ErrInvalidRunToken
		}
		if err != nil {
			return RunPrincipal{}, fmt.Errorf("verify run token trigger member: %w", err)
		}
		triggerUserRole = member.Role
	}
	if agent.Visibility == AgentVisibilityMembers {
		if err := requireAgentAccess(ctx, s.queries, agent, triggerUserID, ErrInvalidRunToken); err != nil {
			return RunPrincipal{}, err
		}
	}
	var squadID uuid.UUID
	var isSquadLeader bool
	if run.SquadID.Valid && !run.IsGuest {
		squad, err := s.queries.GetSquad(ctx, db.GetSquadParams{WorkspaceID: row.WorkspaceID, ID: run.SquadID.Bytes})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return RunPrincipal{}, fmt.Errorf("verify run token squad: %w", err)
		}
		if err == nil && !squad.ArchivedAt.Valid {
			squadID = squad.ID
			isSquadLeader = squad.LeaderAgentID == row.AgentID
		}
	}
	var delegatedChat, issueCreation, isDocDiscussion bool
	var issueCreationProjectID, docID, docThreadID uuid.UUID
	if row.Scope == "chat" {
		chat, err := s.queries.GetChatInternal(ctx, db.GetChatInternalParams{WorkspaceID: row.WorkspaceID, ID: row.ChatID.Bytes})
		if errors.Is(err, pgx.ErrNoRows) {
			return RunPrincipal{}, ErrInvalidRunToken
		}
		if err != nil {
			return RunPrincipal{}, fmt.Errorf("verify run token chat: %w", err)
		}
		delegatedChat = chat.IssueCreation && !chat.DocID.Valid
		issueCreation = delegatedChat && triggerUserID != uuid.Nil && chat.OwnerUserID == triggerUserID && chat.AgentID == row.AgentID
		if issueCreation {
			issueCreationProjectID = chat.IssueCreationProjectID.Bytes
		}
		if chat.DocID.Valid {
			if !chat.DocThreadID.Valid || triggerUserID == uuid.Nil {
				return RunPrincipal{}, ErrInvalidRunToken
			}
			_, err := s.queries.GetChat(ctx, db.GetChatParams{WorkspaceID: row.WorkspaceID, ID: chat.ID, OwnerUserID: triggerUserID})
			if errors.Is(err, pgx.ErrNoRows) {
				return RunPrincipal{}, ErrInvalidRunToken
			}
			if err != nil {
				return RunPrincipal{}, fmt.Errorf("verify run token discussion access: %w", err)
			}
			isDocDiscussion = true
			docID = chat.DocID.Bytes
			docThreadID = chat.DocThreadID.Bytes
		}
	}
	return RunPrincipal{
		WorkflowStep: run.WorkflowStep, RunID: row.RunID, AgentID: row.AgentID, IssueID: row.IssueID.Bytes, ChatID: row.ChatID.Bytes,
		WorkspaceID: row.WorkspaceID, SquadID: squadID, WakeupID: run.WakeupID.Bytes, DocID: docID, DocThreadID: docThreadID, Scope: row.Scope, IsGuest: run.IsGuest,
		IsChiefOfStaff: agent.IsChiefOfStaff && !delegatedChat && !isDocDiscussion, IsDocDiscussion: isDocDiscussion, IsSquadLeader: isSquadLeader, TriggerUserID: triggerUserID, TriggerUserRole: triggerUserRole,
		IssueCreation: issueCreation, IssueCreationProjectID: issueCreationProjectID,
	}, nil
}

var (
	ErrRunTokenRevoked = errors.New("run token is no longer active")
	ErrRunForbidden    = errors.New("forbidden")
)

func DenyChatRunPrincipal(ctx context.Context) error {
	if run, ok := RunPrincipalFrom(ctx); ok && run.Scope == "chat" && !run.IsChiefOfStaff {
		return ErrRunForbidden
	}
	return nil
}

// DenyOrdinaryChatRunForDoc rejects ordinary non-chief chat runs from mutating
// knowledge base documents, folders, or document comments while permitting
// Chief of Staff runs, document-discussion runs, and issue runs.
func DenyOrdinaryChatRunForDoc(ctx context.Context) error {
	if run, ok := RunPrincipalFrom(ctx); ok && run.Scope == "chat" && !run.IsChiefOfStaff && !run.IsDocDiscussion {
		return ErrRunForbidden
	}
	return nil
}

func fenceRunWrite(ctx context.Context, q *db.Queries, workspaceID uuid.UUID, now func() time.Time) error {
	if err := DenyChatRunPrincipal(ctx); err != nil {
		return err
	}
	return fenceRunTokenWrite(ctx, q, workspaceID, now)
}

func fenceRunTokenWrite(ctx context.Context, q *db.Queries, workspaceID uuid.UUID, now func() time.Time) error {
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
	return checkRunWriteToken(ctx, q, run, authenticated.tokenHash, now)
}

func fenceLockedRunWrite(ctx context.Context, q *db.Queries, locked db.Run, now func() time.Time) error {
	auth, ok := ctx.Value(runPrincipalContextKey{}).(runAuthentication)
	if !ok {
		return nil
	}
	principal := auth.principal
	if principal.Scope == "chat" && !principal.IsChiefOfStaff {
		return ErrRunForbidden
	}
	if locked.ID != principal.RunID || !activeRun(locked.Status) {
		return ErrRunTokenRevoked
	}
	if principal.Scope == "chat" {
		if !locked.ChatID.Valid || locked.ChatID.Bytes != principal.ChatID || locked.AgentID != principal.AgentID || locked.WorkspaceID != principal.WorkspaceID {
			return ErrRunForbidden
		}
	} else if locked.ChatID.Valid || locked.AgentID != principal.AgentID || locked.WorkspaceID != principal.WorkspaceID || locked.IssueID.Bytes != principal.IssueID {
		return ErrRunForbidden
	}
	return checkRunWriteToken(ctx, q, principal, auth.tokenHash, now)
}

func checkRunWriteToken(ctx context.Context, q *db.Queries, run RunPrincipal, hash string, now func() time.Time) error {
	// Read the token in a fresh statement after acquiring the run lock.
	valid, err := q.CheckRunTokenForWrite(ctx, db.CheckRunTokenForWriteParams{
		WorkspaceID: run.WorkspaceID, RunID: run.RunID, TokenHash: hash, ViewerID: run.TriggerUserID, Now: now(),
	})
	if err != nil {
		return fmt.Errorf("recheck run token: %w", err)
	}
	if !valid {
		return ErrRunTokenRevoked
	}
	return nil
}
