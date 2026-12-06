package service

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

type runtimeReplacement struct {
	workspaceID uuid.UUID
	runtimeID   uuid.UUID
}

type RunSweeper struct {
	runs         *RunService
	runtimes     *RuntimeService
	logger       *slog.Logger
	interval     time.Duration
	timeout      time.Duration
	nextDocPrune time.Time

	mu      sync.Mutex
	pending map[runtimeReplacement]int64
	wake    chan struct{}
}

func NewRunSweeper(runs *RunService, runtimes *RuntimeService, logger *slog.Logger, interval, timeout time.Duration) *RunSweeper {
	if interval <= 0 {
		interval = 30 * time.Second
	}
	if timeout <= 0 {
		timeout = runLease
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &RunSweeper{
		runs: runs, runtimes: runtimes, logger: logger, interval: interval, timeout: timeout,
		pending: make(map[runtimeReplacement]int64), wake: make(chan struct{}, 1),
	}
}

func (s *RunSweeper) OnGenerationReplaced(wsID, runtimeID uuid.UUID, generation int64) {
	key := runtimeReplacement{workspaceID: wsID, runtimeID: runtimeID}
	s.mu.Lock()
	s.pending[key] = max(s.pending[key], generation)
	s.mu.Unlock()
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *RunSweeper) Start(ctx context.Context) <-chan struct{} {
	done := make(chan struct{})
	ticker := time.NewTicker(s.interval)
	started := s.runs.now()
	go func() {
		defer close(done)
		defer ticker.Stop()
		lastSweep := make(map[uuid.UUID]time.Time)
		s.recoverPendingCompletions(ctx)
		for ctx.Err() == nil {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.sweep(ctx, started, lastSweep)
			case <-s.wake:
				s.recoverReplacements(ctx)
			}
		}
	}()
	return done
}

func (s *RunSweeper) recoverReplacements(ctx context.Context) {
	s.mu.Lock()
	pending := s.pending
	s.pending = make(map[runtimeReplacement]int64)
	s.mu.Unlock()
	for key, generation := range pending {
		rows, err := s.runs.queries.ListSupersededRunCandidates(ctx, db.ListSupersededRunCandidatesParams{
			WorkspaceID: key.workspaceID, RuntimeID: pgconv.UUID(key.runtimeID), Generation: generation,
		})
		if err != nil {
			s.logError(ctx, "scan superseded runs", err)
			continue
		}
		for _, row := range rows {
			s.recover(ctx, key.workspaceID, row.ID, row.Generation)
		}
	}
}

func (s *RunSweeper) recoverPendingCompletions(ctx context.Context) {
	workspaces, err := s.runs.queries.ListSweepWorkspaceIDs(ctx)
	if err != nil {
		s.logError(ctx, "list workspaces for pending completion recovery", err)
		return
	}
	for _, wsID := range workspaces {
		if ctx.Err() != nil {
			return
		}
		s.runs.checkPendingCompletions(ctx, wsID)
	}
}

