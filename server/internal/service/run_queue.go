package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

// EnqueueIssueRunTx requires the caller to hold the issue lock (or to have just inserted it).
func EnqueueIssueRunTx(ctx context.Context, q *db.Queries, wsID, issueID, agentID uuid.UUID, triggerKind string, triggeredBy Actor, now time.Time) (db.Run, error) {
	agent, err := q.LockAgentForRun(ctx, db.LockAgentForRunParams{WorkspaceID: wsID, ID: agentID})
	if err != nil {
		return db.Run{}, agentWriteError("lock agent for enqueue", err)
	}
	if agent.ArchivedAt.Valid {
		return db.Run{}, ErrAgentAlreadyArchived
	}
	return enqueueRun(ctx, q, db.EnqueueRunParams{
		WorkspaceID: wsID, IssueID: pgconv.UUID(issueID), AgentID: agentID, RuntimeID: agent.RuntimeID,
		TriggerKind: triggerKind, TriggeredByType: triggeredBy.Type, TriggeredByID: triggeredBy.ID,
		Attempt: 1, CreatedAt: now, RunMode: "rpc", TriggerContext: []byte("{}"),
	})
}

type appTriggerMemberKey struct{}

// Some execution principals borrow a member identity to access a private resource.
// Personal app consent follows the actor who initiated the work.
func withAppActor(ctx context.Context, actor Actor) context.Context {
	member := uuid.Nil
	if actor.Type == ActorMember {
		member = actor.ID
	}
	return context.WithValue(ctx, appTriggerMemberKey{}, member)
}

// heldStartReleaseKey marks a run that a dependency release starts on a member's earlier behalf.
type heldStartReleaseKey struct{}

// explicitRunOriginKey marks that the caller already resolved OriginUserID (including NULL when derived from a run without one).
type explicitRunOriginKey struct{}

func withExplicitRunOrigin(ctx context.Context, origin pgtype.UUID) context.Context {
	return context.WithValue(ctx, explicitRunOriginKey{}, origin)
}

func runRowOriginUserID(row db.Run) pgtype.UUID {
	if row.OriginUserID.Valid && row.OriginUserID.Bytes != uuid.Nil {
		return row.OriginUserID
	}
	if !row.ParentRunID.Valid && !row.RetryOfRunID.Valid && !row.RoutedFromRunID.Valid &&
		row.TriggeredByType == ActorMember && row.TriggeredByID != uuid.Nil {
		return pgconv.UUID(row.TriggeredByID)
	}
	return pgtype.UUID{}
}

func enqueueRun(ctx context.Context, q *db.Queries, params db.EnqueueRunParams) (db.Run, error) {
	if !params.ParentRunID.Valid {
		if source, ok := RunPrincipalFrom(ctx); ok && source.RunID != uuid.Nil {
			params.ParentRunID = pgconv.UUID(source.RunID)
		}
	}
	if !params.OriginUserID.Valid {
		if explicit, ok := ctx.Value(explicitRunOriginKey{}).(pgtype.UUID); ok {
			params.OriginUserID = explicit
		} else {
			switch source, fromRun := RunPrincipalFrom(ctx); {
			case fromRun:
				params.OriginUserID = pgconv.NonNilUUID(source.ChainOriginUserID())
			case params.TriggeredByType == ActorMember && params.TriggeredByID != uuid.Nil:
				params.OriginUserID = pgconv.UUID(params.TriggeredByID)
			case params.ParentRunID.Valid:
				parent, err := q.GetRunInternal(ctx, db.GetRunInternalParams{WorkspaceID: params.WorkspaceID, ID: params.ParentRunID.Bytes})
				if err != nil && !errors.Is(err, pgx.ErrNoRows) {
					return db.Run{}, fmt.Errorf("read parent run origin: %w", err)
				}
				if err == nil {
					params.OriginUserID = runRowOriginUserID(parent)
				}
			case params.RetryOfRunID.Valid:
				prior, err := q.GetRunInternal(ctx, db.GetRunInternalParams{WorkspaceID: params.WorkspaceID, ID: params.RetryOfRunID.Bytes})
				if err != nil && !errors.Is(err, pgx.ErrNoRows) {
					return db.Run{}, fmt.Errorf("read retried run origin: %w", err)
				}
				if err == nil {
					params.OriginUserID = runRowOriginUserID(prior)
				}
			}
		}
	}
	startedByMember := params.TriggeredByType == ActorMember && params.IssueID.Valid &&
		memberStartedRunKinds[params.TriggerKind] && ctx.Value(heldStartReleaseKey{}) == nil
	member := params.TriggeredByID
	if member, ok := ctx.Value(appTriggerMemberKey{}).(uuid.UUID); ok {
		params.AppUserID = pgconv.UUIDPtr(nil)
		if member != uuid.Nil {
			params.AppUserID = pgconv.UUID(member)
		}
	} else if params.TriggeredByType == ActorMember {
		params.AppUserID = pgconv.UUID(params.TriggeredByID)
	}
	// A run may lead to a run of an agent shared with named members only when the
	// member who started the chain may use that agent. The new run stays triggered
	// by the agent: acting in a member's name depends on the direct trigger only.
	if source, ok := RunPrincipalFrom(ctx); ok && params.TriggeredByType == ActorAgent && params.TriggeredByID == source.AgentID {
		target, err := q.GetAgent(ctx, db.GetAgentParams{WorkspaceID: params.WorkspaceID, ID: params.AgentID})
		if err != nil {
			return db.Run{}, fmt.Errorf("read delegated run target: %w", err)
		}
		if target.Visibility == AgentVisibilityMembers {
			if err := requireAgentAccess(ctx, q, target, source.ActiveOriginUserID(), ErrRunForbidden); err != nil {
				return db.Run{}, err
			}
		}
	}
	row, err := q.EnqueueRun(ctx, params)
	if err != nil {
		return db.Run{}, fmt.Errorf("enqueue run: %w", err)
	}
	if startedByMember {
		if err := archiveHandledIssueInboxTx(ctx, q, params.WorkspaceID, params.IssueID.Bytes, &member, handledByStartingAgent, false, params.CreatedAt); err != nil {
			return db.Run{}, err
		}
	}
	return row, nil
}

