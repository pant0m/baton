package service

import (
	"context"
	"errors"
	"fmt"
	"reflect"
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
)

const defaultWorkflowName = "Default"

var (
	ErrWorkflowNotFound = errors.New("workflow not found")
	ErrDefaultWorkflow  = errors.New("default workflow name and steps are fixed and it cannot be deleted")
	ErrWorkflowInUse    = errors.New("workflow is in use by a project or issue type")
	ErrNotSupportedYet  = errors.New("squad handlers are not supported yet")
)

type StepUsage struct {
	StatusKey  string
	IssueCount int
}

type ErrStepsInUse struct {
	Statuses []StepUsage
}

func (ErrStepsInUse) Error() string { return "workflow steps are in use by issues" }

type WorkflowUsage struct {
	IssuesOnStep  func(ctx context.Context, tx pgx.Tx, workspaceID, workflowID uuid.UUID, statusKey string) (int, error)
	UsedByProject func(ctx context.Context, tx pgx.Tx, workspaceID, workflowID uuid.UUID) (bool, error)
}

type WorkflowInput struct {
	Name, Description string
	Steps             []Step
	Remap             map[string]string
}

type Workflow struct {
	ID                   uuid.UUID
	Name, Description    string
	IsDefault            bool
	CreatedBy            *uuid.UUID
	CreatedAt, UpdatedAt time.Time
	Steps                []Step
}

type WorkflowService struct {
	eventSource
	pool     *pgxpool.Pool
	queries  *db.Queries
	now      func() time.Time
	statuses *StatusService
	usage    WorkflowUsage
	Runs     *RunService
}

func NewWorkflowService(pool *pgxpool.Pool, queries *db.Queries, now func() time.Time, statuses *StatusService, usage WorkflowUsage) *WorkflowService {
	if usage.IssuesOnStep == nil {
		usage.IssuesOnStep = func(ctx context.Context, tx pgx.Tx, wsID, id uuid.UUID, key string) (int, error) {
			count, err := queries.WithTx(tx).CountIssuesOnWorkflowStep(ctx, db.CountIssuesOnWorkflowStepParams{
				WorkspaceID: wsID, WorkflowID: id, StatusKey: key,
			})
			return int(count), err
		}
	}
	if usage.UsedByProject == nil {
		usage.UsedByProject = func(ctx context.Context, tx pgx.Tx, wsID, id uuid.UUID) (bool, error) {
			return queries.WithTx(tx).IsWorkflowUsedByProject(ctx, db.IsWorkflowUsedByProjectParams{
				WorkspaceID: wsID, WorkflowID: pgconv.UUID(id),
			})
		}
	}
	return &WorkflowService{pool: pool, queries: queries, now: now, statuses: statuses, usage: usage, Runs: NewRunService(pool, queries, now)}
}

func (s *WorkflowService) List(ctx context.Context, wsID uuid.UUID) ([]Workflow, error) {
	return s.read(ctx, db.ListWorkflowsParams{WorkspaceID: wsID})
}

func (s *WorkflowService) Get(ctx context.Context, wsID, id uuid.UUID) (Workflow, error) {
	rows, err := s.read(ctx, db.ListWorkflowsParams{WorkspaceID: wsID, WorkflowID: pgconv.UUID(id)})
	if err != nil {
		return Workflow{}, err
	}
	if len(rows) == 0 {
		return Workflow{}, ErrWorkflowNotFound
	}
	return rows[0], nil
}

func (s *WorkflowService) StepsFor(ctx context.Context, wsID, workflowID uuid.UUID) ([]Step, error) {
	workflow, err := s.Get(ctx, wsID, workflowID)
	return workflow.Steps, err
}

func (s *WorkflowService) DefaultID(ctx context.Context, wsID uuid.UUID) (uuid.UUID, error) {
	return defaultWorkflowID(ctx, s.queries, wsID)
}

func defaultWorkflowID(ctx context.Context, q *db.Queries, wsID uuid.UUID) (uuid.UUID, error) {
	id, err := q.GetDefaultWorkflowID(ctx, wsID)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, ErrWorkflowNotFound
	}
	if err != nil {
		return uuid.Nil, fmt.Errorf("find default workflow: %w", err)
	}
	return id, nil
}

