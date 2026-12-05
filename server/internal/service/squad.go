package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
	"baton/server/pkg/protocol"
)

var (
	ErrSquadNotFound        = errors.New("squad not found")
	ErrSquadNameConflict    = errors.New("an active squad already uses this name")
	ErrSquadAlreadyArchived = errors.New("squad is already archived")
)

type SquadMemberInput struct {
	MemberType string    `json:"member_type"`
	MemberID   uuid.UUID `json:"member_id"`
	Role       string    `json:"role"`
}

type SquadInput struct {
	Name          *string             `json:"name"`
	Description   *string             `json:"description"`
	Instructions  *string             `json:"instructions"`
	Mode          *string             `json:"mode"`
	LeaderAgentID *uuid.UUID          `json:"leader_agent_id"`
	Members       *[]SquadMemberInput `json:"members"`
}

type SquadMemberResponse struct {
	Workload   *SquadMemberWorkload `json:"workload,omitempty"`
	MemberType string               `json:"member_type"`
	MemberID   uuid.UUID            `json:"member_id"`
	Role       string               `json:"role"`
	Position   int32     `json:"position"`
	IsLeader   bool      `json:"is_leader"`
	CreatedAt  time.Time `json:"created_at"`
}

type SquadResponse struct {
	ID            uuid.UUID             `json:"id"`
	WorkspaceID   uuid.UUID             `json:"workspace_id"`
	Name          string                `json:"name"`
	Description   string                `json:"description"`
	Instructions  string                `json:"instructions"`
	Mode          string                `json:"mode"`
	LeaderAgentID uuid.UUID             `json:"leader_agent_id"`
	Members       []SquadMemberResponse `json:"members"`
	CreatedBy     uuid.UUID             `json:"created_by"`
	ArchivedAt    *time.Time            `json:"archived_at"`
	CreatedAt     time.Time             `json:"created_at"`
	UpdatedAt     time.Time             `json:"updated_at"`
}

type SquadArchiveResult struct {
	Squad                    SquadResponse `json:"squad"`
	TransferredIssues        int64         `json:"transferred_issues"`
	TransferredWorkflowSteps int64         `json:"transferred_workflow_steps"`
}

type SquadMemberBriefPreview struct {
	MemberType    string    `json:"member_type"`
	MemberID      uuid.UUID `json:"member_id"`
	Name          string    `json:"name"`
	Role          string    `json:"role"`
	IsLeader      bool      `json:"is_leader"`
	BriefMarkdown string    `json:"brief_markdown"`
}

type SquadService struct {
	eventSource
	pool    *pgxpool.Pool
	queries *db.Queries
	now     func() time.Time
	Runs    *RunService
}

func NewSquadService(pool *pgxpool.Pool, queries *db.Queries, now func() time.Time) *SquadService {
	return &SquadService{pool: pool, queries: queries, now: now}
}

func (s *SquadService) List(ctx context.Context, wsID uuid.UUID, includeArchived bool) ([]SquadResponse, error) {
	var result []SquadResponse
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		rows, err := q.ListSquads(ctx, db.ListSquadsParams{WorkspaceID: wsID, IncludeArchived: includeArchived})
		if err != nil {
			return fmt.Errorf("list squads: %w", err)
		}
		ids := make([]uuid.UUID, 0, len(rows))
		for _, row := range rows {
			ids = append(ids, row.ID)
		}
		members, err := listSquadMembers(ctx, q, wsID, ids)
		if err != nil {
			return err
		}
		bySquad := make(map[uuid.UUID][]db.SquadMember)
		for _, member := range members {
			bySquad[member.SquadID] = append(bySquad[member.SquadID], member)
		}
		result = make([]SquadResponse, 0, len(rows))
		for _, row := range rows {
			result = append(result, squadResponse(row, bySquad[row.ID]))
		}
		return nil
	})
	return result, err
}

