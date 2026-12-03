package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
	"github.com/jackc/pgx/v5"
)

// Kick schedules a drain without waiting for file I/O.
func (s *AttachmentService) Kick() {
	select {
	case s.kick <- struct{}{}:
	default:
	}
}

// StartWorker runs maintenance until ctx is cancelled. The returned channel closes when it exits.
func (s *AttachmentService) StartWorker(ctx context.Context) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(time.Hour)
		defer ticker.Stop()
		maintain := func() {
			if err := s.SweepOrphans(ctx); err != nil && ctx.Err() == nil {
				s.logger.Error("sweep orphan attachments", "error", err)
			}
		}
		drain := func() {
			if err := s.Drain(ctx); err != nil && ctx.Err() == nil {
				s.logger.Error("drain attachment file deletions", "error", err)
			}
		}
		maintain()
		drain()
		for ctx.Err() == nil {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				maintain()
				drain()
			case <-s.kick:
				drain()
			}
		}
	}()
	return done
}

// SweepOrphans deletes and queues expired unbound uploads in separate batches.
func (s *AttachmentService) SweepOrphans(ctx context.Context) error {
	now := s.now()
	cutoff := now.Add(-24 * time.Hour)
	workspaces, err := s.queries.ListOrphanAttachmentWorkspaces(ctx, cutoff)
	if err != nil {
		return fmt.Errorf("list workspaces with expired attachments: %w", err)
	}
	for _, wsID := range workspaces {
		for {
			var count int
			err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
				q := s.queries.WithTx(tx)
				ids, err := q.LockOrphanAttachments(ctx, db.LockOrphanAttachmentsParams{WorkspaceID: wsID, Cutoff: cutoff, BatchSize: attachmentBatchSize})
				if err != nil {
					return err
				}
				count = len(ids)
				return q.DeleteAttachmentsAndQueueFiles(ctx, db.DeleteAttachmentsAndQueueFilesParams{WorkspaceID: wsID, Ids: ids, CreatedAt: now})
			})
			if err != nil {
				return fmt.Errorf("queue orphan attachment files: %w", err)
			}
			if count < attachmentBatchSize {
				break
			}
		}
	}
	return nil
}

// Drain deletes queued files after commit. A failed removal remains queued for a later run.
func (s *AttachmentService) Drain(ctx context.Context) error {
	workspaces, err := s.queries.ListAttachmentDeletionWorkspaces(ctx)
	if err != nil {
		return fmt.Errorf("list workspaces with attachment file deletions: %w", err)
	}
	for _, wsID := range workspaces {
		params := db.ListAttachmentFileDeletionsParams{WorkspaceID: wsID, BatchSize: attachmentBatchSize}
		for {
			rows, err := s.queries.ListAttachmentFileDeletions(ctx, params)
			if err != nil {
				return fmt.Errorf("list attachment file deletions: %w", err)
			}
			for _, row := range rows {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				// Each removed attachment queues its own deletion. A remaining reference
				// preserves the bytes and will enqueue another deletion when removed.
				if !row.FileInUse {
					err := s.store.Delete(ctx, row.StorageKey)
					if err != nil && !errors.Is(err, os.ErrNotExist) {
						s.logger.Warn("delete attachment file", "id", row.ID, "workspace_id", wsID, "error", err)
						continue
					}
				}
				if err := s.queries.CompleteAttachmentFileDeletion(ctx, db.CompleteAttachmentFileDeletionParams{
					WorkspaceID: wsID, ID: row.ID,
				}); err != nil {
					return fmt.Errorf("complete attachment file deletion: %w", err)
				}
			}
			if len(rows) < attachmentBatchSize {
				break
			}
			params.AfterID = pgconv.UUID(rows[len(rows)-1].ID)
		}
	}
	return nil
}