func (s *RunSweeper) sweep(ctx context.Context, started time.Time, lastSweep map[uuid.UUID]time.Time) {
	now := s.runs.now()
	workspaces, err := s.runs.queries.ListSweepWorkspaceIDs(ctx)
	if err != nil {
		s.logError(ctx, "list workspaces for run sweep", err)
		return
	}
	pruneDocs := !now.Before(s.nextDocPrune)
	if pruneDocs {
		s.nextDocPrune = now.Add(time.Hour)
	}
	for _, wsID := range workspaces {
		if pruneDocs {
			if err := s.runs.queries.PruneDocIntermediateRevisions(ctx, db.PruneDocIntermediateRevisionsParams{WorkspaceID: wsID, Cutoff: now.Add(-24 * time.Hour)}); err != nil {
				s.logError(ctx, "prune intermediate document revisions", err)
			}
		}
		s.runs.checkPendingCompletions(ctx, wsID)
		s.runs.checkHeldIssues(ctx, wsID, Actor{}, nil)
		parents, err := s.runs.queries.ListSynthesisParents(ctx, db.ListSynthesisParentsParams{WorkspaceID: wsID})
		if err != nil {
			s.logError(ctx, "list synthesis parents", err)
			continue
		}
		for _, id := range parents {
			s.runs.reconcileParent(ctx, wsID, id, Actor{})
		}
		start, found := lastSweep[wsID]
		if !found {
			start = started
		}
		if now.After(start) && s.publishOffline(ctx, wsID, start, now) {
			lastSweep[wsID] = now
		}
		rows, err := s.runs.queries.ListOrphanRunCandidates(ctx, db.ListOrphanRunCandidatesParams{
			WorkspaceID: wsID, HeartbeatCutoff: pgconv.Timestamptz(now.Add(-s.timeout)),
		})
		if err != nil {
			s.logError(ctx, "scan orphan runs", err)
			continue
		}
		for _, row := range rows {
			s.recover(ctx, wsID, row.ID, row.Generation)
		}
		grace := min(s.timeout, runtimeOnlineWindow)
		stranded, err := s.runs.queries.ListStrandedFailoverRunCandidates(ctx, db.ListStrandedFailoverRunCandidatesParams{
			WorkspaceID:     wsID,
			HeartbeatCutoff: now.Add(-runtimeOnlineWindow),
			CreatedCutoff:   now.Add(-grace),
		})
		if err != nil {
			s.logError(ctx, "scan stranded failover runs", err)
			continue
		}
		for _, runID := range stranded {
			s.recoverStrandedFailover(ctx, wsID, runID, grace)
		}
	}
	wakeableIssues, err := s.runs.queries.ListIssuesWithWakeablePeerAsks(ctx, now)
	if err != nil {
		s.logError(ctx, "list issues with wakeable peer asks", err)
		return
	}
	for _, item := range wakeableIssues {
		if ctx.Err() != nil {
			return
		}
		if wErr := s.runs.WakePeerAskers(ctx, item.WorkspaceID, item.IssueID); wErr != nil {
			s.logError(ctx, "wake peer askers", wErr)
		}
	}
}

func (s *RunSweeper) publishOffline(ctx context.Context, wsID uuid.UUID, start, end time.Time) bool {
	// Adjacent half-open windows announce each expired heartbeat once.
	rows, err := s.runtimes.queries.ListRuntimeHeartbeatExpirations(ctx, db.ListRuntimeHeartbeatExpirationsParams{
		WorkspaceID: wsID, WindowStart: start.Add(-runtimeOnlineWindow), WindowEnd: end.Add(-runtimeOnlineWindow),
	})
	if err != nil {
		s.logError(ctx, "scan offline runtimes", err)
		return false
	}
	for _, row := range rows {
		s.runtimes.publish(wsID, Actor{Type: ActorMember, ID: row.OwnerUserID}, EventRuntimeChanged, row.ID)
	}
	return true
}

func (s *RunSweeper) recover(ctx context.Context, wsID, runID uuid.UUID, generation int64) {
	if ctx.Err() != nil {
		return
	}
	_, err := s.runs.RecoverOrphanRun(ctx, wsID, runID, generation, s.timeout)
	if err != nil && !errors.Is(err, ErrRunNotFound) {
		s.logError(ctx, "recover orphan run", err)
	}
}

func (s *RunSweeper) recoverStrandedFailover(ctx context.Context, wsID, runID uuid.UUID, grace time.Duration) {
	if ctx.Err() != nil {
		return
	}
	_, err := s.runs.RecoverStrandedFailoverRun(ctx, wsID, runID, grace)
	if err != nil && !errors.Is(err, ErrRunNotFound) {
		s.logError(ctx, "recover stranded failover run", err)
	}
}

func (s *RunSweeper) logError(ctx context.Context, message string, err error) {
	if ctx.Err() == nil {
		s.logger.Error(message, "error", err)
	}
}
