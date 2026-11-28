package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

type HandoffInput struct {
	Creating, StatusChanged, HasProject, SetsAssignee, ChangesProject bool
}

func ShouldHandoff(in HandoffInput, handler StepHandler, handlerActive bool) bool {
	return in.HasProject && !in.SetsAssignee && (in.Creating || in.StatusChanged && !in.ChangesProject) &&
		ValidAssigneeActorType(handler.Type) && handler.ID != nil && handlerActive
}

var ErrWorkflowStepMoved = errors.New("issue left the run's workflow step")

type issueRunTrigger struct {
	handoff *Actor
	enqueue *db.EnqueueRunParams
}

func (t issueRunTrigger) persist(ctx context.Context, q *db.Queries, issue *db.Issue) (db.Run, error) {
	if t.enqueue == nil {
		return db.Run{}, nil
	}
	if issue.DependencyStartHeld {
		return db.Run{}, nil
	}
	counts, err := q.IssueDependencyCounts(ctx, db.IssueDependencyCountsParams{WorkspaceID: issue.WorkspaceID, IssueIds: []uuid.UUID{issue.ID}})
	if err != nil {
		return db.Run{}, fmt.Errorf("check dependencies before issue start: %w", err)
	}
	if len(counts) > 0 {
		if err := q.SetIssueDependencyStartHeld(ctx, db.SetIssueDependencyStartHeldParams{WorkspaceID: issue.WorkspaceID, ID: issue.ID, Held: true}); err != nil {
			return db.Run{}, fmt.Errorf("hold issue start: %w", err)
		}
		issue.DependencyStartHeld = true
		return db.Run{}, nil
	}
	p := *t.enqueue
	p.IssueID, p.CreatedAt = pgconv.UUID(issue.ID), issue.UpdatedAt
	return enqueueRun(ctx, q, p)
}

func resolveIssueRunTrigger(ctx context.Context, q *db.Queries, actor Actor, before *db.Issue, row *db.Issue, step Step, explicit, checkOwner bool, now func() time.Time) (issueRunTrigger, error) {
	var out issueRunTrigger
	ws := row.WorkspaceID
	creating := before == nil
	movedProject := !creating && before.ProjectID != row.ProjectID
	entered := creating || before.StatusKey != row.StatusKey
	mayTrigger := !movedProject && row.StatusKey != "backlog" &&
		(creating || before.StatusKey != "backlog" || (step.Category != "done" && step.Category != "closed"))
	var candidate *Actor
	fromStep := false
	if mayTrigger && ShouldHandoff(HandoffInput{Creating: creating, StatusChanged: entered, HasProject: row.ProjectID.Valid, SetsAssignee: explicit, ChangesProject: movedProject}, step.Handler, true) {
		candidate = &Actor{Type: step.Handler.Type, ID: *step.Handler.ID}
		fromStep = true
	} else if explicit && row.AssigneeID.Valid && (creating || row.AssigneeType != before.AssigneeType || row.AssigneeID != before.AssigneeID) {
		candidate = &Actor{Type: row.AssigneeType.String, ID: row.AssigneeID.Bytes}
	} else if mayTrigger && entered && !creating && before.StatusKey == "backlog" && row.AssigneeID.Valid {
		candidate = &Actor{Type: row.AssigneeType.String, ID: row.AssigneeID.Bytes}
	}
	var squadIDs, agentIDs []uuid.UUID
	if candidate != nil {
		switch candidate.Type {
		case ActorSquad:
			squadIDs = append(squadIDs, candidate.ID)
		case ActorAgent:
			agentIDs = append(agentIDs, candidate.ID)
		}
	}
	principal, isRun := RunPrincipalFrom(ctx)
	checking := checkOwner && isRun
	if checking && before.AssigneeType.String == ActorSquad {
		squadIDs = append(squadIDs, before.AssigneeID.Bytes)
	}
	squads, err := q.LockActiveSquadsForUse(ctx, db.LockActiveSquadsForUseParams{WorkspaceID: ws, Ids: squadIDs})
	if err != nil {
		return out, fmt.Errorf("lock issue handoff squads: %w", err)
	}
	leaderFor := make(map[uuid.UUID]uuid.UUID, len(squads))
	for _, squad := range squads {
		leaderFor[squad.ID] = squad.LeaderAgentID
		agentIDs = append(agentIDs, squad.LeaderAgentID)
	}
	if checking {
		agentIDs = append(agentIDs, principal.AgentID)
	}
	agents, err := lockCollaborationAgents(ctx, q, ws, agentIDs, false)
	if err != nil {
		return out, err
	}
	if checking {
		source, err := q.LockRun(ctx, db.LockRunParams{WorkspaceID: ws, ID: principal.RunID})
		if err != nil {
			return out, runLookupError(err)
		}
		if err := fenceLockedRunWrite(ctx, q, source, now); err != nil {
			return out, err
		}
		if source.ChatID.Valid || source.IsGuest || source.IssueID.Bytes != before.ID {
			return out, ErrRunForbidden
		}
		if source.WorkflowStep != "" && before.StatusKey != source.WorkflowStep {
			return out, ErrWorkflowStepMoved
		}
		owner := agents[source.AgentID].ID != uuid.Nil && before.AssigneeType.String == ActorAgent && before.AssigneeID.Bytes == source.AgentID
		if before.AssigneeType.String == ActorSquad && source.SquadID == before.AssigneeID && agents[source.AgentID].ID != uuid.Nil && agents[leaderFor[source.SquadID.Bytes]].ID != uuid.Nil {
			members, err := q.ListSquadMembers(ctx, db.ListSquadMembersParams{WorkspaceID: ws, SquadIds: []uuid.UUID{source.SquadID.Bytes}})
			if err != nil {
				return out, err
			}
			owner = squadHasAgent(db.Squad{ID: source.SquadID.Bytes, LeaderAgentID: leaderFor[source.SquadID.Bytes]}, members, source.AgentID)
		}
		if !owner {
			return out, ErrRunForbidden
		}
	}
	if candidate == nil {
		return out, nil
	}
	recipient := candidate.ID
	var squadID pgtype.UUID
	valid := false
	switch candidate.Type {
	case ActorMember:
		valid, err = isIssueMember(ctx, q, ws, candidate.ID)
		if err != nil {
			return out, err
		}
		recipient = uuid.Nil
	case ActorSquad:
		squadID = pgconv.UUID(candidate.ID)
		recipient = leaderFor[candidate.ID]
		valid = agents[recipient].ID != uuid.Nil
	case ActorAgent:
		valid = agents[recipient].ID != uuid.Nil
	}
	if !valid {
		if explicit {
			return out, ErrValidation{Field: "assignee", Message: "assignee must be active in this workspace"}
		}
		return out, nil
	}
	if fromStep {
		setIssueAssignee(row, candidate)
		out.handoff = candidate
	}
	if !mayTrigger || recipient == uuid.Nil || (actor.Type == ActorAgent && actor.ID == recipient) || (actor.Type == ActorAgent && !fromStep) {
		return out, nil
	}
	p := &db.EnqueueRunParams{WorkspaceID: ws, AgentID: recipient, RuntimeID: agents[recipient].RuntimeID, SquadID: squadID,
		TriggerKind: "assign", TriggeredByType: actor.Type, TriggeredByID: actor.ID, RunMode: "rpc", Attempt: 1, TriggerContext: []byte("{}")}
	if fromStep {
		p.TriggerKind = "workflow"
		if err := setIssueWorkflowRunContext(ctx, q, *row, step, p); err != nil {
			return out, err
		}
	}
	out.enqueue = p
	return out, nil
}