func (s *SquadService) Get(ctx context.Context, wsID, id uuid.UUID) (SquadResponse, error) {
	var result SquadResponse
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		row, err := q.GetSquad(ctx, db.GetSquadParams{WorkspaceID: wsID, ID: id})
		if err != nil {
			return squadWriteError("get squad", err)
		}
		members, err := listSquadMembers(ctx, q, wsID, []uuid.UUID{id})
		if err != nil {
			return err
		}
		result = squadResponse(row, members)
		return loadSquadWorkload(ctx, q, &result, s.now())
	})
	return result, err
}

func (s *SquadService) BriefPreview(ctx context.Context, wsID, squadID uuid.UUID) ([]SquadMemberBriefPreview, error) {
	var previews []SquadMemberBriefPreview
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		squad, err := q.GetSquad(ctx, db.GetSquadParams{WorkspaceID: wsID, ID: squadID})
		if err != nil {
			return squadWriteError("get squad for brief preview", err)
		}
		members, err := listSquadMembers(ctx, q, wsID, []uuid.UUID{squadID})
		if err != nil {
			return err
		}
		roster := make([]protocol.SquadMemberSnapshot, 0, len(members))
		for _, member := range members {
			var name string
			if member.MemberType == ActorAgent {
				agent, err := q.GetAgent(ctx, db.GetAgentParams{WorkspaceID: wsID, ID: member.MemberID})
				if errors.Is(err, pgx.ErrNoRows) || agent.ArchivedAt.Valid {
					continue
				}
				if err != nil {
					return fmt.Errorf("load squad agent for brief preview: %w", err)
				}
				name = agent.Name
			} else {
				name, err = runAuthorName(ctx, q, wsID, member.MemberType, member.MemberID)
				if err != nil {
					return fmt.Errorf("load squad member for brief preview: %w", err)
				}
				if name == "" {
					continue
				}
			}
			roster = append(roster, protocol.SquadMemberSnapshot{
				MemberType: member.MemberType,
				MemberID:   member.MemberID,
				Name:       name,
				Role:       member.Role,
				IsLeader:   member.MemberType == ActorAgent && member.MemberID == squad.LeaderAgentID,
			})
		}
		previews = make([]SquadMemberBriefPreview, 0, len(roster))
		for _, m := range roster {
			role := SquadRoleMember
			triggerKind := "mention"
			if m.IsLeader {
				role = SquadRoleLeader
				switch squad.Mode {
				case "parallel_review":
					triggerKind = "squad_synthesis"
				case "maker_checker":
					triggerKind = "squad_review"
				default:
					triggerKind = "assign"
				}
			} else {
				switch squad.Mode {
				case "parallel_review":
					triggerKind = "squad_parallel"
				case "maker_checker":
					triggerKind = "squad_dispatch"
				default:
					triggerKind = "mention"
				}
			}
			snapshot := protocol.SquadBriefingSnapshot{
				ID:              squad.ID,
				Name:            squad.Name,
				Mode:            squad.Mode,
				Role:            role,
				RoleDescription: m.Role,
				Instructions:    squad.Instructions,
				LeaderAgentID:   squad.LeaderAgentID,
				Members:         roster,
			}
			previews = append(previews, SquadMemberBriefPreview{
				MemberType:    m.MemberType,
				MemberID:      m.MemberID,
				Name:          m.Name,
				Role:          m.Role,
				IsLeader:      m.IsLeader,
				BriefMarkdown: protocol.FormatSquadBrief(&snapshot, triggerKind),
			})
		}
		return nil
	})
	return previews, err
}

