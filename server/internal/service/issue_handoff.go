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

var ErrWorkflowStepMoved = errors.New("issue left the run's workflow step; re-read the issue with \"baton issue get <issue>\" before changing its status")

func workflowStepMovedError(runStep, currentStatus string) error {
	return wrapSentinelReason(ErrWorkflowStepMoved, fmt.Sprintf("issue left the run's workflow step %q (current status is %q); re-read the issue with \"baton issue get\" before acting", runStep, currentStatus))
}

const (
	runIssueClosed     = "Issue was closed before the run started"
	runIssueReassigned = "Issue was reassigned before the run started"
)

type pendingSquadHandoff struct {
	squadID      uuid.UUID
	fromAgentID  uuid.UUID
	toAgentID    uuid.UUID
	runID        pgtype.UUID
	outcome      string
	linkEnqueued bool
	enqueueIndex int
}

type issueRunTrigger struct {
	handoff   *Actor
	enqueues  []db.EnqueueRunParams
	handoffs  []pendingSquadHandoff
	cancelled []archivedRun
}

func (t issueRunTrigger) persistIssueUpdate(ctx context.Context, q *db.Queries, before db.Issue, issue *db.Issue, category string, deferStart bool) ([]db.Run, error) {
	sameAssignee := before.AssigneeID == issue.AssigneeID && before.AssigneeType == issue.AssigneeType
	deferred := issue.StartDeferred || deferStart && before.StatusKey == "backlog" && sameAssignee && len(t.enqueues) > 0
	if deferred {
		t.enqueues = nil
	}
	if issue.StatusKey == "backlog" || category == "done" || category == "closed" ||
		(issue.AssigneeType.String != ActorAgent && issue.AssigneeType.String != ActorSquad) {
		deferred = false
	}
	if deferred != issue.StartDeferred {
		if err := setIssueStartDeferred(ctx, q, issue, deferred); err != nil {
			return nil, err
		}
	}
	return t.persist(ctx, q, issue)
}

func (t issueRunTrigger) persist(ctx context.Context, q *db.Queries, issue *db.Issue) ([]db.Run, error) {
	for _, h := range t.handoffs {
		if h.linkEnqueued {
			continue
		}
		if _, err := q.InsertSquadHandoff(ctx, db.InsertSquadHandoffParams{
			WorkspaceID: issue.WorkspaceID,
			IssueID:     issue.ID,
			SquadID:     h.squadID,
			FromAgentID: h.fromAgentID,
			ToType:      ActorAgent,
			ToID:        h.toAgentID,
			RunID:       h.runID,
			Outcome:     h.outcome,
			CreatedAt:   issue.UpdatedAt,
		}); err != nil {
			return nil, fmt.Errorf("record squad handoff: %w", err)
		}
	}
	if len(t.enqueues) == 0 {
		return nil, nil
	}
	if issue.DependencyStartHeld || issue.StartDeferred {
		return nil, nil
	}
	counts, err := q.IssueDependencyCounts(ctx, db.IssueDependencyCountsParams{WorkspaceID: issue.WorkspaceID, IssueIds: []uuid.UUID{issue.ID}})
	if err != nil {
		return nil, fmt.Errorf("check dependencies before issue start: %w", err)
	}
	if len(counts) > 0 {
		first := t.enqueues[0]
		initiator := agentRequester(ctx, Actor{Type: first.TriggeredByType, ID: first.TriggeredByID})
		if source, ok := RunPrincipalFrom(ctx); ok {
			initiator = source.ChainOriginUserID()
		}
		if err := q.SetIssueDependencyStartHeld(ctx, db.SetIssueDependencyStartHeldParams{WorkspaceID: issue.WorkspaceID, ID: issue.ID, Held: true, UserID: pgconv.NonNilUUID(initiator)}); err != nil {
			return nil, fmt.Errorf("hold issue start: %w", err)
		}
		issue.DependencyStartHeld = true
		return nil, nil
	}
	runs := make([]db.Run, 0, len(t.enqueues))
	for i, p := range t.enqueues {
		p.IssueID = pgconv.UUID(issue.ID)
		if p.CreatedAt.IsZero() {
			p.CreatedAt = issue.UpdatedAt
		}
		run, err := enqueueRun(ctx, q, p)
		if err != nil {
			return nil, err
		}
		runs = append(runs, run)
		for _, h := range t.handoffs {
			if !h.linkEnqueued || h.enqueueIndex != i {
				continue
			}
			if _, err := q.InsertSquadHandoff(ctx, db.InsertSquadHandoffParams{
				WorkspaceID: issue.WorkspaceID,
				IssueID:     issue.ID,
				SquadID:     h.squadID,
				FromAgentID: h.fromAgentID,
				ToType:      ActorAgent,
				ToID:        h.toAgentID,
				RunID:       pgconv.UUID(run.ID),
				Outcome:     h.outcome,
				CreatedAt:   p.CreatedAt,
			}); err != nil {
				return nil, fmt.Errorf("record squad fanout handoff: %w", err)
			}
		}
	}
	return runs, nil
}

