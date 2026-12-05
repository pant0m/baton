package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	db "baton/server/pkg/db/generated"
)

// ErrRunStillActive rejects a transcript purge while the run can still write
// events.
var ErrRunStillActive = errors.New("run has not finished")

type RunTranscriptPurge struct {
	TranscriptPurgedAt time.Time `json:"transcript_purged_at"`
	TranscriptPurgedBy uuid.UUID `json:"transcript_purged_by"`
	EventsDeleted      int64     `json:"events_deleted"`
}

// PurgeTranscript deletes the event log of a finished run, for output that
// ingest redaction did not recognize as a secret. The run keeps its status,
// failure kind, timing, context receipt, verification results and usage. Its
// failure message stays only when it is the reason readers already see.
//
// userID must be a workspace owner or admin; the caller checks the role. They
// may purge any issue run, and a chat run only of a chat they can read.
// Purging again keeps the first purge's time and author.
func (s *RunService) PurgeTranscript(ctx context.Context, wsID, userID, runID uuid.UUID) (RunTranscriptPurge, error) {
	scope, err := s.getRunScope(ctx, wsID, runID)
	if err != nil {
		return RunTranscriptPurge{}, err
	}
	var row db.Run
	var deleted int64
	var changed bool
	var audience *uuid.UUID
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		var err error
		if scope.ChatID.Valid {
			row, err = q.LockChatRun(ctx, db.LockChatRunParams{WorkspaceID: wsID, ChatID: scope.ChatID, ID: runID, OwnerUserID: userID})
		} else {
			row, err = q.LockIssueRun(ctx, db.LockIssueRunParams{WorkspaceID: wsID, ID: runID})
		}
		if err != nil {
			return runLookupError(err)
		}
		// Only an active run accepts events, and a finished run never becomes
		// active again, so nothing is written after this delete.
		if !terminalRun(row.Status) {
			return ErrRunStillActive
		}
		deleted, err = q.DeleteRunEvents(ctx, db.DeleteRunEventsParams{WorkspaceID: wsID, RunID: runID})
		if err != nil {
			return fmt.Errorf("delete run events: %w", err)
		}
		if row.TranscriptPurgedAt.Valid && deleted == 0 {
			return nil
		}
		failure := row.FailureMessage
		if PublicRunFailureMessage(row.Status, row.FailureKind, failure) != failure {
			failure = ""
		}
		row, err = q.MarkRunTranscriptPurged(ctx, db.MarkRunTranscriptPurgedParams{
			PurgedAt: s.now(), PurgedBy: userID, FailureMessage: failure, WorkspaceID: wsID, ID: runID,
		})
		if err != nil {
			return fmt.Errorf("mark run transcript purged: %w", err)
		}
		changed = true
		audience, err = runAudience(ctx, q, row)
		return err
	})
	if err != nil {
		return RunTranscriptPurge{}, err
	}
	if changed {
		s.publishRun(Actor{Type: ActorMember, ID: userID}, row, audience)
	}
	return RunTranscriptPurge{
		TranscriptPurgedAt: row.TranscriptPurgedAt.Time, TranscriptPurgedBy: row.TranscriptPurgedBy.Bytes, EventsDeleted: deleted,
	}, nil
}