func (s *WorkflowService) read(ctx context.Context, params db.ListWorkflowsParams) ([]Workflow, error) {
	var workflows []Workflow
	// Metadata and steps must come from the same snapshot during replacement.
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		rows, err := q.ListWorkflows(ctx, params)
		if err != nil {
			return fmt.Errorf("list workflows: %w", err)
		}
		ids := make([]uuid.UUID, 0, len(rows))
		for _, row := range rows {
			ids = append(ids, row.ID)
		}
		steps, err := loadWorkflowSteps(ctx, q, params.WorkspaceID, ids)
		if err != nil {
			return err
		}
		workflows = make([]Workflow, 0, len(rows))
		for _, row := range rows {
			workflows = append(workflows, toWorkflow(row, steps[row.ID]))
		}
		return nil
	})
	return workflows, err
}

func (s *WorkflowService) Create(ctx context.Context, wsID, actor uuid.UUID, in WorkflowInput) (Workflow, error) {
	name, err := validateWorkflowInput(in, false, nil)
	if err != nil {
		return Workflow{}, err
	}
	var workflow Workflow
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if _, err := q.LockWorkspaceForWrite(ctx, wsID); err != nil {
			return fmt.Errorf("lock workspace for workflow create: %w", err)
		}
		steps, err := s.prepareSteps(ctx, tx, q, wsID, in.Steps, nil)
		if err != nil {
			return err
		}
		row, err := q.CreateWorkflow(ctx, db.CreateWorkflowParams{
			WorkspaceID: wsID, Name: name, Description: in.Description,
			CreatedBy: pgconv.UUID(actor), CreatedAt: s.now(),
		})
		if err != nil {
			return workflowWriteError("create workflow", err)
		}
		if err := lockWorkflowHandlers(ctx, q, wsID, in.Steps, nil); err != nil {
			return err
		}
		if err := insertWorkflowSteps(ctx, q, wsID, row.ID, steps); err != nil {
			return err
		}
		workflow = toWorkflow(row, steps)
		return nil
	})
	if err != nil {
		return Workflow{}, err
	}
	s.publish(wsID, Actor{Type: ActorMember, ID: actor}, EventWorkflowChanged, nil)
	return workflow, nil
}

func (s *WorkflowService) Update(ctx context.Context, wsID, id uuid.UUID, in WorkflowInput) (Workflow, error) {
	result, err := s.UpdateWithRemap(ctx, wsID, id, in)
	return result.Workflow, err
}

type WorkflowUpdateResult struct {
	Workflow Workflow
}

