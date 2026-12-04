package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

func (s *WorkspaceService) Delete(ctx context.Context, wsID, actorID uuid.UUID) error {
	if _, ok := RunPrincipalFrom(ctx); ok {
		return ErrRunForbidden
	}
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
		return q.SoftDeleteWorkspace(ctx, db.SoftDeleteWorkspaceParams{WorkspaceID: wsID, Now: pgconv.Timestamptz(s.now())})
	})
	if err != nil {
		return fmt.Errorf("soft-delete workspace: %w", err)
	}
	if s.OnWorkspaceDeleted != nil {
		s.OnWorkspaceDeleted(wsID)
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
	purgeAttachments := func(ctx context.Context, wsID uuid.UUID) (int64, error) {
		n, err := q.PurgeWorkspaceAttachments(ctx, db.PurgeWorkspaceAttachmentsParams{WorkspaceID: wsID, Now: s.now()})
		if err == nil && n != 0 && s.OnWorkspaceFilesQueued != nil {
			s.OnWorkspaceFilesQueued()
		}
		return n, err
	}
	for _, purge := range []struct {
		name string
		run  func(context.Context, uuid.UUID) (int64, error)
	}{
		{"attachments", purgeAttachments},
		{"issue statuses", q.PurgeWorkspaceIssueStatuses},
		{"workflows", q.PurgeWorkspaceWorkflows},
		{"projects", q.PurgeWorkspaceProjects},
		{"issues", q.PurgeWorkspaceIssues},
		{"chats", q.PurgeWorkspaceChats},
		{"labels", q.PurgeWorkspaceLabels},
		{"comments", q.PurgeWorkspaceComments},
		{"runtimes", q.PurgeWorkspaceRuntimes},
		{"squads", q.PurgeWorkspaceSquads},
		{"agents", q.PurgeWorkspaceAgents},
		{"skills", q.PurgeWorkspaceSkills},
		{"MCP servers", q.PurgeWorkspaceMCPServers},
		{"plugins", q.PurgeWorkspacePlugins},
		{"runs", q.PurgeWorkspaceRuns},
		{"run inputs", q.PurgeWorkspaceRunInputs},
		{"peer asks", q.PurgeWorkspacePeerAsks},
		{"members", q.PurgeWorkspaceMembers},
		{"issue details", q.PurgeWorkspaceIssueDetails},
		{"settings", q.PurgeWorkspaceSettings},
		{"project and workflow details", q.PurgeWorkspaceProjectWorkflowDetails},
		{"project activity details", func(ctx context.Context, wsID uuid.UUID) (int64, error) {
			n, err := q.PurgeWorkspaceProjectActivityDetails(ctx, wsID)
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == "42P01" {
				// Tables added after migration 079 do not exist yet during older migration tests.
				return 0, nil
			}
			return n, err
		}},
		{"document details", q.PurgeWorkspaceDocumentDetails},
		{"discussion details", q.PurgeWorkspaceDiscussionDetails},
		{"agent details", q.PurgeWorkspaceAgentDetails},
		{"runtime details", q.PurgeWorkspaceRuntimeDetails},
		{"run details", q.PurgeWorkspaceRunDetails},
		{"schedules", q.PurgeWorkspaceSchedules},
		{"messaging deduplication", q.PurgeWorkspaceIMDedup},
		{"messaging", q.PurgeWorkspaceMessaging},
	} {
		for {
			n, err := purge.run(ctx, wsID)
			if err != nil {
				return fmt.Errorf("purge workspace %s: %w", purge.name, err)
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