func (s *SquadService) Create(ctx context.Context, wsID, actorUserID uuid.UUID, in SquadInput) (SquadResponse, error) {
	if in.Name == nil {
		return SquadResponse{}, ErrValidation{Field: "name", Message: "name is required"}
	}
	row := db.Squad{WorkspaceID: wsID, CreatedBy: actorUserID, Mode: "leader_dispatch"}
	if err := applySquadInput(&row, in); err != nil {
		return SquadResponse{}, err
	}
	members, err := squadRoster(in.Members, nil, uuid.Nil, row.LeaderAgentID)
	if err != nil {
		return SquadResponse{}, err
	}
	var result SquadResponse
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if _, err := q.LockActiveWorkspaceForShare(ctx, wsID); err != nil {
			return fmt.Errorf("lock workspace for squad creation: %w", err)
		}
		if err := lockSquadRoster(ctx, q, wsID, row.LeaderAgentID, members, nil); err != nil {
			return err
		}
		now := s.now()
		saved, err := q.CreateSquad(ctx, db.CreateSquadParams{
			WorkspaceID: wsID, CreatedBy: actorUserID, CreatedAt: now, Name: row.Name,
			Description: row.Description, Instructions: row.Instructions, Mode: row.Mode, LeaderAgentID: row.LeaderAgentID,
		})
		if err != nil {
			return squadWriteError("create squad", err)
		}
		roster, err := saveSquadRoster(ctx, q, saved, members, nil, now)
		if err != nil {
			return err
		}
		result = squadResponse(saved, roster)
		return loadSquadWorkload(ctx, q, &result, now)
	})
	if err != nil {
		return SquadResponse{}, err
	}
	s.publish(wsID, Actor{Type: ActorMember, ID: actorUserID}, EventSquadChanged, result.ID)
	return result, nil
}

func (s *SquadService) Update(ctx context.Context, wsID, id uuid.UUID, in SquadInput) (SquadResponse, error) {
	var result SquadResponse
	var transferred []db.Run
	var cancelled []archivedRun
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if in.Members != nil {
			if _, err := q.LockActiveWorkspaceForShare(ctx, wsID); err != nil {
				return fmt.Errorf("lock workspace for squad roster: %w", err)
			}
		}
		row, err := lockSquadForWrite(ctx, q, wsID, id)
		if err != nil {
			return err
		}
		oldLeader := row.LeaderAgentID
		if err := applySquadInput(&row, in); err != nil {
			return err
		}
		previous, err := listSquadMembers(ctx, q, wsID, []uuid.UUID{id})
		if err != nil {
			return err
		}
		members, err := squadRoster(in.Members, previous, oldLeader, row.LeaderAgentID)
		if err != nil {
			return err
		}
		removed := squadRemovedAgents(previous, members, oldLeader)
		lockIDs := removed
		if oldLeader != row.LeaderAgentID && !slices.Contains(lockIDs, oldLeader) {
			lockIDs = append(slices.Clone(lockIDs), oldLeader)
		}
		if err := lockSquadRoster(ctx, q, wsID, row.LeaderAgentID, members, lockIDs); err != nil {
			return err
		}
		now := s.now()
		row, err = q.UpdateSquad(ctx, db.UpdateSquadParams{
			WorkspaceID: wsID, ID: id, UpdatedAt: now, Name: row.Name, Description: row.Description,
			Instructions: row.Instructions, Mode: row.Mode, LeaderAgentID: row.LeaderAgentID,
		})
		if err != nil {
			return squadWriteError("update squad", err)
		}
		roster := previous
		if in.Members != nil || oldLeader != row.LeaderAgentID {
			roster, err = saveSquadRoster(ctx, q, row, members, previous, now)
			if err != nil {
				return err
			}
		}
		if oldLeader != row.LeaderAgentID || len(removed) > 0 {
			queued, err := lockQueuedSquadRuns(ctx, q, wsID, id)
			if err != nil {
				return err
			}
			var ids []uuid.UUID
			for _, run := range queued {
				if oldLeader != row.LeaderAgentID && run.AgentID != row.LeaderAgentID && (run.AgentID == oldLeader || childTakeover(run)) {
					leaderRole, err := isSquadLeaderRoleRun(ctx, q, wsID, run)
					if err != nil {
						return err
					}
					if leaderRole {
						saved, err := q.RetargetQueuedTakeover(ctx, db.RetargetQueuedTakeoverParams{WorkspaceID: wsID, ID: run.ID, AgentID: row.LeaderAgentID, UpdatedAt: now})
						if err != nil {
							return err
						}
						transferred = append(transferred, saved)
						continue
					}
				}
				if slices.Contains(removed, run.AgentID) && !isJoinedRun(run.TriggerKind, run.TriggerContext) {
					ids = append(ids, run.ID)
				}
			}
			cancelled, err = cancelQueuedSquadRuns(ctx, q, wsID, id, ids, "squad_member_removed", now)
			if err != nil {
				return err
			}
		}
		result = squadResponse(row, roster)
		return loadSquadWorkload(ctx, q, &result, now)
	})
	if err != nil {
		return SquadResponse{}, err
	}
	actor, _ := ActorFromContext(ctx)
	s.publish(wsID, actor, EventSquadChanged, id)
	s.publishSquadCancellations(actor, cancelled)
	if s.Runs != nil {
		for _, r := range transferred {
			s.Runs.publishQueued(actor, r)
		}
	}
	if s.Runs != nil && in.LeaderAgentID != nil {
		ids, err := s.queries.ListSynthesisParents(ctx, db.ListSynthesisParentsParams{WorkspaceID: wsID, SquadID: pgconv.UUID(id)})
		if err != nil {
			return result, err
		}
		for _, parent := range ids {
			s.Runs.reconcileParent(ctx, wsID, parent, actor)
		}
	}
	return result, nil
}

