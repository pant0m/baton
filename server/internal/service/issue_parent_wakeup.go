package service

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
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

func (s *RunService) reconcileIssueParent(ctx context.Context, ws, issueID uuid.UUID, actor Actor) {
	if s == nil || issueID == uuid.Nil {
		return
	}
	issue, err := s.queries.GetIssue(ctx, db.GetIssueParams{WorkspaceID: ws, ID: issueID})
	if err == nil && issue.ParentID.Valid {
		s.reconcileParent(ctx, ws, issue.ParentID.Bytes, actor)
	}
}

func synthesisHeld(children []db.ListSynthesisChildrenRow, run db.Run, now time.Time) bool {
	for _, child := range children {
		if child.Hold || (child.GraceHold && now.Sub(run.CreatedAt) < 2*time.Minute) {
			return true
		}
	}
	return false
}

func loadSynthesis(ctx context.Context, q *db.Queries, run db.Run, now time.Time) ([]db.ListSynthesisChildrenRow, error) {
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
	if !children[0].Finished || synthesisHeld(children, run, now) {
		return nil, errSynthesisHeld
	}
	return children, nil
}

func (s *RunService) reconcileParent(ctx context.Context, ws, parentID uuid.UUID, actor Actor) {
	if s == nil || parentID == uuid.Nil {
		return
	}
	var queued db.Run
	var wakeRuntime pgtype.UUID
	var ended []db.Run
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if err := lockIssueWorkspaceShare(ctx, q, ws); err != nil {
			return err
		}
		parent, err := q.LockIssueForWrite(ctx, db.LockIssueForWriteParams{WorkspaceID: ws, ID: parentID})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if parent.StartDeferred {
			return nil
		}
		if parent.AssigneeType.String == ActorSquad && parent.AssigneeID.Valid {
			if _, err := q.LockActiveSquadsForUse(ctx, db.LockActiveSquadsForUseParams{WorkspaceID: ws, Ids: []uuid.UUID{parent.AssigneeID.Bytes}}); err != nil {
				return err
			}
		}
		now := s.now()
		children, err := q.ListSynthesisChildren(ctx, db.ListSynthesisChildrenParams{WorkspaceID: ws, ParentID: parentID, OnlineSince: now.Add(-runtimeOnlineWindow)})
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
				if r.Status == "queued" && children[0].Finished && children[0].Owed && !synthesisHeld(children, r, now) {
					wakeRuntime = target.RuntimeID
					if r.RouteIndex > 0 {
						wakeRuntime = r.RuntimeID
					}
				}
				continue
			}
			saved, err := terminateRunTx(ctx, q, r, "cancelled", "", "synthesis responsibility ended", r.SessionID, "", "", "", now)
			if err != nil {
				return err
			}
			ended = append(ended, saved)
		}
		if !present && target.ID != uuid.Nil && children[0].Finished && children[0].Owed {
			if actor.ID == uuid.Nil {
				actor = Actor{Type: parent.CreatorType, ID: parent.CreatorID}
			}
			parentRunID, originUserID, oErr := resolveSynthesisOrigin(ctx, q, ws, parent, children, actor)
			if oErr != nil {
				return oErr
			}
			queued, err = enqueueRun(withExplicitRunOrigin(ctx, originUserID), q, db.EnqueueRunParams{
				WorkspaceID: ws, IssueID: pgconv.UUID(parentID), AgentID: target.ID, SquadID: squad,
				RuntimeID: target.RuntimeID, TriggerKind: "children_completed", TriggerContext: []byte(`{"joined_children":[]}`),
				TriggeredByType: actor.Type, TriggeredByID: actor.ID, ParentRunID: parentRunID, OriginUserID: originUserID,
				RunMode: "rpc", Attempt: 1, CreatedAt: now,
			})
			if err != nil {
				return err
			}
		}
		for _, r := range ended {
			if _, err := terminalizeRunInputs(ctx, q, r, "failed", "synthesis_responsibility_ended", now); err != nil {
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
	if queued.ID != uuid.Nil {
		s.publishQueued(actor, queued)
	} else if s.OnRunQueued != nil && wakeRuntime.Valid {
		s.OnRunQueued(ws, wakeRuntime.Bytes)
	}
}

func resolveSynthesisOrigin(ctx context.Context, q *db.Queries, ws uuid.UUID, parent db.Issue, children []db.ListSynthesisChildrenRow, actor Actor) (pgtype.UUID, pgtype.UUID, error) {
	parentRuns, err := q.ListLatestRunsForIssues(ctx, db.ListLatestRunsForIssuesParams{
		WorkspaceID: ws,
		IssueIds:    []uuid.UUID{parent.ID},
	})
	if err != nil {
		return pgtype.UUID{}, pgtype.UUID{}, fmt.Errorf("read parent runs for synthesis origin: %w", err)
	}
	if len(parentRuns) > 0 {
		return pgconv.UUID(parentRuns[0].ID), runRowOriginUserID(parentRuns[0]), nil
	}
	if source, ok := RunPrincipalFrom(ctx); ok {
		return pgconv.NonNilUUID(source.RunID), pgconv.NonNilUUID(source.ChainOriginUserID()), nil
	}
	childIDs := make([]uuid.UUID, 0, len(children))
	for _, c := range children {
		childIDs = append(childIDs, c.ID)
	}
	if len(childIDs) > 0 {
		childRuns, err := q.ListLatestRunsForIssues(ctx, db.ListLatestRunsForIssuesParams{
			WorkspaceID: ws,
			IssueIds:    childIDs,
		})
		if err != nil {
			return pgtype.UUID{}, pgtype.UUID{}, fmt.Errorf("read child runs for synthesis origin: %w", err)
		}
		if len(childRuns) > 0 {
			latest := childRuns[0]
			for _, r := range childRuns[1:] {
				if r.CreatedAt.After(latest.CreatedAt) || (r.CreatedAt.Equal(latest.CreatedAt) && bytes.Compare(r.ID[:], latest.ID[:]) > 0) {
					latest = r
				}
			}
			return pgconv.UUID(latest.ID), runRowOriginUserID(latest), nil
		}
	}
	if actor.Type == ActorMember && actor.ID != uuid.Nil {
		return pgtype.UUID{}, pgconv.UUID(actor.ID), nil
	}
	if parent.CreatorType == ActorMember && parent.CreatorID != uuid.Nil {
		return pgtype.UUID{}, pgconv.UUID(parent.CreatorID), nil
	}
	return pgtype.UUID{}, pgtype.UUID{}, nil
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