type issueTriggerOptions struct {
	setsAssignee, checkOwner, startDeferred, clearPendingCompletion bool
	pendingCompletionStatusKey                                      *string
}

func resolveIssueRunTrigger(ctx context.Context, q *db.Queries, actor Actor, before *db.Issue, row *db.Issue, step Step, opts issueTriggerOptions, now func() time.Time) (issueRunTrigger, error) {
	var out issueRunTrigger
	explicit, checkOwner := opts.setsAssignee, opts.checkOwner
	ws := row.WorkspaceID
	creating := before == nil
	movedProject := !creating && before.ProjectID != row.ProjectID
	entered := creating || before.StatusKey != row.StatusKey
	changedAssignee := explicit && row.AssigneeID.Valid &&
		(creating || row.AssigneeType != before.AssigneeType || row.AssigneeID != before.AssigneeID)
	category := step.Category
	if category == "" && changedAssignee && row.StatusKey != "backlog" &&
		(row.AssigneeType.String == ActorAgent || row.AssigneeType.String == ActorSquad) {
		var err error
		category, err = q.GetIssueStatusCategory(ctx, db.GetIssueStatusCategoryParams{WorkspaceID: ws, Key: row.StatusKey})
		if err != nil {
			return out, fmt.Errorf("read status for issue assignment: %w", err)
		}
	}
	closed := !creating && entered && category == "closed"
	mayTrigger := !closed && !(explicit && category == "closed") && !movedProject && row.StatusKey != "backlog" &&
		(creating || before.StatusKey != "backlog" || (category != "done" && category != "closed"))
	var candidate *Actor
	fromStep, fromType := false, false
	var hasScopedWorkflow bool
	if mayTrigger && !explicit && step.Handler.ID != nil {
		var err error
		hasScopedWorkflow, err = issueHasScopedWorkflow(ctx, q, *row)
		if err != nil {
			return out, err
		}
	}
	if opts.startDeferred {
		candidate = &Actor{Type: row.AssigneeType.String, ID: row.AssigneeID.Bytes}
		fromStep = hasScopedWorkflow && step.Handler.ID != nil && step.Handler.Type == candidate.Type && *step.Handler.ID == candidate.ID
	} else if mayTrigger && ShouldHandoff(HandoffInput{Creating: creating, StatusChanged: entered, HasProject: hasScopedWorkflow, SetsAssignee: explicit, ChangesProject: movedProject}, step.Handler, true) {
		candidate = &Actor{Type: step.Handler.Type, ID: *step.Handler.ID}
		fromStep = true
	} else if creating && !explicit {
		typ, err := q.GetIssueTypeByKey(ctx, db.GetIssueTypeByKeyParams{WorkspaceID: ws, Key: row.IssueTypeKey})
		if err != nil {
			return out, fmt.Errorf("read issue type assignee: %w", err)
		}
		if typ.DefaultAssigneeID.Valid {
			candidate = &Actor{Type: typ.DefaultAssigneeType.String, ID: typ.DefaultAssigneeID.Bytes}
			fromType = true
		}
	} else if changedAssignee {
		candidate = &Actor{Type: row.AssigneeType.String, ID: row.AssigneeID.Bytes}
	} else if mayTrigger && entered && !creating && before.StatusKey == "backlog" && row.AssigneeID.Valid {
		candidate = &Actor{Type: row.AssigneeType.String, ID: row.AssigneeID.Bytes}
	}
	if err := checkGuestHandoff(ctx, actor, candidate); err != nil {
		return out, err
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
	squadByID := make(map[uuid.UUID]db.Squad, len(squads))
	leaderFor := make(map[uuid.UUID]uuid.UUID, len(squads))
	lockedSquadIDs := make([]uuid.UUID, 0, len(squads))
	for _, squad := range squads {
		squadByID[squad.ID] = squad
		leaderFor[squad.ID] = squad.LeaderAgentID
		lockedSquadIDs = append(lockedSquadIDs, squad.ID)
		agentIDs = append(agentIDs, squad.LeaderAgentID)
	}
	membersBySquad := make(map[uuid.UUID][]db.SquadMember, len(squads))
	if len(lockedSquadIDs) > 0 {
		members, err := q.ListSquadMembers(ctx, db.ListSquadMembersParams{WorkspaceID: ws, SquadIds: lockedSquadIDs})
		if err != nil {
			return out, err
		}
		for _, member := range members {
			membersBySquad[member.SquadID] = append(membersBySquad[member.SquadID], member)
			if member.MemberType == ActorAgent {
				agentIDs = append(agentIDs, member.MemberID)
			}
		}
	}
	if checking {
		agentIDs = append(agentIDs, principal.AgentID)
	}
	agents, err := lockCollaborationAgents(ctx, q, ws, agentIDs, false)
	if err != nil {
		return out, err
	}
	var recipient uuid.UUID
	var squadID pgtype.UUID
	valid := false
	if candidate != nil {
		recipient = candidate.ID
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
			valid, err = canAccessAgent(ctx, q, agents[recipient], agentRequester(ctx, actor))
			if err != nil {
				return out, err
			}
		}
		if valid && (fromStep || fromType) {
			setIssueAssignee(row, candidate)
		}
	}

	var reason string
	var previousAgent pgtype.UUID
	switch {
	case closed:
		reason = runIssueClosed
	case !creating && before.AssigneeType.String == ActorAgent &&
		(before.AssigneeType != row.AssigneeType || before.AssigneeID != row.AssigneeID):
		reason, previousAgent = runIssueReassigned, before.AssigneeID
	}

	var source db.Run
	var locked []db.Run
	if reason != "" {
		var sourceID pgtype.UUID
		if checking {
			sourceID = pgconv.UUID(principal.RunID)
		}
		locked, err = q.LockIssueRunsForChange(ctx, db.LockIssueRunsForChangeParams{
			WorkspaceID: ws, IssueID: pgconv.UUID(row.ID), SourceRunID: sourceID, PreviousAgentID: previousAgent,
		})
		if err != nil {
			return out, fmt.Errorf("lock superseded issue runs and source run: %w", err)
		}
		if checking {
			index := slices.IndexFunc(locked, func(run db.Run) bool { return run.ID == principal.RunID })
			if index < 0 {
				return out, ErrRunTokenRevoked
			}
			source = locked[index]
		}
	} else if checking {
		source, err = q.LockRun(ctx, db.LockRunParams{WorkspaceID: ws, ID: principal.RunID})
		if err != nil {
			return out, runLookupError(err)
		}
	}
	if checking {
		if settling, isSettling := ctx.Value(settlingCompletionContextKey{}).(settlingCompletionRun); isSettling {
			if err := fenceSettlingRunWrite(ctx, q, settling, source, agents[source.AgentID]); err != nil {
				return out, err
			}
		} else if err := fenceLockedRunWrite(ctx, q, source, now); err != nil {
			return out, err
		}
		// The run of the parent issue may cancel or reassign a sub-issue; Move and Update limit it to that.
		managesChild := runManagesChild(principal, *before) && before.ParentID == source.IssueID && !source.IsGuest
		if managesChild && source.WorkflowStep != "" {
			// The workspace lock keeps the parent at the step checked here.
			parent, err := q.GetIssue(ctx, db.GetIssueParams{WorkspaceID: ws, ID: source.IssueID.Bytes})
			if err != nil {
				return out, issueLookupError("read parent for workflow step", err)
			}
			if parent.StatusKey != source.WorkflowStep {
				return out, workflowStepMovedError(source.WorkflowStep, parent.StatusKey)
			}
		}
		if !(principal.IsChiefOfStaff && !principal.IssueCreation) && !managesChild {
			if source.ChatID.Valid || source.IsGuest || source.IssueID.Bytes != before.ID {
				return out, runOtherIssueForbidden(ctx, q, db.Workspace{}, principal, *before, "advance or reassign")
			}
			if source.WorkflowStep != "" && before.StatusKey != source.WorkflowStep {
				return out, workflowStepMovedError(source.WorkflowStep, before.StatusKey)
			}
			owner := agents[source.AgentID].ID != uuid.Nil && before.AssigneeType.String == ActorAgent && before.AssigneeID.Bytes == source.AgentID
			if before.AssigneeType.String == ActorSquad && source.SquadID == before.AssigneeID && agents[source.AgentID].ID != uuid.Nil && agents[leaderFor[source.SquadID.Bytes]].ID != uuid.Nil {
				owner = squadHasAgent(squadByID[source.SquadID.Bytes], membersBySquad[source.SquadID.Bytes], source.AgentID)
			}
			if !owner {
				return out, RunForbidden("issue is no longer assigned to this run's agent or squad; re-read the issue before changing its status")
			}
			if entered && before.AssigneeType.String == ActorSquad {
				prevSquad := squadByID[before.AssigneeID.Bytes]
				if prevSquad.ID != uuid.Nil && prevSquad.Mode == "maker_checker" && source.SquadID == before.AssigneeID && source.AgentID == prevSquad.LeaderAgentID {
					out.handoffs = append(out.handoffs, pendingSquadHandoff{
						squadID:     prevSquad.ID,
						fromAgentID: source.AgentID,
						toAgentID:   source.AgentID,
						runID:       pgconv.UUID(source.ID),
						outcome:     "maker_checker_pass",
					})
				}
			}
		}
		if _, isSettling := ctx.Value(settlingCompletionContextKey{}).(settlingCompletionRun); isSettling {
			if _, err := q.SetRunPendingCompletion(ctx, db.SetRunPendingCompletionParams{
				WorkspaceID: ws, ID: source.ID, PendingCompletionStatusKey: "", UpdatedAt: now(),
			}); err != nil {
				return out, fmt.Errorf("clear settled run completion: %w", err)
			}
		} else if opts.pendingCompletionStatusKey != nil {
			if _, err := q.SetRunPendingCompletion(ctx, db.SetRunPendingCompletionParams{
				WorkspaceID: ws, ID: source.ID, PendingCompletionStatusKey: *opts.pendingCompletionStatusKey, UpdatedAt: now(),
			}); err != nil {
				return out, fmt.Errorf("record pending run completion: %w", err)
			}
		} else if opts.clearPendingCompletion && source.IssueID.Valid && source.IssueID.Bytes == before.ID && source.PendingCompletionStatusKey != "" {
			if _, err := q.SetRunPendingCompletion(ctx, db.SetRunPendingCompletionParams{
				WorkspaceID: ws, ID: source.ID, PendingCompletionStatusKey: "", UpdatedAt: now(),
			}); err != nil {
				return out, fmt.Errorf("clear pending run completion: %w", err)
			}
		}
	}
	if len(locked) > 0 {
		out.cancelled, err = cancelSupersededIssueRuns(ctx, q, ws, locked, reason, now())
		if err != nil {
			return out, err
		}
	}
	if candidate == nil {
		return out, nil
	}
	if !valid {
		if explicit {
			return out, ErrValidation{Field: "assignee", Message: "assignee must be active in this workspace"}
		}
		return out, nil
	}
	if fromStep && !opts.startDeferred {
		out.handoff = candidate
	}
	canAgentAssignTrigger := isRun && (principal.IsChiefOfStaff ||
		(explicit && runManagesChild(principal, *row)))
	if !mayTrigger || recipient == uuid.Nil || (actor.Type == ActorAgent && !fromStep && !canAgentAssignTrigger) {
		return out, nil
	}

	if candidate.Type == ActorSquad {
		squad := squadByID[candidate.ID]
		base := db.EnqueueRunParams{
			WorkspaceID: ws, SquadID: squadID, TriggeredByType: actor.Type, TriggeredByID: actor.ID,
			RunMode: "rpc", Attempt: 1, TriggerContext: []byte("{}"),
		}
		if fromStep {
			if err := setIssueWorkflowRunContext(ctx, q, *row, step, &base); err != nil {
				return out, err
			}
		}
		switch squad.Mode {
		case "parallel_review":
			reviewers := activeSquadNonLeaderAgents(squad, membersBySquad[squad.ID], agents)
			if len(reviewers) > 0 {
				for _, revID := range reviewers {
					if actor.Type == ActorAgent && actor.ID == revID {
						continue
					}
					p := base
					p.AgentID = revID
					p.RuntimeID = agents[revID].RuntimeID
					p.TriggerKind = "squad_parallel"
					idx := len(out.enqueues)
					out.enqueues = append(out.enqueues, p)
					out.handoffs = append(out.handoffs, pendingSquadHandoff{
						squadID:      squad.ID,
						fromAgentID:  squad.LeaderAgentID,
						toAgentID:    revID,
						outcome:      "parallel_fanout",
						linkEnqueued: true,
						enqueueIndex: idx,
					})
				}
				return out, nil
			}
		case "maker_checker":
			nonLeaders := activeSquadNonLeaderAgents(squad, membersBySquad[squad.ID], agents)
			if len(nonLeaders) > 0 {
				makerID := nonLeaders[0]
				if actor.Type == ActorAgent && actor.ID == makerID {
					return out, nil
				}
				p := base
				p.AgentID = makerID
				p.RuntimeID = agents[makerID].RuntimeID
				p.TriggerKind = "squad_dispatch"
				out.enqueues = append(out.enqueues, p)
				return out, nil
			}
		}
	}

	if actor.Type == ActorAgent && actor.ID == recipient {
		return out, nil
	}
	p := db.EnqueueRunParams{
		WorkspaceID: ws, AgentID: recipient, RuntimeID: agents[recipient].RuntimeID, SquadID: squadID,
		TriggerKind: "assign", TriggeredByType: actor.Type, TriggeredByID: actor.ID, RunMode: "rpc", Attempt: 1, TriggerContext: []byte("{}"),
	}
	if fromStep {
		p.TriggerKind = "workflow"
		if err := setIssueWorkflowRunContext(ctx, q, *row, step, &p); err != nil {
			return out, err
		}
	}
	out.enqueues = append(out.enqueues, p)
	return out, nil
}