func (s *SquadService) Archive(ctx context.Context, wsID, id uuid.UUID) (SquadArchiveResult, error) {
	var result SquadArchiveResult
	var issueIDs, issueTypes []uuid.UUID
	var snapshots []Issue
	var cancelled []archivedRun
	var transferred []db.Run
	actor, actorErr := ActorFromContext(ctx)
	squadID := pgconv.UUID(id)
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		// The workspace lock stabilizes the references while their rows are locked.
		if _, err := q.LockWorkspaceForWrite(ctx, wsID); err != nil {
			return squadWriteError("lock workspace for squad archive", err)
		}
		workflows, err := q.ListWorkflowsUsingSquad(ctx, db.ListWorkflowsUsingSquadParams{WorkspaceID: wsID, SquadID: squadID})
		if err != nil {
			return fmt.Errorf("lock workflows for squad archive: %w", err)
		}
		issues, err := q.ListIssuesAssignedToSquad(ctx, db.ListIssuesAssignedToSquadParams{WorkspaceID: wsID, SquadID: squadID})
		if err != nil {
			return fmt.Errorf("lock issues for squad archive: %w", err)
		}
		row, err := lockSquadForWrite(ctx, q, wsID, id)
		if err != nil {
			return err
		}
		if len(issues) > 0 && actorErr != nil {
			return actorErr
		}
		leader, err := q.LockAgentForRun(ctx, db.LockAgentForRunParams{WorkspaceID: wsID, ID: row.LeaderAgentID})
		if err != nil {
			return fmt.Errorf("lock leader for squad archive: %w", err)
		}
		queued, err := lockQueuedSquadRuns(ctx, q, wsID, id)
		if err != nil {
			return err
		}
		active := !leader.ArchivedAt.Valid
		now := s.now()
		issueTypes, err = q.ClearIssueTypeAssignee(ctx, db.ClearIssueTypeAssigneeParams{
			WorkspaceID: wsID, ActorType: pgconv.Text(ActorSquad), ActorID: squadID, UpdatedAt: now,
		})
		if err != nil {
			return fmt.Errorf("clear archived squad's issue type defaults: %w", err)
		}
		for _, workflow := range workflows {
			count, err := transferSquadWorkflowSteps(ctx, q, workflow, row, active, now)
			if err != nil {
				return err
			}
			result.TransferredWorkflowSteps += count
		}
		issueIDs, err = transferSquadIssues(ctx, q, row, issues, actor, active, now)
		if err != nil {
			return err
		}
		result.TransferredIssues = int64(len(issueIDs))

		var cancelIDs []uuid.UUID
		for _, run := range queued {
			if !active || run.AgentID != leader.ID || isJoinedRun(run.TriggerKind, run.TriggerContext) {
				cancelIDs = append(cancelIDs, run.ID)
			}
		}
		cancelled, err = cancelQueuedSquadRuns(ctx, q, wsID, id, cancelIDs, "squad_archived", now)
		if err != nil {
			return err
		}
		if active && len(cancelIDs) != len(queued) {
			transferred, err = q.TransferQueuedSquadLeaderRuns(ctx, db.TransferQueuedSquadLeaderRunsParams{
				WorkspaceID: wsID, SquadID: squadID, AgentID: leader.ID, UpdatedAt: now,
			})
			if err != nil {
				return fmt.Errorf("transfer queued squad leader runs: %w", err)
			}
		}
		row, err = q.ArchiveSquad(ctx, db.ArchiveSquadParams{WorkspaceID: wsID, ID: id, ArchivedAt: pgconv.Timestamptz(now)})
		if err != nil {
			return squadWriteError("archive squad", err)
		}
		members, err := listSquadMembers(ctx, q, wsID, []uuid.UUID{id})
		if err != nil {
			return err
		}
		result.Squad = squadResponse(row, members)
		if s.publisher != nil && len(issueIDs) > 0 {
			snapshots, err = issueEventSnapshots(ctx, q, wsID, issueIDs)
		}
		return err
	})
	if err != nil {
		return SquadArchiveResult{}, err
	}
	for _, parent := range issueIDs {
		s.Runs.reconcileParent(ctx, wsID, parent, actor)
	}
	s.publish(wsID, actor, EventSquadChanged, id)
	for _, id := range issueTypes {
		s.publish(wsID, actor, EventIssueTypeChanged, id)
	}
	if result.TransferredWorkflowSteps > 0 {
		s.publish(wsID, actor, EventWorkflowChanged, nil)
	}
	for _, issue := range snapshots {
		s.publish(wsID, actor, EventIssueUpdated, issue)
		s.publish(wsID, actor, EventActivityCreated, issue.ID)
	}
	s.publishSquadCancellations(actor, cancelled)
	if s.Runs != nil {
		for _, run := range transferred {
			s.Runs.publishRun(actor, run)
		}
	}
	return result, nil
}

