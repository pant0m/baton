package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	dbpkg "baton/server/pkg/db"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

func (s *WorkspaceService) Delete(ctx context.Context, wsID, actorID uuid.UUID) error {
	if _, ok := RunPrincipalFrom(ctx); ok {
		return ErrRunForbidden
	}
	var revokedUsers []uuid.UUID
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		member, err := q.LockWorkspaceMemberForUpdate(ctx, db.LockWorkspaceMemberForUpdateParams{
			WorkspaceID: wsID, UserID: actorID,
		})
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return ErrNotMember
		case err != nil:
			return fmt.Errorf("lock workspace member: %w", err)
		case member.Role != RoleOwner:
			return ErrForbidden
		}
		if _, err := q.LockWorkspaceForWrite(ctx, wsID); errors.Is(err, pgx.ErrNoRows) {
			return ErrWorkspaceNotFound
		} else if err != nil {
			return fmt.Errorf("lock workspace: %w", err)
		}
		now := s.now()
		if err := q.SoftDeleteWorkspace(ctx, db.SoftDeleteWorkspaceParams{WorkspaceID: wsID, Now: pgconv.Timestamptz(now)}); err != nil {
			return err
		}
		// Revoke sessions, PATs, and unused daemon setup tokens for other members who no
		// longer belong to any active workspace after this deletion (the deleting owner
		// stays signed in with workspaces: [] so they can create a new workspace).
		revokedUsers, err = q.ListUsersWithNoOtherActiveWorkspaces(ctx, db.ListUsersWithNoOtherActiveWorkspacesParams{
			WorkspaceID: wsID,
			ActorID:     actorID,
		})
		if err != nil {
			return fmt.Errorf("list members with no remaining workspaces: %w", err)
		}
		wsScope := []uuid.UUID{wsID}
		for _, uid := range revokedUsers {
			if err := revokeAccountAccessTx(ctx, q, uid, wsScope, now); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("soft-delete workspace: %w", err)
	}
	if s.OnWorkspaceDeleted != nil {
		s.OnWorkspaceDeleted(wsID)
	}
	if s.OnAccountSignedOut != nil {
		for _, uid := range revokedUsers {
			s.OnAccountSignedOut(uid)
		}
	}
	return nil
}

// TrackWorkspaceWrite registers before checking workspace access, so a write
// admitted before deletion can finish before the local purge worker starts.
func (s *WorkspaceService) TrackWorkspaceWrite(wsID uuid.UUID) func() {
	s.writesMu.Lock()
	s.writes[wsID]++
	s.writesMu.Unlock()
	return func() {
		s.writesMu.Lock()
		defer s.writesMu.Unlock()
		s.writes[wsID]--
		if s.writes[wsID] == 0 {
			delete(s.writes, wsID)
		}
	}
}

func (s *WorkspaceService) PurgeDeletedWorkspace(ctx context.Context, wsID uuid.UUID) error {
	deleted, err := s.queries.IsWorkspaceDeleted(ctx, wsID)
	if err != nil {
		return fmt.Errorf("check workspace tombstone: %w", err)
	}
	if !deleted {
		return nil
	}
	s.writesMu.Lock()
	active := s.writes[wsID]
	s.writesMu.Unlock()
	if active != 0 {
		return nil
	}

	q := s.queries
	// Each call commits independently, including each batch of ranked rows.
	for {
		n, err := q.PurgeWorkspaceAttachments(ctx, db.PurgeWorkspaceAttachmentsParams{WorkspaceID: wsID, Now: s.now()})
		if err != nil {
			return fmt.Errorf("purge workspace attachments: %w", err)
		}
		if n == 0 {
			break
		}
		if s.OnWorkspaceFilesQueued != nil {
			s.OnWorkspaceFilesQueued()
		}
	}
	for _, step := range dbpkg.WorkspacePurgeSteps {
		for {
			n, err := dbpkg.PurgeWorkspaceBatch(ctx, s.pool, wsID, step)
			if err != nil {
				return fmt.Errorf("purge workspace %s: %w", step.Table, err)
			}
			if n == 0 {
				break
			}
		}
	}
	if err := q.DeleteWorkspaceTombstone(ctx, wsID); err != nil {
		return fmt.Errorf("purge workspace tombstone: %w", err)
	}
	return nil
}

func (s *WorkspaceService) PurgeDeletedWorkspaces(ctx context.Context) error {
	ids, err := s.queries.ListDeletedWorkspaceIDs(ctx)
	if err != nil {
		return fmt.Errorf("list deleted workspaces: %w", err)
	}
	var failures []error
	for _, id := range ids {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := s.PurgeDeletedWorkspace(ctx, id); err != nil {
			failures = append(failures, fmt.Errorf("purge deleted workspace %s: %w", id, err))
		}
	}
	return errors.Join(failures...)
}

func (s *WorkspaceService) StartPurgeWorker(ctx context.Context, logger *slog.Logger) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for ctx.Err() == nil {
			if err := s.PurgeDeletedWorkspaces(ctx); err != nil && ctx.Err() == nil {
				logger.Error("purge deleted workspaces", "error", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	return done
}
