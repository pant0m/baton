package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

const maxIssueDependencies = 50

var (
	ErrDependencyCycle    = errors.New("issue dependency would form a cycle")
	ErrDependencyExists   = errors.New("issue already depends on this blocker")
	ErrDependencyNotFound = errors.New("issue dependency not found")
)

func dependencyCycleError(prefix string, issue, blocker db.Issue) error {
	issueIdent := FormatIssueIdentifier(prefix, issue.Number)
	blockerIdent := FormatIssueIdentifier(prefix, blocker.Number)
	if issue.ID == blocker.ID {
		return wrapSentinelReason(ErrDependencyCycle, fmt.Sprintf("issue %s cannot depend on itself; remove %s from blockers or choose another issue", issueIdent, issueIdent))
	}
	return wrapSentinelReason(ErrDependencyCycle, fmt.Sprintf("adding blocker %s to %s would create a dependency cycle (%s already waits on %s); run \"baton issue dependency list %s\" to inspect and break the cycle", blockerIdent, issueIdent, blockerIdent, issueIdent, blockerIdent))
}

type IssueDependencyItem struct {
	ID         uuid.UUID `json:"id"`
	Identifier string    `json:"identifier"`
	Title      string    `json:"title"`
	StatusKey  string    `json:"status_key"`
	State      string    `json:"state"`
}

type IssueDependencies struct {
	WaitingOn []IssueDependencyItem `json:"waiting_on"`
	Blocking  []IssueDependencyItem `json:"blocking"`
	// StartHeld reports that the assignee's run starts on its own once every
	// prerequisite is done, using the same conditions as ListReadyHeldIssues.
	StartHeld bool `json:"start_held"`
}

func (s *IssueService) Dependencies(ctx context.Context, ws uuid.UUID, ref string) (IssueDependencies, error) {
	out := IssueDependencies{WaitingOn: []IssueDependencyItem{}, Blocking: []IssueDependencyItem{}}
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		workspace, err := issueWorkspace(ctx, q, ws)
		if err != nil {
			return err
		}
		issue, err := LoadIssue(ctx, q, workspace, ref)
		if err != nil {
			return err
		}
		links, err := q.ListIssueDependencyLinks(ctx, db.ListIssueDependencyLinksParams{WorkspaceID: ws, ID: issue.ID})
		if err != nil {
			return fmt.Errorf("list issue dependencies: %w", err)
		}
		related := make([]uuid.UUID, 0, len(links))
		for _, link := range links {
			related = append(related, link.IssueID, link.BlockerID)
		}
		visible, err := visibleIssueFilter(ctx, q, ws, related)
		if err != nil {
			return err
		}
		for _, link := range links {
			if visible != nil && (!visible[link.IssueID] || !visible[link.BlockerID]) {
				continue
			}
			item := IssueDependencyItem{Identifier: FormatIssueIdentifier(workspace.IssuePrefix, link.Number), Title: link.Title, StatusKey: link.StatusKey, State: "waiting"}
			if link.IssueID == issue.ID {
				item.ID = link.BlockerID
				item.State = dependencyState(link.Category)
				out.WaitingOn = append(out.WaitingOn, item)
			} else {
				item.ID = link.IssueID
				out.Blocking = append(out.Blocking, item)
			}
		}
		category, err := q.GetIssueStatusCategory(ctx, db.GetIssueStatusCategoryParams{WorkspaceID: ws, Key: issue.StatusKey})
		if err != nil {
			return fmt.Errorf("read issue status category: %w", err)
		}
		for i := range out.Blocking {
			out.Blocking[i].State = dependencyState(category)
		}
		out.StartHeld = issue.DependencyStartHeld && !issue.StartDeferred &&
			(issue.AssigneeType.String == ActorAgent || issue.AssigneeType.String == ActorSquad) &&
			issue.StatusKey != "backlog" && !slices.Contains([]string{"backlog", "done", "closed"}, category)
		return nil
	})
	return out, err
}