func transferSquadWorkflowSteps(ctx context.Context, q *db.Queries, workflow db.Workflow, squad db.Squad, active bool, now time.Time) (int64, error) {
	var count int64
	var err error
	if active {
		count, err = q.TransferWorkflowStepSquadToAgent(ctx, db.TransferWorkflowStepSquadToAgentParams{
			WorkspaceID: squad.WorkspaceID, WorkflowID: workflow.ID, SquadID: pgconv.UUID(squad.ID), AgentID: pgconv.UUID(squad.LeaderAgentID),
		})
	} else {
		count, err = q.ClearWorkflowStepSquad(ctx, db.ClearWorkflowStepSquadParams{
			WorkspaceID: squad.WorkspaceID, WorkflowID: workflow.ID, SquadID: pgconv.UUID(squad.ID),
		})
	}
	if err != nil {
		return 0, fmt.Errorf("transfer squad workflow steps: %w", err)
	}
	if count > 0 {
		_, err = q.UpdateWorkflow(ctx, db.UpdateWorkflowParams{
			WorkspaceID: squad.WorkspaceID, ID: workflow.ID, Name: workflow.Name, Description: workflow.Description, UpdatedAt: now,
		})
		if err != nil {
			return 0, fmt.Errorf("update workflow after squad archive: %w", err)
		}
	}
	return count, nil
}

