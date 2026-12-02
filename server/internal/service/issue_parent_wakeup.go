package service

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

func (s *RunService) checkJoinedParentWakeup(ctx context.Context, ws uuid.UUID, actor Actor, issue Issue) {
	s.reconcileParent(ctx, ws, issue.ID, actor)
	if issue.ParentID.Valid {
		s.reconcileParent(ctx, ws, issue.ParentID.Bytes, actor)
	}
}

func loadSynthesis(ctx context.Context, q *db.Queries, run db.Run, now time.Time, provisional bool) ([]db.ListSynthesisChildrenRow, error) {
	children, err := q.ListSynthesisChildren(ctx, db.ListSynthesisChildrenParams{WorkspaceID: run.WorkspaceID, ParentID: run.IssueID.Bytes, OnlineSince: now.Add(-runtimeOnlineWindow)})
	if err != nil {
		return nil, err
	}
	if len(children) == 0 || run.AgentID != children[0].AgentID || run.SquadID != children[0].SquadID {
		return nil, errSynthesisObsolete
	}
	if children[0].Finished && !children[0].Owed {
		return nil, errSynthesisObsolete
	}
	if !children[0].Finished {
		return nil, errSynthesisHeld
	}
	for _, child := range children {
		if child.Hold || (len(child.Outstanding) > 0 && (!provisional || now.Sub(run.CreatedAt) < 2*time.Minute)) {
			return nil, errSynthesisHeld
		}
	}
	return children, nil
}

func (s *RunService) reconcileParent(ctx context.Context, ws, parentID uuid.UUID, actor Actor) {
	if s == nil || parentID == uuid.Nil {
		return
	}
	var queued db.Run
	var ended []db.Run
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if err := lockIssueWorkspace(ctx, q, ws); err != nil {
			return err
		}
		parent, err := q.LockIssueForWrite(ctx, db.LockIssueForWriteParams{WorkspaceID: ws, ID: parentID})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if parent.AssigneeType.String == ActorSquad && parent.AssigneeID.Valid {
			if _, err := q.LockActiveSquadsForUse(ctx, db.LockActiveSquadsForUseParams{WorkspaceID: ws, Ids: []uuid.UUID{parent.AssigneeID.Bytes}}); err != nil {
				return err
			}
		}
		children, err := q.ListSynthesisChildren(ctx, db.ListSynthesisChildrenParams{WorkspaceID: ws, ParentID: parentID, OnlineSince: s.now().Add(-runtimeOnlineWindow)})
		if err != nil {
			return err
		}
		var target db.Agent
		var squad pgtype.UUID
		if len(children) > 0 {
			squad = children[0].SquadID
			agents, err := lockCollaborationAgents(ctx, q, ws, []uuid.UUID{children[0].AgentID}, false)
			if err != nil {
				return err
			}
			target = agents[children[0].AgentID]
		}
		runs, err := q.LockUnfinishedIssueRuns(ctx, db.LockUnfinishedIssueRunsParams{WorkspaceID: ws, IssueID: pgconv.UUID(parentID)})
		if err != nil {
			return err
		}
		present := false
		for _, r := range runs {
			if !isJoinedRun(r.TriggerKind, r.TriggerContext) {
				continue
			}
			if r.Status != "queued" || (target.ID == r.AgentID && squad == r.SquadID && (!children[0].Finished || children[0].Owed)) {
				present = true
				continue
			}
			saved, err := terminateRunTx(ctx, q, r, "cancelled", "", "synthesis responsibility ended", r.SessionID, "", "", "", s.now())
			if err != nil {
				return err
			}
			ended = append(ended, saved)
		}
		if !present && target.ID != uuid.Nil && children[0].Finished && children[0].Owed {
			if actor.ID == uuid.Nil {
				actor = Actor{Type: parent.CreatorType, ID: parent.CreatorID}
			}
			queued, err = enqueueRun(ctx, q, db.EnqueueRunParams{WorkspaceID: ws, IssueID: pgconv.UUID(parentID), AgentID: target.ID, SquadID: squad, RuntimeID: target.RuntimeID, TriggerKind: "children_completed", TriggerContext: []byte(`{"joined_children":[]}`), TriggeredByType: actor.Type, TriggeredByID: actor.ID, RunMode: "rpc", Attempt: 1, CreatedAt: s.now()})
			if err != nil {
				return err
			}
		}
		for _, r := range ended {
			if _, err := terminalizeRunInputs(ctx, q, r, "failed", "synthesis_responsibility_ended", s.now()); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		cmp.Or(s.logger, slog.Default()).WarnContext(ctx, "reconcile parent synthesis", "workspace_id", ws, "parent_id", parentID, "error", err)
		return
	}
	for _, r := range ended {
		s.publishCancelled(actor, r)
	}
	s.publishQueued(actor, queued)
}

func isJoinedRun(kind string, payload []byte) bool {
	if kind == "children_completed" {
		return true
	}
	if kind != "retry" && kind != "failover" {
		return false
	}
	var ctx struct {
		JoinedChildren json.RawMessage `json:"joined_children"`
	}
	return json.Unmarshal(payload, &ctx) == nil && ctx.JoinedChildren != nil
}