func dependencyState(category string) string {
	switch category {
	case "done":
		return "satisfied"
	case "closed":
		return "cancelled"
	default:
		return "waiting"
	}
}

func (s *IssueService) AddDependency(ctx context.Context, ws uuid.UUID, ref, blocker string) error {
	return s.changeDependency(ctx, ws, ref, blocker, nil)
}

func (s *IssueService) RemoveDependency(ctx context.Context, ws uuid.UUID, ref string, blockerID uuid.UUID) error {
	return s.changeDependency(ctx, ws, ref, "", &blockerID)
}

func (s *IssueService) changeDependency(ctx context.Context, ws uuid.UUID, ref, blockerRef string, remove *uuid.UUID) error {
	actor, err := ActorFromContext(ctx)
	if err != nil {
		return err
	}
	var issueID, blockerID uuid.UUID
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if err := lockIssueWorkspace(ctx, q, ws); err != nil {
			return err
		}
		workspace, err := issueWorkspace(ctx, q, ws)
		if err != nil {
			return err
		}
		issue, err := LoadIssue(ctx, q, workspace, ref)
		if err != nil {
			return err
		}
		if run, ok := RunPrincipalFrom(ctx); ok {
			if run.WorkspaceID != ws {
				return runWorkspaceForbidden(run.WorkspaceID)
			}
			if run.Scope == "chat" {
				return RunForbidden(fmt.Sprintf("run token is scoped to chat %s and cannot modify issue dependencies; only an issue run may modify dependencies", run.ChatID))
			}
			if run.IsGuest {
				return RunForbidden("guest run tokens cannot modify issue dependencies")
			}
			if !run.IsChiefOfStaff && run.IssueID != issue.ID && !runManagesChild(run, issue) {
				return runOtherIssueForbidden(ctx, q, workspace, run, issue, "change dependencies on")
			}
		}
		issueID = issue.ID
		// A normal assignee edit can take the issue lock without the workspace lock.
		if _, err := q.LockIssueForWrite(ctx, db.LockIssueForWriteParams{WorkspaceID: ws, ID: issueID}); err != nil {
			return issueLookupError("lock dependent issue", err)
		}
		if remove == nil {
			blocker, err := loadIssueBlocker(ctx, q, workspace, blockerRef, "blocker")
			if err != nil {
				return err
			}
			blockerID = blocker.ID
			count, err := q.CountIssueDependencies(ctx, db.CountIssueDependenciesParams{WorkspaceID: ws, IssueID: issueID})
			if err != nil {
				return fmt.Errorf("count issue dependencies: %w", err)
			}
			if count >= maxIssueDependencies {
				return ErrValidation{Field: "blocker", Message: "an issue can wait on at most 50 issues"}
			}
			cycle, err := q.WouldCreateIssueDependencyCycle(ctx, db.WouldCreateIssueDependencyCycleParams{WorkspaceID: ws, IssueID: issueID, BlockerID: blockerID})
			if err != nil {
				return fmt.Errorf("check issue dependency cycle: %w", err)
			}
			if cycle {
				return dependencyCycleError(workspace.IssuePrefix, issue, blocker)
			}
			if err := s.insertIssueDependency(ctx, q, actor, ws, issueID, blockerID); err != nil {
				return err
			}
		} else {
			blockerID = *remove
			deleted, err := q.DeleteIssueDependency(ctx, db.DeleteIssueDependencyParams{WorkspaceID: ws, IssueID: issueID, BlockerID: blockerID})
			if err != nil {
				return fmt.Errorf("remove issue dependency: %w", err)
			}
			if deleted == 0 {
				return ErrDependencyNotFound
			}
			if err := s.Runs.recordDependencyActivity(ctx, q, actor, ws, issueID, "dependency_removed", blockerID); err != nil {
				return err
			}
		}
		return fenceRunWrite(ctx, q, ws, s.now)
	})
	if err != nil {
		return err
	}
	s.publish(ws, actor, EventActivityCreated, issueID)
	s.publishDependencyIssues(ctx, s.pool, s.queries, ws, actor, []uuid.UUID{issueID, blockerID})
	if remove != nil {
		s.Runs.checkHeldIssues(ctx, ws, actor, []uuid.UUID{issueID})
	}
	return nil
}