func transferSquadIssues(ctx context.Context, q *db.Queries, squad db.Squad, issues []db.Issue, actor Actor, active bool, now time.Time) ([]uuid.UUID, error) {
	if len(issues) == 0 {
		return nil, nil
	}
	ids := make([]uuid.UUID, 0, len(issues))
	var assignee *activityPerson
	if active {
		assignee = &activityPerson{Type: ActorAgent, ID: squad.LeaderAgentID}
	}
	for _, issue := range issues {
		var err error
		if active {
			_, err = q.TransferIssueSquadToAgent(ctx, db.TransferIssueSquadToAgentParams{
				WorkspaceID: squad.WorkspaceID, ID: issue.ID, SquadID: pgconv.UUID(squad.ID), AgentID: pgconv.UUID(squad.LeaderAgentID), UpdatedAt: now,
			})
		} else {
			_, err = q.ClearIssueSquadAssignee(ctx, db.ClearIssueSquadAssigneeParams{
				WorkspaceID: squad.WorkspaceID, ID: issue.ID, SquadID: pgconv.UUID(squad.ID), UpdatedAt: now,
			})
		}
		if err != nil {
			return nil, fmt.Errorf("transfer squad issue: %w", err)
		}
		ids = append(ids, issue.ID)
	}
	changes, err := json.Marshal([]IssueActivityChange{{Action: "assignee_changed", Details: struct {
		activityDifference[*activityPerson]
		Reason IssueActivityReason `json:"reason"`
	}{
		activityDifference: activityDifference[*activityPerson]{From: &activityPerson{Type: ActorSquad, ID: squad.ID}, To: assignee},
		Reason:             IssueActivityReasonSquadArchived,
	}}})
	if err != nil {
		return nil, fmt.Errorf("encode squad archive activity: %w", err)
	}
	if err := q.InsertIssueActivities(ctx, db.InsertIssueActivitiesParams{
		WorkspaceID: squad.WorkspaceID, IssueIds: ids, ActorID: actor.ID, ActorType: actor.Type, Changes: changes, CreatedAt: now,
	}); err != nil {
		return nil, fmt.Errorf("record squad archive activities: %w", err)
	}
	return ids, nil
}

func lockSquadForWrite(ctx context.Context, q *db.Queries, wsID, id uuid.UUID) (db.Squad, error) {
	rows, err := q.LockSquadsForWrite(ctx, db.LockSquadsForWriteParams{WorkspaceID: wsID, Ids: []uuid.UUID{id}})
	if err != nil {
		return db.Squad{}, fmt.Errorf("lock squad: %w", err)
	}
	if len(rows) == 0 {
		return db.Squad{}, ErrSquadNotFound
	}
	if rows[0].ArchivedAt.Valid {
		return db.Squad{}, ErrSquadAlreadyArchived
	}
	return rows[0], nil
}

func lockQueuedSquadRuns(ctx context.Context, q *db.Queries, wsID, id uuid.UUID) ([]db.Run, error) {
	rows, err := q.LockQueuedSquadRuns(ctx, db.LockQueuedSquadRunsParams{WorkspaceID: wsID, SquadID: pgconv.UUID(id)})
	if err != nil {
		return nil, fmt.Errorf("lock queued squad runs: %w", err)
	}
	return rows, nil
}

func cancelQueuedSquadRuns(ctx context.Context, q *db.Queries, wsID, id uuid.UUID, ids []uuid.UUID, reason string, now time.Time) ([]archivedRun, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := q.CancelQueuedSquadRuns(ctx, db.CancelQueuedSquadRunsParams{
		WorkspaceID: wsID, SquadID: pgconv.UUID(id), Ids: ids, FinishedAt: pgconv.Timestamptz(now),
	})
	if err != nil {
		return nil, fmt.Errorf("cancel queued squad runs: %w", err)
	}
	changes := make([]archivedRun, 0, len(rows))
	byRun := make(map[uuid.UUID]int, len(rows))
	cancelledIDs := make([]uuid.UUID, 0, len(rows))
	for _, row := range rows {
		byRun[row.ID] = len(changes)
		changes = append(changes, archivedRun{run: row})
		cancelledIDs = append(cancelledIDs, row.ID)
	}
	inputs, err := q.TerminalizePendingRunInputs(ctx, db.TerminalizePendingRunInputsParams{
		WorkspaceID: wsID, RunIds: cancelledIDs, Status: "failed", FailureReason: reason, UpdatedAt: now,
	})
	if err != nil {
		return nil, fmt.Errorf("fail cancelled squad run inputs: %w", err)
	}
	for _, input := range inputs {
		change := &changes[byRun[input.RunID]]
		change.inputs = append(change.inputs, input)
	}
	return changes, nil
}

func (s *SquadService) publishSquadCancellations(actor Actor, runs []archivedRun) {
	if s.Runs != nil {
		for _, change := range runs {
			s.Runs.publishCancelled(actor, change.run)
			for _, input := range change.inputs {
				s.Runs.publishRunInput(actor, change.run, input, nil)
			}
		}
	}
}

