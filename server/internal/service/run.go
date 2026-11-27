package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/protocol"
)

const runLease = 3 * time.Minute

var (
	ErrRunNotFound        = errors.New("run not found")
	ErrRunNotStartable    = errors.New("run is not startable")
	ErrRunNotActive       = errors.New("run is not active")
	ErrRunAlreadyFinished = errors.New("run already finished")
)

type RunService struct {
	eventSource
	pool    *pgxpool.Pool
	queries *db.Queries
	now     func() time.Time

	TokenTTL            time.Duration
	MaxClaimBundleBytes int
	OnRunQueued         func(workspaceID, runtimeID uuid.UUID)
	OnRunCancelled      func(workspaceID, runtimeID, runID uuid.UUID)
}

func NewRunService(pool *pgxpool.Pool, queries *db.Queries, now func() time.Time) *RunService {
	return &RunService{pool: pool, queries: queries, now: now, MaxClaimBundleBytes: protocol.MaxClaimBundleBytes}
}

type RunChanged struct {
	ID        uuid.UUID  `json:"id"`
	IssueID   uuid.UUID  `json:"issue_id"`
	AgentID   uuid.UUID  `json:"agent_id"`
	RuntimeID *uuid.UUID `json:"runtime_id"`
	Status    string     `json:"status"`
}

func (s *RunService) publishRun(actor Actor, row db.Run) {
	s.publish(row.WorkspaceID, actor, EventRunChanged, RunChanged{
		ID: row.ID, IssueID: row.IssueID.Bytes, AgentID: row.AgentID,
		RuntimeID: workflowUUIDPointer(row.RuntimeID), Status: row.Status,
	})
}

func (s *RunService) publishCancelled(actor Actor, row db.Run) {
	s.publishRun(actor, row)
	if s.OnRunCancelled != nil && row.RuntimeID.Valid {
		s.OnRunCancelled(row.WorkspaceID, row.RuntimeID.Bytes, row.ID)
	}
}

func activeRun(status string) bool {
	return status == "claimed" || status == "running"
}

func terminalRun(status string) bool {
	return status == "completed" || status == "failed" || status == "cancelled"
}

func runTimestamp(at time.Time) pgtype.Timestamptz {
	return pgtype.Timestamptz{Time: at, Valid: true}
}

func verifyRunRuntime(row db.Runtime, err error, owner uuid.UUID, generation int64) error {
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return ErrRuntimeForbidden
	case err != nil:
		return fmt.Errorf("read run runtime: %w", err)
	case row.OwnerUserID != owner:
		return ErrRuntimeForbidden
	case row.Generation != generation:
		return ErrStaleGeneration
	default:
		return nil
	}
}

func runLookupError(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrRunNotFound
	}
	return fmt.Errorf("read run: %w", err)
}

func checkRunIdentity(row db.Run, runtimeID uuid.UUID, generation int64) error {
	if row.RuntimeID != issueUUID(runtimeID) {
		return ErrRuntimeForbidden
	}
	if row.Generation != generation {
		return ErrStaleGeneration
	}
	return nil
}

// Daemon mutations hold the runtime generation fence through the run write.
func lockDaemonRun(ctx context.Context, q *db.Queries, wsID, owner, runID, runtimeID uuid.UUID, generation int64) (db.Run, error) {
	runtime, err := q.LockRuntimeForRun(ctx, db.LockRuntimeForRunParams{WorkspaceID: wsID, ID: runtimeID})
	if err := verifyRunRuntime(runtime, err, owner, generation); err != nil {
		return db.Run{}, err
	}
	row, err := q.LockRun(ctx, db.LockRunParams{WorkspaceID: wsID, ID: runID})
	if err != nil {
		return db.Run{}, runLookupError(err)
	}
	return row, checkRunIdentity(row, runtimeID, generation)
}

func (s *RunService) StartRun(ctx context.Context, wsID, ownerUserID, runID uuid.UUID, req protocol.StartRunRequest) (protocol.StartRunResponse, error) {
	var row db.Run
	var changed bool
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		var err error
		row, err = lockDaemonRun(ctx, q, wsID, ownerUserID, runID, req.RuntimeID, req.Generation)
		if err != nil {
			return err
		}
		switch row.Status {
		case "running":
			return nil
		case "claimed":
			row, err = q.StartRun(ctx, db.StartRunParams{WorkspaceID: wsID, ID: runID, StartedAt: runTimestamp(s.now())})
			if err != nil {
				return fmt.Errorf("start run: %w", err)
			}
			changed = true
			return nil
		default:
			return ErrRunNotStartable
		}
	})
	if err != nil {
		return protocol.StartRunResponse{}, err
	}
	if changed {
		s.publishRun(Actor{Type: "member", ID: ownerUserID}, row)
	}
	return protocol.StartRunResponse{RunID: row.ID, Status: row.Status, StartedAt: row.StartedAt.Time}, nil
}

func (s *RunService) HeartbeatRun(ctx context.Context, wsID, ownerUserID, runID uuid.UUID, req protocol.RunHeartbeatRequest) (protocol.RunHeartbeatResponse, error) {
	var out protocol.RunHeartbeatResponse
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		row, err := lockDaemonRun(ctx, q, wsID, ownerUserID, runID, req.RuntimeID, req.Generation)
		if err != nil {
			return err
		}
		out = protocol.RunHeartbeatResponse{RunID: row.ID, Status: row.Status, CancelRequested: row.Status == "cancelled"}
		if out.CancelRequested {
			return nil
		}
		if !activeRun(row.Status) {
			return ErrRunNotActive
		}
		now := s.now()
		if err := q.HeartbeatRun(ctx, db.HeartbeatRunParams{WorkspaceID: wsID, ID: runID, LastHeartbeatAt: runTimestamp(now)}); err != nil {
			return fmt.Errorf("heartbeat run: %w", err)
		}
		out.LeaseUntil = now.Add(runLease)
		return nil
	})
	return out, err
}

func (s *RunService) CancelRun(ctx context.Context, wsID, runID uuid.UUID) (db.Run, error) {
	var row db.Run
	var changed bool
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		var err error
		row, err = q.LockIssueRun(ctx, db.LockIssueRunParams{WorkspaceID: wsID, ID: runID})
		if err != nil {
			return runLookupError(err)
		}
		if row.Status == "cancelled" {
			return nil
		}
		if terminalRun(row.Status) {
			return ErrRunAlreadyFinished
		}
		changed = true
		row, err = cancelRunTx(ctx, q, row, s.now())
		return err
	})
	if err != nil {
		return db.Run{}, err
	}
	if changed {
		actor, _ := ActorFromContext(ctx)
		s.publishCancelled(actor, row)
	}
	return row, nil
}

func cancelRunTx(ctx context.Context, q *db.Queries, row db.Run, now time.Time) (db.Run, error) {
	return terminateRunTx(ctx, q, row, "cancelled", "", "", row.SessionID, now)
}

func terminateRunTx(ctx context.Context, q *db.Queries, row db.Run, status, kind, message, session string, now time.Time) (db.Run, error) {
	saved, err := q.SetRunTerminal(ctx, db.SetRunTerminalParams{
		WorkspaceID: row.WorkspaceID, ID: row.ID, Status: status, FailureKind: kind,
		FailureMessage: message, SessionID: session, FinishedAt: runTimestamp(now),
	})
	if err != nil {
		return db.Run{}, fmt.Errorf("set terminal run state: %w", err)
	}
	return saved, revokeRunTokensTx(ctx, q, row.WorkspaceID, row.ID, now)
}