func setIssueWorkflowRunContext(ctx context.Context, q *db.Queries, issue db.Issue, step Step, p *db.EnqueueRunParams) error {
	wf, err := q.GetProject(ctx, db.GetProjectParams{WorkspaceID: issue.WorkspaceID, ID: issue.ProjectID.Bytes})
	if err != nil {
		return err
	}
	workflowID := uuid.UUID(wf.WorkflowID.Bytes)
	if !wf.WorkflowID.Valid {
		workflowID, err = defaultWorkflowID(ctx, q, issue.WorkspaceID)
		if err != nil {
			return err
		}
	}
	next := step.NextStatusKey
	if next == nil {
		next = step.EffectiveNextStatusKey
	}
	p.WorkflowStep = step.StatusKey
	p.TriggerContext, err = json.Marshal(workflowRunContext{WorkflowID: workflowID, StatusKey: step.StatusKey, Instructions: step.Instructions, NextStatusKey: next, BackStatusKey: step.BackStatusKey})
	return err
}

func lockCollaborationAgents(ctx context.Context, q *db.Queries, ws uuid.UUID, ids []uuid.UUID, exclusive bool) (map[uuid.UUID]db.Agent, error) {
	slices.SortFunc(ids, func(a, b uuid.UUID) int { return slices.Compare(a[:], b[:]) })
	out := make(map[uuid.UUID]db.Agent, len(ids))
	for _, id := range slices.Compact(ids) {
		var agent db.Agent
		var err error
		if exclusive {
			agent, err = q.LockAgentForWrite(ctx, db.LockAgentForWriteParams{WorkspaceID: ws, ID: id})
		} else {
			agent, err = q.LockAgentForRun(ctx, db.LockAgentForRunParams{WorkspaceID: ws, ID: id})
		}
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("lock collaboration agent: %w", err)
		}
		if !agent.ArchivedAt.Valid {
			out[id] = agent
		}
	}
	return out, nil
}

func isIssueMember(ctx context.Context, q *db.Queries, wsID, id uuid.UUID) (bool, error) {
	_, err := q.GetMember(ctx, db.GetMemberParams{WorkspaceID: wsID, UserID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("check issue member: %w", err)
	}
	return true, nil
}

func setIssueAssignee(row *db.Issue, assignee *Actor) {
	if assignee == nil {
		row.AssigneeType, row.AssigneeID = pgtype.Text{}, pgtype.UUID{}
		return
	}
	row.AssigneeType, row.AssigneeID = pgconv.Text(assignee.Type), pgconv.UUID(assignee.ID)
}