func (s *WorkflowService) UpdateWithRemap(ctx context.Context, wsID, id uuid.UUID, in WorkflowInput) (WorkflowUpdateResult, error) {
	var result WorkflowUpdateResult
	var moves workflowIssueMoves
	var changed bool
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		// Serialize step replacement with issue writes that use this workflow.
		if _, err := q.LockWorkspaceForWrite(ctx, wsID); err != nil {
			return fmt.Errorf("lock workspace for workflow update: %w", err)
		}
		// The built-in Default workflow name/steps are fixed; read it before
		// locking statuses so the workflow row can be locked after status locks.
		rows, err := q.ListWorkflows(ctx, db.ListWorkflowsParams{
			WorkspaceID: wsID, WorkflowID: pgconv.UUID(id),
		})
		if err != nil {
			return fmt.Errorf("find workflow for update: %w", err)
		}
		if len(rows) == 0 {
			return ErrWorkflowNotFound
		}
		isBuiltinDefault := rows[0].Name == defaultWorkflowName
		if isBuiltinDefault && strings.TrimSpace(in.Name) != defaultWorkflowName {
			return ErrDefaultWorkflow
		}
		current, err := loadWorkflowSteps(ctx, q, wsID, []uuid.UUID{id})
		if err != nil {
			return err
		}
		steps := current[id]
		name, err := validateWorkflowInput(in, isBuiltinDefault, steps)
		if err != nil {
			return err
		}
		var replacement []Step
		if !isBuiltinDefault {
			replacement, err = s.prepareSteps(ctx, tx, q, wsID, in.Steps, steps)
			if err != nil {
				return err
			}
		}
		locked, err := lockWorkflow(ctx, q, wsID, id)
		if err != nil {
			return err
		}
		sameSteps := isBuiltinDefault || reflect.DeepEqual(steps, replacement)
		now := s.now()
		if isBuiltinDefault {
			if !slices.EqualFunc(steps, in.Steps, sameDefaultStep) {
				return ErrDefaultWorkflow
			}
		} else if !sameSteps {
			required, err := s.removedStepUsage(ctx, tx, wsID, id, steps, replacement)
			if err != nil {
				return err
			}
			applicable, err := validateWorkflowRemap(required, replacement, in.Remap)
			if err != nil {
				return err
			}
			if len(applicable) > 0 || slices.ContainsFunc(steps, func(v Step) bool { return v.RequiresReview }) || slices.ContainsFunc(replacement, func(v Step) bool { return v.RequiresReview }) {
				_, err := q.LockProjectsUsingWorkflow(ctx, db.LockProjectsUsingWorkflowParams{
					WorkspaceID: wsID, WorkflowID: pgconv.UUID(id),
				})
				if err != nil {
					return fmt.Errorf("lock projects for workflow step removal: %w", err)
				}
				scope := workflowIssueScope{workflowID: pgconv.UUID(id)}
				if err := applyReviewMigration(ctx, q, wsID, scope, steps, replacement, id, id, applicable, now); err != nil {
					return err
				}
				if err := sortRemapSources(ctx, q, wsID, required); err != nil {
					return err
				}
				moves, err = moveWorkflowIssues(ctx, q, wsID, scope, required, applicable, now, IssueActivityReasonWorkflowStepRemoved, nil, nil)
				if err != nil {
					return err
				}
			}
			if err := lockWorkflowHandlers(ctx, q, wsID, in.Steps, steps); err != nil {
				return err
			}
			if err := deleteWorkflowSteps(ctx, q, wsID, id); err != nil {
				return err
			}
			if err := insertWorkflowSteps(ctx, q, wsID, id, replacement); err != nil {
				return err
			}
			steps = replacement
		}
		changed = !sameSteps || name != locked.Name || in.Description != locked.Description
		if !changed {
			result.Workflow = toWorkflow(locked, steps)
			return nil
		}
		row, err := q.UpdateWorkflow(ctx, db.UpdateWorkflowParams{
			WorkspaceID: wsID, ID: id, Name: name, Description: in.Description, UpdatedAt: now,
		})
		if err != nil {
			return workflowWriteError("update workflow", err)
		}
		result.Workflow = toWorkflow(row, steps)
		return nil
	})
	if err != nil {
		return WorkflowUpdateResult{}, err
	}
	if changed {
		actor, _ := ActorFromContext(ctx)
		s.publish(wsID, actor, EventWorkflowChanged, nil)
		updates := s.readIssueEventSnapshots(ctx, s.pool, s.queries, wsID, moves.ids)
		s.publishBulkIssues(wsID, actor, moves.positions, updates)
		s.Runs.checkChangedIssueDependencies(ctx, wsID, actor, moves.ids)
		moves.reconcileParents(ctx, s.Runs, wsID, actor)
	}
	return result, nil
}

func (s *WorkflowService) SetDefault(ctx context.Context, wsID, id uuid.UUID) (Workflow, error) {
	var workflow Workflow
	var changed bool
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if _, err := q.LockWorkspaceForWrite(ctx, wsID); err != nil {
			return fmt.Errorf("lock workspace for workflow set default: %w", err)
		}
		row, err := lockWorkflow(ctx, q, wsID, id)
		if err != nil {
			return err
		}
		if !row.IsDefault {
			now := s.now()
			if err := q.ClearDefaultWorkflow(ctx, db.ClearDefaultWorkflowParams{WorkspaceID: wsID, UpdatedAt: now}); err != nil {
				return fmt.Errorf("clear previous default workflow: %w", err)
			}
			row, err = q.SetWorkflowDefault(ctx, db.SetWorkflowDefaultParams{WorkspaceID: wsID, ID: id, UpdatedAt: now})
			if err != nil {
				return fmt.Errorf("set default workflow: %w", err)
			}
			changed = true
		}
		steps, err := loadWorkflowSteps(ctx, q, wsID, []uuid.UUID{id})
		if err != nil {
			return err
		}
		workflow = toWorkflow(row, steps[id])
		return nil
	})
	if err != nil {
		return Workflow{}, err
	}
	if changed {
		s.publishByContext(ctx, wsID, EventWorkflowChanged, nil)
	}
	return workflow, nil
}