func squadWriteError(action string, err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrSquadNotFound
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "squads_workspace_active_name" {
		return ErrSquadNameConflict
	}
	return fmt.Errorf("%s: %w", action, err)
}

// Squad field limits, in runes.
const (
	maxSquadNameRunes         = 64
	maxSquadDescriptionRunes  = 500
	maxSquadInstructionsRunes = 32000
	// maxSquadMemberRoleRunes bounds the free-text role a member plays in the
	// squad; it is shown to every collaborating agent in its run brief.
	maxSquadMemberRoleRunes = 500
)

func applySquadInput(row *db.Squad, in SquadInput) error {
	if in.Name != nil {
		name, err := validateName(*in.Name, "name", maxSquadNameRunes)
		if err != nil {
			return err
		}
		row.Name = name
	}
	for _, field := range []struct {
		name  string
		dst   *string
		value *string
		limit int
	}{{"description", &row.Description, in.Description, maxSquadDescriptionRunes}, {"instructions", &row.Instructions, in.Instructions, maxSquadInstructionsRunes}} {
		if field.value == nil {
			continue
		}
		if utf8.RuneCountInString(*field.value) > field.limit || strings.ContainsRune(*field.value, 0) {
			return ErrValidation{Field: field.name, Message: fmt.Sprintf("%s must be at most %d characters and contain no null characters", field.name, field.limit)}
		}
		*field.dst = *field.value
	}
	if in.Mode != nil {
		switch *in.Mode {
		case "leader_dispatch", "direct_handoff", "parallel_review", "maker_checker":
			row.Mode = *in.Mode
		default:
			return ErrValidation{Field: "mode", Message: "mode must be leader_dispatch, direct_handoff, parallel_review or maker_checker"}
		}
	}
	if in.LeaderAgentID != nil {
		row.LeaderAgentID = *in.LeaderAgentID
	}
	if row.LeaderAgentID == uuid.Nil {
		return ErrValidation{Field: "leader_agent_id", Message: "leader agent is required"}
	}
	return nil
}

type squadMemberKey struct {
	memberType string
	id         uuid.UUID
}

func squadRoster(input *[]SquadMemberInput, previous []db.SquadMember, oldLeader, leader uuid.UUID) ([]SquadMemberInput, error) {
	var members []SquadMemberInput
	if input != nil {
		members = slices.Clone(*input)
	} else {
		for _, member := range previous {
			members = append(members, SquadMemberInput{MemberType: member.MemberType, MemberID: member.MemberID, Role: member.Role})
		}
	}
	seen := make(map[squadMemberKey]bool, len(members))
	for _, member := range members {
		if !ValidActorType(member.MemberType) || member.MemberID == uuid.Nil {
			return nil, ErrValidation{Field: "members", Message: "each member requires a valid member type and ID"}
		}
		if utf8.RuneCountInString(member.Role) > maxSquadMemberRoleRunes || strings.ContainsRune(member.Role, 0) {
			return nil, ErrValidation{Field: "members", Message: fmt.Sprintf("member role must be at most %d characters and contain no null characters", maxSquadMemberRoleRunes)}
		}
		key := squadMemberKey{member.MemberType, member.MemberID}
		if seen[key] {
			return nil, ErrValidation{Field: "members", Message: "duplicate squad member"}
		}
		seen[key] = true
	}
	if !seen[squadMemberKey{ActorAgent, leader}] {
		if input != nil && oldLeader == leader {
			return nil, ErrValidation{Field: "members", Message: "removing the leader requires a replacement leader"}
		}
		members = append(members, SquadMemberInput{MemberType: ActorAgent, MemberID: leader})
	}
	return members, nil
}

func squadRemovedAgents(previous []db.SquadMember, members []SquadMemberInput, oldLeader uuid.UUID) []uuid.UUID {
	retained := make(map[uuid.UUID]bool, len(members))
	for _, member := range members {
		if member.MemberType == ActorAgent {
			retained[member.MemberID] = true
		}
	}
	var removed []uuid.UUID
	if oldLeader != uuid.Nil && !retained[oldLeader] {
		removed = append(removed, oldLeader)
	}
	for _, member := range previous {
		if member.MemberType == ActorAgent && !retained[member.MemberID] && !slices.Contains(removed, member.MemberID) {
			removed = append(removed, member.MemberID)
		}
	}
	return removed
}