func loadIssueBlocker(ctx context.Context, q *db.Queries, workspace db.Workspace, ref, field string) (db.Issue, error) {
	blocker, err := LoadIssue(ctx, q, workspace, strings.TrimSpace(ref))
	if errors.Is(err, ErrIssueNotFound) {
		return db.Issue{}, ErrValidation{Field: field, Message: "blocker must be an issue in this workspace"}
	}
	return blocker, err
}

func (s *IssueService) insertIssueDependency(ctx context.Context, q *db.Queries, actor Actor, ws, issueID, blockerID uuid.UUID) error {
	inserted, err := q.InsertIssueDependency(ctx, db.InsertIssueDependencyParams{
		WorkspaceID: ws, IssueID: issueID, BlockerID: blockerID, CreatedByType: actor.Type, CreatedByID: actor.ID, CreatedAt: s.now(),
	})
	if err != nil {
		return fmt.Errorf("add issue dependency: %w", err)
	}
	if inserted == 0 {
		return ErrDependencyExists
	}
	return s.Runs.recordDependencyActivity(ctx, q, actor, ws, issueID, "dependency_added", blockerID)
}

func (s *RunService) recordDependencyActivity(ctx context.Context, q *db.Queries, actor Actor, ws, issueID uuid.UUID, action string, blockerID uuid.UUID) error {
	details := map[string]uuid.UUID{}
	if blockerID != uuid.Nil {
		details["blocker_id"] = blockerID
	}
	changes, err := json.Marshal([]IssueActivityChange{{Action: action, Details: details}})
	if err != nil {
		return err
	}
	if err := q.InsertIssueActivities(ctx, db.InsertIssueActivitiesParams{
		WorkspaceID: ws, IssueIds: []uuid.UUID{issueID}, ActorType: actor.Type, ActorID: actor.ID, Changes: changes, CreatedAt: s.now(),
	}); err != nil {
		return fmt.Errorf("record issue dependency activity: %w", err)
	}
	return nil
}

type DependencyEdge struct {
	IssueID   uuid.UUID `json:"issue_id"`
	BlockerID uuid.UUID `json:"blocker_id"`
	State     string    `json:"state"`
}

// DependenciesAmong returns dependency edges whose endpoints are both in issueIDs
// and visible to the caller, letting views like Gantt load all visible edges in one request.
func (s *IssueService) DependenciesAmong(ctx context.Context, wsID uuid.UUID, issueIDs []uuid.UUID) ([]DependencyEdge, error) {
	if len(issueIDs) > 200 {
		return nil, ErrValidation{Field: "issue_ids", Message: "issue_ids must contain at most 200 IDs"}
	}
	if len(issueIDs) == 0 {
		return []DependencyEdge{}, nil
	}
	seen := make(map[uuid.UUID]bool, len(issueIDs))
	unique := make([]uuid.UUID, 0, len(issueIDs))
	for _, id := range issueIDs {
		if id == uuid.Nil || seen[id] {
			continue
		}
		seen[id] = true
		unique = append(unique, id)
	}
	if len(unique) == 0 {
		return []DependencyEdge{}, nil
	}
	visible, err := visibleIssueFilter(ctx, s.queries, wsID, unique)
	if err != nil {
		return nil, err
	}
	if visible != nil {
		filtered := unique[:0]
		for _, id := range unique {
			if visible[id] {
				filtered = append(filtered, id)
			}
		}
		unique = filtered
	}
	if len(unique) == 0 {
		return []DependencyEdge{}, nil
	}
	rows, err := s.queries.ListDependenciesAmongIssues(ctx, db.ListDependenciesAmongIssuesParams{
		WorkspaceID: wsID,
		IssueIds:    unique,
	})
	if err != nil {
		return nil, fmt.Errorf("list dependencies among issues: %w", err)
	}
	edges := make([]DependencyEdge, 0, len(rows))
	for _, row := range rows {
		edges = append(edges, DependencyEdge{
			IssueID:   row.IssueID,
			BlockerID: row.BlockerID,
			State:     dependencyState(row.BlockerCategory),
		})
	}
	return edges, nil
}