func (s *RunService) publishQueued(actor Actor, row db.Run, audiences ...*uuid.UUID) {
	if s == nil || row.ID == uuid.Nil {
		return
	}
	s.publishRun(actor, row, audiences...)
	if s.OnRunQueued != nil && row.RuntimeID.Valid {
		s.OnRunQueued(row.WorkspaceID, row.RuntimeID.Bytes)
	}
}

type archivedRun struct {
	run      db.Run
	audience *uuid.UUID
	inputs   []db.RunInput
}

func (s *RunService) OnAgentArchived(ctx context.Context, tx pgx.Tx, agent db.Agent) ([]db.Run, error) {
	changes, err := s.archiveAgentRuns(ctx, tx, agent)
	if err != nil {
		return nil, err
	}
	rows := make([]db.Run, 0, len(changes))
	for _, change := range changes {
		rows = append(rows, change.run)
	}
	return rows, nil
}

func (s *RunService) archiveAgentRuns(ctx context.Context, tx pgx.Tx, agent db.Agent) ([]archivedRun, error) {
	q := s.queries.WithTx(tx)
	rows, err := q.LockUnfinishedAgentRuns(ctx, db.LockUnfinishedAgentRunsParams{WorkspaceID: agent.WorkspaceID, AgentID: agent.ID})
	if err != nil {
		return nil, fmt.Errorf("lock unfinished agent runs: %w", err)
	}
	var pending []uuid.UUID
	for _, row := range rows {
		inputs, err := q.ListRunInputs(ctx, db.ListRunInputsParams{WorkspaceID: row.WorkspaceID, RunID: row.ID})
		if err != nil {
			return nil, err
		}
		for _, input := range inputs {
			if input.Status == "pending" {
				pending = append(pending, input.ID)
			}
		}
	}
	if len(pending) > 0 {
		if _, err := q.LockRunInputs(ctx, db.LockRunInputsParams{WorkspaceID: agent.WorkspaceID, Ids: pending}); err != nil {
			return nil, err
		}
	}
	now := s.now()
	out := make([]archivedRun, 0, len(rows))
	for _, row := range rows {
		audience, err := runAudience(ctx, q, row)
		if err != nil {
			return nil, err
		}
		saved, err := cancelRunTx(ctx, q, row, now)
		if err != nil {
			return nil, err
		}
		inputs, err := terminalizeRunInputs(ctx, q, saved, "failed", "agent_archived", now)
		if err != nil {
			return nil, err
		}
		out = append(out, archivedRun{run: saved, audience: audience, inputs: inputs})
	}
	return out, nil
}

var errIssueHasActiveRun = fmt.Errorf("issue has an active run")

func (s *RunService) OnIssueDeleted(ctx context.Context, tx pgx.Tx, wsID, issueID uuid.UUID) ([]db.Run, error) {
	return s.onIssueDeleted(ctx, tx, wsID, issueID, false)
}

func (s *RunService) onIssueDeleted(ctx context.Context, tx pgx.Tx, wsID, issueID uuid.UUID, rejectActive bool) ([]db.Run, error) {
	q := s.queries.WithTx(tx)
	rows, err := q.LockUnfinishedIssueRuns(ctx, db.LockUnfinishedIssueRunsParams{WorkspaceID: wsID, IssueID: pgconv.UUID(issueID)})
	if err != nil {
		return nil, fmt.Errorf("lock unfinished runs: %w", err)
	}
	if rejectActive {
		for _, r := range rows {
			if activeRun(r.Status) {
				return nil, errIssueHasActiveRun
			}
		}
	}
	cancelled, err := s.cancelLockedRuns(ctx, q, rows, nil)
	if err != nil {
		return nil, err
	}
	if err := q.DeleteIssueRunDiffs(ctx, db.DeleteIssueRunDiffsParams{WorkspaceID: wsID, IssueID: pgconv.UUID(issueID)}); err != nil {
		return nil, fmt.Errorf("clean up issue run diffs: %w", err)
	}
	return cancelled, nil
}

func (s *RunService) cancelLockedRuns(ctx context.Context, q *db.Queries, rows []db.Run, err error) ([]db.Run, error) {
	if err != nil {
		return nil, fmt.Errorf("lock unfinished runs: %w", err)
	}
	now := s.now()
	for i, row := range rows {
		rows[i], err = cancelRunTx(ctx, q, row, now)
		if err != nil {
			return nil, err
		}
	}
	return rows, nil
}
