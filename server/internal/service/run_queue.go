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
		WorkspaceID: wsID, IssueID: issueUUID(issueID), AgentID: agentID, RuntimeID: agent.RuntimeID,
		TriggerKind: triggerKind, TriggeredByType: triggeredBy.Type, TriggeredByID: triggeredBy.ID,
		Attempt: 1, CreatedAt: now, RunMode: "json", TriggerContext: []byte("{}"),
	})
}

func enqueueRun(ctx context.Context, q *db.Queries, params db.EnqueueRunParams) (db.Run, error) {
	row, err := q.EnqueueRun(ctx, params)
	if err != nil {
		return db.Run{}, fmt.Errorf("enqueue issue run: %w", err)
	}
	return row, nil
}

func enqueueAssignedIssueRun(ctx context.Context, q *db.Queries, actor Actor, before *db.Issue, after db.Issue) (db.Run, error) {
	if actor.Type != "member" || after.StatusKey == "backlog" || after.AssigneeType.String != "agent" || !after.AssigneeID.Valid {
		return db.Run{}, nil
	}
	if before != nil && before.StatusKey != "backlog" && before.AssigneeType == after.AssigneeType && before.AssigneeID == after.AssigneeID {
		return db.Run{}, nil
	}
	run, err := EnqueueIssueRunTx(ctx, q, after.WorkspaceID, after.ID, after.AssigneeID.Bytes, "assign", actor, after.UpdatedAt)
	// Leaving backlog can retain an assignee who was archived while the issue was parked.
	if errors.Is(err, ErrAgentAlreadyArchived) {
		return db.Run{}, nil
	}
	return run, err
}

func (s *RunService) publishQueued(actor Actor, row db.Run) {
	if row.ID == uuid.Nil {
		return
	}
	s.publishRun(actor, row)
	if s.OnRunQueued != nil && row.RuntimeID.Valid {
		s.OnRunQueued(row.WorkspaceID, row.RuntimeID.Bytes)
	}
}

func (s *RunService) OnAgentArchived(ctx context.Context, tx pgx.Tx, agent db.Agent) ([]db.Run, error) {
	q := s.queries.WithTx(tx)
	rows, err := q.LockUnfinishedAgentRuns(ctx, db.LockUnfinishedAgentRunsParams{WorkspaceID: agent.WorkspaceID, AgentID: agent.ID})
	return s.cancelLockedRuns(ctx, q, rows, err)
}

func (s *RunService) OnIssueDeleted(ctx context.Context, tx pgx.Tx, wsID, issueID uuid.UUID) ([]db.Run, error) {
	q := s.queries.WithTx(tx)
	rows, err := q.LockUnfinishedIssueRuns(ctx, db.LockUnfinishedIssueRunsParams{WorkspaceID: wsID, IssueID: issueUUID(issueID)})
	return s.cancelLockedRuns(ctx, q, rows, err)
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