func (s *WorkflowService) Delete(ctx context.Context, wsID, id uuid.UUID) error {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if _, err := q.LockWorkspaceForWrite(ctx, wsID); err != nil {
			return fmt.Errorf("lock workspace for workflow delete: %w", err)
		}
		row, err := lockWorkflow(ctx, q, wsID, id)
		if err != nil {
			return err
		}
		if row.IsDefault || row.Name == defaultWorkflowName {
			return ErrDefaultWorkflow
		}
		used, err := s.usage.UsedByProject(ctx, tx, wsID, id)
		if err != nil {
			return fmt.Errorf("check workflow usage: %w", err)
		}
		if used {
			return ErrWorkflowInUse
		}
		if err := deleteWorkflowSteps(ctx, q, wsID, id); err != nil {
			return err
		}
		if err := q.DeleteWorkflow(ctx, db.DeleteWorkflowParams{
			WorkspaceID: wsID, ID: id, DeletedAt: pgconv.Timestamptz(s.now()),
		}); err != nil {
			return fmt.Errorf("delete workflow: %w", err)
		}
		return nil
	})
	if err == nil {
		s.publishByContext(ctx, wsID, EventWorkflowChanged, nil)
	}
	return err
}

func (s *WorkflowService) prepareSteps(ctx context.Context, tx pgx.Tx, q *db.Queries, wsID uuid.UUID, input, previous []Step) ([]Step, error) {
	steps := slices.Clone(input)
	// Acquire status locks in the same order as the status library's bulk reorder.
	indices := make([]int, len(steps))
	for i := range steps {
		indices[i] = i
	}
	slices.SortFunc(indices, func(i, j int) int { return strings.Compare(steps[i].StatusKey, steps[j].StatusKey) })
	for _, i := range indices {
		step := &steps[i]
		status, err := s.statuses.LockForUse(ctx, tx, wsID, step.StatusKey)
		if errors.Is(err, ErrStatusNotFound) {
			return nil, stepValidation(i, "status_key", fmt.Sprintf("status %q must be active in this workspace", step.StatusKey))
		}
		if err != nil {
			return nil, err
		}
		step.Category = status.Category
		if step.Handler.Type == ActorMember && (step.RequiresReview || !unchangedStepHandler(*step, previous)) {
			_, err := q.GetMember(ctx, db.GetMemberParams{WorkspaceID: wsID, UserID: *step.Handler.ID})
			if errors.Is(err, pgx.ErrNoRows) {
				return nil, stepValidation(i, "handler_id", "handler must be a member of this workspace")
			}
			if err != nil {
				return nil, fmt.Errorf("validate workflow handoff member: %w", err)
			}
		}
	}
	steps = NormalizeSteps(steps)
	for i, step := range steps {
		if !step.RequiresReview {
			continue
		}
		next := step.NextStatusKey
		if next == nil {
			value, ok := defaultNextAt(steps, i)
			if ok {
				next = &value
			}
		}
		if next == nil || !slices.ContainsFunc(steps[i+1:], func(s Step) bool { return s.StatusKey == *next && s.Category != "closed" && s.StatusKey != "blocked" }) {
			return nil, stepValidation(i, "next_status_key", "review must advance to a later step")
		}
		if !slices.ContainsFunc(steps[:i], func(s Step) bool {
			return reviewReturnTarget(s) && (step.BackStatusKey == nil || *step.BackStatusKey == s.StatusKey)
		}) {
			return nil, stepValidation(i, "back_status_key", "review needs an earlier work step for returned deliveries")
		}
		for _, skipped := range steps[i+1:] {
			if skipped.StatusKey == *next {
				break
			}
			if skipped.RequiresReview {
				return nil, stepValidation(i, "next_status_key", "approval cannot skip another review")
			}
		}
	}
	return steps, nil
}