func attachIssueDependencyCounts(ctx context.Context, q *db.Queries, ws uuid.UUID, issues []Issue) error {
	if len(issues) == 0 {
		return nil
	}
	ids := make([]uuid.UUID, len(issues))
	index := make(map[uuid.UUID]int, len(issues))
	for i := range issues {
		ids[i] = issues[i].ID
		index[ids[i]] = i
	}
	rows, err := q.IssueDependencyCounts(ctx, db.IssueDependencyCountsParams{WorkspaceID: ws, IssueIds: ids})
	if err != nil {
		return fmt.Errorf("count unsatisfied issue dependencies: %w", err)
	}
	for _, row := range rows {
		i := index[row.IssueID]
		issues[i].WaitingCount, issues[i].HasCancelledBlocker = row.WaitingCount, row.HasCancelledBlocker
	}
	return nil
}

func (s eventSource) publishDependencyIssues(ctx context.Context, pool *pgxpool.Pool, q *db.Queries, ws uuid.UUID, actor Actor, ids []uuid.UUID) {
	if s.publisher == nil {
		return
	}
	for batch := range slices.Chunk(ids, maxIndividualIssueEvents) {
		s.publishBulkIssues(ws, actor, nil, s.readIssueEventSnapshots(ctx, pool, q, ws, batch))
	}
}

func (s *RunService) checkChangedIssueDependencies(ctx context.Context, ws uuid.UUID, actor Actor, ids []uuid.UUID) {
	if len(ids) == 0 {
		return
	}
	dependents, err := s.queries.ListIssueDependents(ctx, db.ListIssueDependentsParams{WorkspaceID: ws, BlockerIds: ids})
	if err != nil {
		s.logDependencyReleaseError(ctx, ws, err)
		return
	}
	s.publishDependencyIssues(ctx, s.pool, s.queries, ws, actor, dependents)
	s.wakeInboxForReadyIssues(ctx, ws, actor, dependents)
	s.checkHeldIssues(ctx, ws, actor, append(dependents, ids...))
}

// wakeInboxForReadyIssues brings snoozed issues back to their members once every blocker is done.
func (s *RunService) wakeInboxForReadyIssues(ctx context.Context, ws uuid.UUID, actor Actor, ids []uuid.UUID) {
	if len(ids) == 0 {
		return
	}
	users, err := s.queries.WakeInboxIssuesWithBlockersDone(ctx, db.WakeInboxIssuesWithBlockersDoneParams{
		WorkspaceID: ws, IssueIds: ids, Now: pgconv.Timestamptz(s.now()),
	})
	if err != nil {
		s.logDependencyReleaseError(ctx, ws, err)
		return
	}
	seen := make(map[uuid.UUID]bool, len(users))
	for _, userID := range users {
		if !seen[userID] {
			seen[userID] = true
			s.Inbox.publishInboxChanged(ws, userID, actor)
		}
	}
}

func (s *RunService) checkHeldIssues(ctx context.Context, ws uuid.UUID, actor Actor, ids []uuid.UUID) {
	ready, err := s.queries.ListReadyHeldIssues(ctx, db.ListReadyHeldIssuesParams{WorkspaceID: ws, FilterIds: ids != nil, Ids: ids})
	if err != nil {
		s.logDependencyReleaseError(ctx, ws, err)
		return
	}
	for _, id := range ready {
		if err := s.releaseHeldIssue(ctx, ws, id, actor); err != nil {
			s.logDependencyReleaseError(ctx, ws, err)
		}
	}
}