func lockSquadRoster(ctx context.Context, q *db.Queries, wsID, leader uuid.UUID, members []SquadMemberInput, affected []uuid.UUID) error {
	ids := append([]uuid.UUID{leader}, affected...)
	for _, member := range members {
		if member.MemberType == ActorAgent {
			ids = append(ids, member.MemberID)
			continue
		}
		valid, err := isIssueMember(ctx, q, wsID, member.MemberID)
		if err != nil {
			return err
		}
		if !valid {
			return ErrValidation{Field: "members", Message: "member must belong to this workspace"}
		}
	}
	active, err := q.LockActiveWorkspaceAgents(ctx, db.LockActiveWorkspaceAgentsParams{WorkspaceID: wsID, Ids: ids})
	if err != nil {
		return fmt.Errorf("lock squad agents: %w", err)
	}
	if !slices.Contains(active, leader) {
		return ErrValidation{Field: "leader_agent_id", Message: "leader must be an active agent in this workspace"}
	}
	for _, member := range members {
		if member.MemberType == ActorAgent && !slices.Contains(active, member.MemberID) {
			return ErrValidation{Field: "members", Message: "agent must be active in this workspace"}
		}
	}
	return nil
}

func listSquadMembers(ctx context.Context, q *db.Queries, wsID uuid.UUID, ids []uuid.UUID) ([]db.SquadMember, error) {
	rows, err := q.ListSquadMembers(ctx, db.ListSquadMembersParams{WorkspaceID: wsID, SquadIds: ids})
	if err != nil {
		return nil, fmt.Errorf("list squad members: %w", err)
	}
	return rows, nil
}

func saveSquadRoster(ctx context.Context, q *db.Queries, squad db.Squad, members []SquadMemberInput, previous []db.SquadMember, now time.Time) ([]db.SquadMember, error) {
	created := make(map[squadMemberKey]time.Time, len(previous))
	for _, member := range previous {
		created[squadMemberKey{member.MemberType, member.MemberID}] = member.CreatedAt
	}
	if len(previous) > 0 {
		if err := q.DeleteSquadMembers(ctx, db.DeleteSquadMembersParams{WorkspaceID: squad.WorkspaceID, SquadID: squad.ID}); err != nil {
			return nil, fmt.Errorf("replace squad roster: %w", err)
		}
	}
	for i, member := range members {
		at, exists := created[squadMemberKey{member.MemberType, member.MemberID}]
		if !exists {
			at = now
		}
		if err := q.UpsertSquadMember(ctx, db.UpsertSquadMemberParams{
			WorkspaceID: squad.WorkspaceID, SquadID: squad.ID, MemberType: member.MemberType,
			MemberID: member.MemberID, Role: member.Role, Position: int32(i), CreatedAt: at,
		}); err != nil {
			return nil, fmt.Errorf("save squad member: %w", err)
		}
	}
	return listSquadMembers(ctx, q, squad.WorkspaceID, []uuid.UUID{squad.ID})
}

func squadResponse(row db.Squad, members []db.SquadMember) SquadResponse {
	out := SquadResponse{
		ID: row.ID, WorkspaceID: row.WorkspaceID, Name: row.Name, Description: row.Description,
		Instructions: row.Instructions, Mode: row.Mode, LeaderAgentID: row.LeaderAgentID,
		CreatedBy: row.CreatedBy, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
		Members: make([]SquadMemberResponse, 0, len(members)),
	}
	out.ArchivedAt = pgconv.PtrTimestamptz(row.ArchivedAt)
	for _, member := range members {
		out.Members = append(out.Members, SquadMemberResponse{
			MemberType: member.MemberType, MemberID: member.MemberID, Role: member.Role, Position: member.Position,
			IsLeader: member.MemberType == ActorAgent && member.MemberID == row.LeaderAgentID, CreatedAt: member.CreatedAt,
		})
	}
	return out
}