func lockWorkflowHandlers(ctx context.Context, q *db.Queries, wsID uuid.UUID, input, previous []Step) error {
	var squadIDs []uuid.UUID
	var agentIDs []uuid.UUID
	var agentIndices []int
	var squadIndices []int
	for i, step := range input {
		if unchangedStepHandler(step, previous) {
			continue
		}
		switch step.Handler.Type {
		case ActorSquad:
			squadIDs = append(squadIDs, *step.Handler.ID)
			squadIndices = append(squadIndices, i)
		case ActorAgent:
			agentIDs = append(agentIDs, *step.Handler.ID)
			agentIndices = append(agentIndices, i)
		}
	}
	if len(squadIDs) > 0 {
		squads, err := q.LockActiveSquadsForUse(ctx, db.LockActiveSquadsForUseParams{WorkspaceID: wsID, Ids: squadIDs})
		if err != nil {
			return fmt.Errorf("lock workflow squads: %w", err)
		}
		leaders := make(map[uuid.UUID]uuid.UUID, len(squads))
		for _, squad := range squads {
			leaders[squad.ID] = squad.LeaderAgentID
		}
		for i, id := range squadIDs {
			leader, ok := leaders[id]
			if !ok {
				return stepValidation(squadIndices[i], "handler_id", "handler must be an active squad in this workspace")
			}
			agentIDs = append(agentIDs, leader)
			agentIndices = append(agentIndices, squadIndices[i])
		}
	}
	if len(agentIDs) == 0 {
		return nil
	}
	active, err := q.LockActiveAgentsForUse(ctx, db.LockActiveAgentsForUseParams{WorkspaceID: wsID, Ids: agentIDs})
	if err != nil {
		return fmt.Errorf("validate workflow agents: %w", err)
	}
	for i, id := range agentIDs {
		if !slices.Contains(active, id) {
			index := agentIndices[i]
			if input[index].Handler.Type == ActorSquad {
				return stepValidation(index, "handler_id", "squad leader must be an active agent in this workspace")
			}
			return stepValidation(index, "handler_id", "handler must be an active agent in this workspace")
		}
	}
	return nil
}

func (s *WorkflowService) removedStepUsage(ctx context.Context, tx pgx.Tx, wsID, id uuid.UUID, before, after []Step) ([]StepUsage, error) {
	var required []StepUsage
	for _, step := range before {
		if _, remains := findIssueStep(after, step.StatusKey); remains {
			continue
		}
		count, err := s.usage.IssuesOnStep(ctx, tx, wsID, id, step.StatusKey)
		if err != nil {
			return nil, fmt.Errorf("count issues on workflow step: %w", err)
		}
		if count > 0 {
			required = append(required, StepUsage{StatusKey: step.StatusKey, IssueCount: count})
		}
	}
	return required, nil
}

func sameDefaultStep(current, requested Step) bool {
	return current.StatusKey == requested.StatusKey && requested.Handler.Type == "none" &&
		!requested.RequiresReview &&
		requested.Handler.ID == nil && requested.Instructions == "" &&
		requested.NextStatusKey == nil && requested.BackStatusKey == nil
}

func validateWorkflowInput(in WorkflowInput, isDefault bool, previous []Step) (string, error) {
	if count := utf8.RuneCountInString(strings.TrimSpace(in.Name)); count < 1 || count > 64 {
		return "", ErrValidation{Field: "name", Message: "name must be 1 to 64 characters"}
	}
	name, err := validateDisplayName(in.Name)
	if err != nil {
		return "", err
	}
	if !isDefault && strings.EqualFold(name, defaultWorkflowName) {
		return "", ErrValidation{Field: "name", Message: "Default is a reserved workflow name"}
	}
	if utf8.RuneCountInString(in.Description) > 256 || strings.ContainsRune(in.Description, 0) {
		return "", ErrValidation{Field: "description", Message: "description must be at most 256 characters and contain no null characters"}
	}
	if isDefault {
		return name, validateStepKeys(in.Steps)
	}
	return name, validateSteps(in.Steps, previous)
}