func cancelSupersededIssueRuns(ctx context.Context, q *db.Queries, ws uuid.UUID, locked []db.Run, reason string, now time.Time) ([]archivedRun, error) {
	var ids []uuid.UUID
	var cancelled []archivedRun
	byRun := make(map[uuid.UUID]int)
	for _, run := range locked {
		if run.Status != "queued" {
			continue
		}
		saved, err := terminateRunTx(ctx, q, run, "cancelled", "cancelled", reason, run.SessionID, "", "", "", now)
		if err != nil {
			return nil, err
		}
		byRun[saved.ID] = len(cancelled)
		ids = append(ids, saved.ID)
		cancelled = append(cancelled, archivedRun{run: saved})
	}
	if len(ids) == 0 {
		return nil, nil
	}
	inputs, err := q.TerminalizePendingRunInputs(ctx, db.TerminalizePendingRunInputsParams{
		WorkspaceID: ws, RunIds: ids, Status: "failed", FailureReason: reason, UpdatedAt: now,
	})
	if err != nil {
		return nil, fmt.Errorf("fail superseded issue run inputs: %w", err)
	}
	for _, input := range inputs {
		change := &cancelled[byRun[input.RunID]]
		change.inputs = append(change.inputs, input)
	}
	return cancelled, nil
}

func (s *IssueService) publishSupersededIssueRuns(actor Actor, cancelled []archivedRun) {
	if s.Runs == nil {
		return
	}
	for _, change := range cancelled {
		s.Runs.publishCancelled(actor, change.run)
		for _, input := range change.inputs {
			s.Runs.publishRunInput(actor, change.run, input, nil)
		}
	}
}

func activeSquadNonLeaderAgents(squad db.Squad, members []db.SquadMember, active map[uuid.UUID]db.Agent) []uuid.UUID {
	var out []uuid.UUID
	for _, m := range members {
		if m.SquadID != squad.ID || m.MemberType != ActorAgent || m.MemberID == squad.LeaderAgentID {
			continue
		}
		if active[m.MemberID].ID != uuid.Nil && !slices.Contains(out, m.MemberID) {
			out = append(out, m.MemberID)
		}
	}
	return out
}

func setIssueWorkflowRunContext(ctx context.Context, q *db.Queries, issue db.Issue, step Step, p *db.EnqueueRunParams) error {
	workflowID, err := applicableIssueWorkflowID(ctx, q, issue.WorkspaceID, issue.ProjectID, issue.IssueTypeKey)
	if err != nil {
		return err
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