func (s *RunService) logDependencyReleaseError(ctx context.Context, ws uuid.UUID, err error) {
	logger := s.logger
	if logger == nil {
		logger = slog.Default()
	}
	logger.WarnContext(ctx, "check held issue starts", "workspace_id", ws, "error", err)
}

func (s *RunService) releaseHeldIssue(ctx context.Context, ws, id uuid.UUID, actor Actor) error {
	ctx = context.WithValue(ctx, heldStartReleaseKey{}, true)
	var queued []db.Run
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if err := lockIssueWorkspaceShare(ctx, q, ws); err != nil {
			return err
		}
		issue, err := q.LockIssueForWrite(ctx, db.LockIssueForWriteParams{WorkspaceID: ws, ID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("lock held issue: %w", err)
		}
		ready, err := q.ListReadyHeldIssues(ctx, db.ListReadyHeldIssuesParams{WorkspaceID: ws, FilterIds: true, Ids: []uuid.UUID{id}})
		if err != nil || len(ready) == 0 {
			return err
		}
		agentID := uuid.UUID(issue.AssigneeID.Bytes)
		var squadID pgtype.UUID
		var squad db.Squad
		var squadMembers []db.SquadMember
		agentIDs := []uuid.UUID{agentID}
		if issue.AssigneeType.String == ActorSquad {
			squads, err := q.LockActiveSquadsForUse(ctx, db.LockActiveSquadsForUseParams{WorkspaceID: ws, Ids: []uuid.UUID{agentID}})
			if err != nil || len(squads) == 0 {
				return err
			}
			squad = squads[0]
			squadID, agentID = issue.AssigneeID, squad.LeaderAgentID
			agentIDs = []uuid.UUID{squad.LeaderAgentID}
			squadMembers, err = q.ListSquadMembers(ctx, db.ListSquadMembersParams{WorkspaceID: ws, SquadIds: []uuid.UUID{squad.ID}})
			if err != nil {
				return err
			}
			for _, m := range squadMembers {
				if m.MemberType == ActorAgent {
					agentIDs = append(agentIDs, m.MemberID)
				}
			}
		}
		agents, err := lockCollaborationAgents(ctx, q, ws, agentIDs, false)
		if err != nil || agents[agentID].ID == uuid.Nil {
			return err
		}
		// A sweeper or an agent can release a dependency. The visibility principal
		// used to start that run cannot consent to using a personal app.
		if _, attributed := ctx.Value(appTriggerMemberKey{}).(uuid.UUID); !attributed {
			ctx = withAppActor(ctx, actor)
		}
		if actor.ID == uuid.Nil {
			actor = Actor{Type: issue.CreatorType, ID: issue.CreatorID}
		}
		trigger := actor
		agent := agents[agentID]
		if agent.Visibility == AgentVisibilityMembers {
			trigger = Actor{Type: ActorMember, ID: issue.DependencyStartUserID.Bytes}
			allowed, err := canAccessAgent(ctx, q, agent, trigger.ID)
			if err != nil {
				return err
			}
			if !allowed {
				return setIssueStartDeferred(ctx, q, &issue, true)
			}
		}
		if agent.Visibility == AgentVisibilityPrivate {
			// The owner already authorized this assignment before it was held.
			trigger = Actor{Type: ActorMember, ID: agent.CreatedBy}
		}
		now := s.now()
		ctx = withExplicitRunOrigin(ctx, issue.DependencyStartUserID)
		base := db.EnqueueRunParams{WorkspaceID: ws, IssueID: pgconv.UUID(id), AgentID: agentID,
			SquadID: squadID, RuntimeID: agents[agentID].RuntimeID, TriggerKind: "dependency",
			TriggeredByType: trigger.Type, TriggeredByID: trigger.ID, OriginUserID: issue.DependencyStartUserID,
			CreatedAt: now, Attempt: 1, RunMode: "rpc", TriggerContext: []byte("{}")}
		hasWorkflow, err := issueHasScopedWorkflow(ctx, q, issue)
		if err != nil {
			return err
		}
		if hasWorkflow {
			steps, err := ApplicableIssueSteps(ctx, q, ws, issue.ProjectID, issue.IssueTypeKey)
			if err != nil {
				return err
			}
			if step, ok := findIssueStep(steps, issue.StatusKey); ok && step.Handler.ID != nil &&
				step.Handler.Type == issue.AssigneeType.String && *step.Handler.ID == issue.AssigneeID.Bytes {
				if err := setIssueWorkflowRunContext(ctx, q, issue, step, &base); err != nil {
					return err
				}
			}
		}
		switch {
		case squad.ID != uuid.Nil && squad.Mode == "parallel_review":
			reviewers := activeSquadNonLeaderAgents(squad, squadMembers, agents)
			if len(reviewers) > 0 {
				for _, revID := range reviewers {
					p := base
					p.AgentID = revID
					p.RuntimeID = agents[revID].RuntimeID
					p.TriggerKind = "squad_parallel"
					r, err := enqueueRun(ctx, q, p)
					if err != nil {
						return err
					}
					queued = append(queued, r)
					if _, err := q.InsertSquadHandoff(ctx, db.InsertSquadHandoffParams{
						WorkspaceID: ws, IssueID: id, SquadID: squad.ID, FromAgentID: squad.LeaderAgentID,
						ToType: ActorAgent, ToID: revID, RunID: pgconv.UUID(r.ID), Outcome: "parallel_fanout", CreatedAt: now,
					}); err != nil {
						return err
					}
				}
			} else {
				r, err := enqueueRun(ctx, q, base)
				if err != nil {
					return err
				}
				queued = append(queued, r)
			}
		case squad.ID != uuid.Nil && squad.Mode == "maker_checker":
			nonLeaders := activeSquadNonLeaderAgents(squad, squadMembers, agents)
			if len(nonLeaders) > 0 {
				makerID := nonLeaders[0]
				p := base
				p.AgentID = makerID
				p.RuntimeID = agents[makerID].RuntimeID
				p.TriggerKind = "squad_dispatch"
				r, err := enqueueRun(ctx, q, p)
				if err != nil {
					return err
				}
				queued = append(queued, r)
			} else {
				r, err := enqueueRun(ctx, q, base)
				if err != nil {
					return err
				}
				queued = append(queued, r)
			}
		default:
			r, err := enqueueRun(ctx, q, base)
			if err != nil {
				return err
			}
			queued = append(queued, r)
		}
		if err := q.SetIssueDependencyStartHeld(ctx, db.SetIssueDependencyStartHeldParams{WorkspaceID: ws, ID: id}); err != nil {
			return fmt.Errorf("consume held issue start: %w", err)
		}
		return s.recordDependencyActivity(ctx, q, actor, ws, id, "dependency_released", uuid.Nil)
	})
	if err == nil && len(queued) > 0 {
		for _, r := range queued {
			s.publishQueued(actor, r)
		}
		s.publish(ws, actor, EventActivityCreated, id)
		if s.publisher != nil {
			ids := []uuid.UUID{id}
			links, err := s.queries.ListIssueDependencyLinks(ctx, db.ListIssueDependencyLinksParams{WorkspaceID: ws, ID: id})
			if err != nil {
				s.logDependencyReleaseError(ctx, ws, err)
			}
			for _, link := range links {
				if link.IssueID == id {
					ids = append(ids, link.BlockerID)
				}
			}
			s.publishDependencyIssues(ctx, s.pool, s.queries, ws, actor, ids)
		}
	}
	return err
}