func lockWorkflow(ctx context.Context, q *db.Queries, wsID, id uuid.UUID) (db.Workflow, error) {
	row, err := q.LockWorkflowForWrite(ctx, db.LockWorkflowForWriteParams{WorkspaceID: wsID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return db.Workflow{}, ErrWorkflowNotFound
	}
	if err != nil {
		return db.Workflow{}, fmt.Errorf("lock workflow: %w", err)
	}
	return row, nil
}

func workflowWriteError(action string, err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "workflows_workspace_active_name" {
		return ErrValidation{Field: "name", Message: "workflow name is already in use"}
	}
	return fmt.Errorf("%s: %w", action, err)
}

func deleteWorkflowSteps(ctx context.Context, q *db.Queries, wsID, id uuid.UUID) error {
	if err := q.DeleteWorkflowSteps(ctx, db.DeleteWorkflowStepsParams{WorkspaceID: wsID, WorkflowID: id}); err != nil {
		return fmt.Errorf("delete workflow steps: %w", err)
	}
	return nil
}

func insertWorkflowSteps(ctx context.Context, q *db.Queries, wsID, id uuid.UUID, steps []Step) error {
	for _, step := range steps {
		err := q.CreateWorkflowStep(ctx, db.CreateWorkflowStepParams{
			WorkspaceID: wsID, WorkflowID: id, StatusKey: step.StatusKey, Position: step.Position,
			HandlerType: step.Handler.Type, HandlerID: pgconv.UUIDPtr(step.Handler.ID), Instructions: step.Instructions,
			RequiresReview: step.RequiresReview,
			NextStatusKey:  pgconv.TextPtr(step.NextStatusKey), BackStatusKey: pgconv.TextPtr(step.BackStatusKey),
		})
		if err != nil {
			return fmt.Errorf("insert workflow step %q: %w", step.StatusKey, err)
		}
	}
	return nil
}

func loadWorkflowSteps(ctx context.Context, q *db.Queries, wsID uuid.UUID, ids []uuid.UUID) (map[uuid.UUID][]Step, error) {
	rows, err := q.ListWorkflowSteps(ctx, db.ListWorkflowStepsParams{WorkspaceID: wsID, WorkflowIds: ids})
	if err != nil {
		return nil, fmt.Errorf("list workflow steps: %w", err)
	}
	steps := make(map[uuid.UUID][]Step, len(ids))
	for _, row := range rows {
		v := row.WorkflowStep
		step := Step{
			StatusKey: v.StatusKey, Position: v.Position, Category: row.Category, Instructions: v.Instructions,
			RequiresReview: v.RequiresReview,
			Handler:        StepHandler{Type: v.HandlerType, ID: pgconv.PtrUUID(v.HandlerID)},
		}
		step.NextStatusKey = pgconv.PtrText(v.NextStatusKey)
		step.BackStatusKey = pgconv.PtrText(v.BackStatusKey)
		steps[v.WorkflowID] = append(steps[v.WorkflowID], step)
	}
	return steps, nil
}

func resolveStepNext(steps []Step) {
	for i := range steps {
		step := &steps[i]
		step.EffectiveNextStatusKey = step.NextStatusKey
		if step.NextStatusKey == nil {
			if next, ok := defaultNextAt(steps, i); ok {
				step.EffectiveNextStatusKey = &next
			}
		}
	}
}

func toWorkflow(row db.Workflow, steps []Step) Workflow {
	resolveStepNext(steps)
	return Workflow{
		ID: row.ID, Name: row.Name, Description: row.Description, IsDefault: row.IsDefault,
		CreatedBy: pgconv.PtrUUID(row.CreatedBy), CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt, Steps: steps,
	}
}

func seedDefaultWorkflow(ctx context.Context, q *db.Queries, wsID, actor uuid.UUID, now time.Time) error {
	workflow, err := q.CreateWorkflow(ctx, db.CreateWorkflowParams{
		WorkspaceID: wsID, Name: defaultWorkflowName, IsDefault: true,
		CreatedBy: pgconv.UUID(actor), CreatedAt: now,
	})
	if err != nil {
		return fmt.Errorf("create default workflow: %w", err)
	}
	return refreshDefaultSteps(ctx, q, wsID, workflow.ID)
}

func syncDefaultWorkflow(ctx context.Context, q *db.Queries, wsID uuid.UUID, archivedKey string, now time.Time) error {
	id, err := q.TouchDefaultWorkflow(ctx, db.TouchDefaultWorkflowParams{WorkspaceID: wsID, UpdatedAt: now})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("update default workflow timestamp: %w", err)
	}
	if archivedKey != "" {
		if err := q.RemoveDefaultWorkflowStep(ctx, db.RemoveDefaultWorkflowStepParams{
			WorkspaceID: wsID, WorkflowID: id, StatusKey: archivedKey,
		}); err != nil {
			return fmt.Errorf("remove archived default workflow step: %w", err)
		}
	}
	return refreshDefaultSteps(ctx, q, wsID, id)
}

func refreshDefaultSteps(ctx context.Context, q *db.Queries, wsID, id uuid.UUID) error {
	if err := q.RefreshDefaultWorkflowSteps(ctx, db.RefreshDefaultWorkflowStepsParams{WorkspaceID: wsID, WorkflowID: id}); err != nil {
		return fmt.Errorf("refresh default workflow steps: %w", err)
	}
	return nil
}
