package service

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

var ErrProjectWorkflowForbidden = errors.New("only an owner, admin, or the project's member lead may switch its workflow")

type ProjectWorkflowSwitchResult struct {
	Project Project
	Changed bool
}

func (s *WorkflowService) PreviewProjectWorkflow(ctx context.Context, wsID, projectID uuid.UUID, targetID *uuid.UUID) ([]StepUsage, error) {
	var missing []StepUsage
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		project, err := q.GetProject(ctx, db.GetProjectParams{WorkspaceID: wsID, ID: projectID})
		if err != nil {
			return projectLookupError("get project for workflow preview", err)
		}
		if err := ensureProjectVisible(ctx, q, project, ErrProjectNotFound); err != nil {
			return err
		}
		target, err := projectWorkflowTarget(ctx, q, wsID, targetID)
		if err != nil {
			return err
		}
		missing, err = projectWorkflowMissing(ctx, q, wsID, projectID, target)
		if err != nil || project.WorkflowID == target.ID {
			return err
		}
		oldID, err := applicableIssueWorkflowID(ctx, q, wsID, pgconv.UUID(projectID), "")
		if err != nil {
			return err
		}
		oldSteps, err := issueWorkflowSteps(ctx, q, wsID, oldID)
		if err != nil {
			return err
		}
		newSteps, err := loadWorkflowSteps(ctx, q, wsID, []uuid.UUID{target.ID})
		if err != nil {
			return err
		}
		_, err = planReviewMigration(ctx, q, wsID, workflowIssueScope{projectIDs: []uuid.UUID{projectID}}, oldSteps, newSteps[target.ID], oldID, target.ID, nil)
		return err
	})
	return missing, err
}

func (s *WorkflowService) SwitchProjectWorkflow(ctx context.Context, wsID, projectID uuid.UUID, role string, targetID *uuid.UUID, remap map[string]string) (ProjectWorkflowSwitchResult, error) {
	actor, err := ActorFromContext(ctx)
	if err != nil {
		return ProjectWorkflowSwitchResult{}, err
	}
	permissionActorID := actor.ID
	if run, ok := RunPrincipalFrom(ctx); ok && run.ActiveOriginUserID() != uuid.Nil {
		permissionActorID = run.ActiveOriginUserID()
	}
	var result ProjectWorkflowSwitchResult
	var moves workflowIssueMoves
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if _, err := q.LockWorkspaceForWrite(ctx, wsID); err != nil {
			return fmt.Errorf("lock workspace for project workflow switch: %w", err)
		}
		project, err := q.GetProject(ctx, db.GetProjectParams{WorkspaceID: wsID, ID: projectID})
		if err != nil {
			return projectLookupError("get project for workflow switch", err)
		}
		if err := ensureProjectVisible(ctx, q, project, ErrProjectNotFound); err != nil {
			return err
		}
		if !canSwitchWorkflow(project, permissionActorID, role) {
			return ErrProjectWorkflowForbidden
		}
		target, err := projectWorkflowTarget(ctx, q, wsID, targetID)
		if err != nil {
			return err
		}
		sameWorkflow := project.WorkflowID == target.ID
		var missing []StepUsage
		var applicable map[string]string
		if !sameWorkflow {
			missing, err = projectWorkflowMissing(ctx, q, wsID, projectID, target)
			if err != nil {
				return err
			}
			if len(missing) > 0 {
				steps, err := loadWorkflowSteps(ctx, q, wsID, []uuid.UUID{target.ID})
				if err != nil {
					return err
				}
				applicable, err = validateWorkflowRemap(missing, steps[target.ID], remap)
				if err != nil {
					return err
				}
				for _, key := range slices.Sorted(maps.Keys(groupRemapSources(missing, applicable))) {
					if _, err := s.statuses.LockForUse(ctx, tx, wsID, key); err != nil {
						if errors.Is(err, ErrStatusNotFound) {
							return ErrValidation{Field: "remap", Message: fmt.Sprintf("target status %q must be active in this workspace", key)}
						}
						return err
					}
				}
			}
		}
		if _, err := lockWorkflow(ctx, q, wsID, target.ID); err != nil {
			return err
		}
		project, err = lockProject(ctx, q, wsID, projectID)
		if err != nil {
			return err
		}
		// A normal project edit can change the lead without locking the workspace.
		if !canSwitchWorkflow(project, permissionActorID, role) {
			return ErrProjectWorkflowForbidden
		}
		if !sameWorkflow {
			now := s.now()
			oldID, err := applicableIssueWorkflowID(ctx, q, wsID, pgconv.UUID(projectID), "")
			if err != nil {
				return err
			}
			oldSteps, err := issueWorkflowSteps(ctx, q, wsID, oldID)
			if err != nil {
				return err
			}
			targetSteps, err := loadWorkflowSteps(ctx, q, wsID, []uuid.UUID{target.ID})
			if err != nil {
				return err
			}
			if err := applyReviewMigration(ctx, q, wsID, workflowIssueScope{projectIDs: []uuid.UUID{projectID}}, oldSteps, targetSteps[target.ID], oldID, target.ID, applicable, now); err != nil {
				return err
			}
			moves, err = moveWorkflowIssues(ctx, q, wsID, workflowIssueScope{projectIDs: []uuid.UUID{projectID}}, missing, applicable, now, IssueActivityReasonWorkflowSwitch, nil, nil)
			if err != nil {
				return err
			}
			project, err = q.SetProjectWorkflow(ctx, db.SetProjectWorkflowParams{
				WorkspaceID: wsID, ID: projectID, WorkflowID: target.ID, UpdatedAt: now,
			})
			if err != nil {
				return fmt.Errorf("set project workflow: %w", err)
			}
			result.Changed = true
		}
		result.Project, err = loadProjectDetails(ctx, q, project)
		return err
	})
	if err != nil {
		return ProjectWorkflowSwitchResult{}, err
	}
	if result.Changed {
		s.publish(wsID, actor, EventProjectUpdated, result.Project)
		updates := s.readIssueEventSnapshots(ctx, s.pool, s.queries, wsID, moves.ids)
		s.publishBulkIssues(wsID, actor, moves.positions, updates)
		s.Runs.checkChangedIssueDependencies(ctx, wsID, actor, moves.ids)
		moves.reconcileParents(ctx, s.Runs, wsID, actor)
	}
	return result, nil
}

func canSwitchWorkflow(project db.Project, actor uuid.UUID, role string) bool {
	return CanAdministerWorkspace(role) ||
		(project.LeadType.Valid && project.LeadType.String == ActorMember && project.LeadID == pgconv.UUID(actor))
}

func projectWorkflowTarget(ctx context.Context, q *db.Queries, wsID uuid.UUID, targetID *uuid.UUID) (db.Workflow, error) {
	var id uuid.UUID
	if targetID == nil {
		var err error
		id, err = defaultWorkflowID(ctx, q, wsID)
		if err != nil {
			return db.Workflow{}, err
		}
	} else {
		id = *targetID
	}
	rows, err := q.ListWorkflows(ctx, db.ListWorkflowsParams{WorkspaceID: wsID, WorkflowID: pgconv.UUID(id)})
	if err != nil {
		return db.Workflow{}, fmt.Errorf("find target workflow: %w", err)
	}
	if len(rows) == 0 {
		return db.Workflow{}, ErrWorkflowNotFound
	}
	return rows[0], nil
}

func projectWorkflowMissing(ctx context.Context, q *db.Queries, wsID, projectID uuid.UUID, target db.Workflow) ([]StepUsage, error) {
	rows, err := q.ProjectWorkflowMissingStatuses(ctx, db.ProjectWorkflowMissingStatusesParams{
		WorkspaceID: wsID, ProjectID: pgconv.UUID(projectID), WorkflowID: target.ID,
	})
	if err != nil {
		return nil, fmt.Errorf("count statuses missing from project workflow: %w", err)
	}
	missing := make([]StepUsage, 0, len(rows))
	for _, row := range rows {
		missing = append(missing, StepUsage{StatusKey: row.StatusKey, IssueCount: int(row.IssueCount)})
	}
	return missing, sortRemapSources(ctx, q, wsID, missing)
}

func sortRemapSources(ctx context.Context, q *db.Queries, wsID uuid.UUID, sources []StepUsage) error {
	if len(sources) < 2 {
		return nil
	}
	statuses, err := q.ListIssueStatuses(ctx, wsID)
	if err != nil {
		return fmt.Errorf("read status library for workflow remap: %w", err)
	}
	ranks := make(map[string]int, len(statuses))
	for i, status := range statuses {
		ranks[status.Key] = i - len(statuses)
	}
	slices.SortFunc(sources, func(a, b StepUsage) int {
		if order := cmp.Compare(ranks[a.StatusKey], ranks[b.StatusKey]); order != 0 {
			return order
		}
		return cmp.Compare(a.StatusKey, b.StatusKey)
	})
	return nil
}

func validateWorkflowRemap(required []StepUsage, steps []Step, remap map[string]string) (map[string]string, error) {
	var inUse ErrStepsInUse
	applicable := make(map[string]string, len(required))
	for _, source := range required {
		from := source.StatusKey
		to, exists := remap[from]
		if !exists {
			inUse.Statuses = append(inUse.Statuses, source)
			continue
		}
		if _, exists := findIssueStep(steps, to); !exists || from == to {
			return nil, ErrValidation{Field: "remap", Message: fmt.Sprintf("target for %q must be a different step of the resulting workflow", from)}
		}
		applicable[from] = to
	}
	if len(inUse.Statuses) > 0 {
		return nil, inUse
	}
	return applicable, nil
}

func groupRemapSources(sources []StepUsage, remap map[string]string) map[string][]string {
	byTarget := make(map[string][]string)
	for _, source := range sources {
		from := source.StatusKey
		to := remap[from]
		byTarget[to] = append(byTarget[to], from)
	}
	return byTarget
}

type workflowRemapColumn struct {
	statusKey string
	movedIDs  []uuid.UUID
	positions []float64
	rebalance []uuid.UUID
}

// Project choices affect issues without an active type override. Workflow edits
// also affect issues whose type explicitly selected the edited workflow.
type workflowIssueScope struct {
	projectIDs []uuid.UUID
	issueIDs   []uuid.UUID
	workflowID pgtype.UUID
}

type workflowIssueMoves struct {
	ids       []uuid.UUID
	parents   []uuid.UUID
	positions map[string]struct{}
}

func (m workflowIssueMoves) reconcileParents(ctx context.Context, runs *RunService, wsID uuid.UUID, actor Actor) {
	for _, id := range m.parents {
		runs.reconcileParent(ctx, wsID, id, actor)
	}
}

// The workspace lock stabilizes issue membership and position while the move is planned.
func moveWorkflowIssues(ctx context.Context, q *db.Queries, wsID uuid.UUID, scope workflowIssueScope, sources []StepUsage, remap map[string]string, now time.Time, reason IssueActivityReason, lockIDs []uuid.UUID, beforeMove func() error) (workflowIssueMoves, error) {
	var rows []db.ListIssuesForWorkflowRemapRow
	if len(remap) > 0 {
		var err error
		rows, err = q.ListIssuesForWorkflowRemap(ctx, db.ListIssuesForWorkflowRemapParams{
			WorkspaceID: wsID, ProjectIds: scope.projectIDs, IssueIds: scope.issueIDs, GoverningWorkflowID: scope.workflowID,
			StatusKeys: slices.Sorted(maps.Keys(remap)),
		})
		if err != nil {
			return workflowIssueMoves{}, fmt.Errorf("list issues for workflow remap: %w", err)
		}
	}
	bySource := make(map[string][]uuid.UUID, len(remap))
	movedIDs := make([]uuid.UUID, 0, len(rows))
	var parentCandidates []uuid.UUID
	for _, row := range rows {
		bySource[row.StatusKey] = append(bySource[row.StatusKey], row.ID)
		movedIDs = append(movedIDs, row.ID)
		parentCandidates = append(parentCandidates, row.ID)
		if row.ParentID.Valid {
			parentCandidates = append(parentCandidates, row.ParentID.Bytes)
		}
	}

	lockIDs = append(lockIDs, movedIDs...)
	targets := groupRemapSources(sources, remap)
	columns := make([]workflowRemapColumn, 0, len(targets))
	for _, target := range slices.Sorted(maps.Keys(targets)) {
		var ids []uuid.UUID
		for _, from := range targets[target] {
			ids = append(ids, bySource[from]...)
		}
		if len(ids) == 0 {
			continue
		}
		column, err := planWorkflowRemapColumn(ctx, q, wsID, target, ids)
		if err != nil {
			return workflowIssueMoves{}, err
		}
		if column.rebalance != nil {
			lockIDs = append(lockIDs, column.rebalance[len(ids):]...)
		}
		columns = append(columns, column)
	}
	if len(lockIDs) > 0 {
		if _, err := q.LockIssueSet(ctx, db.LockIssueSetParams{WorkspaceID: wsID, Ids: lockIDs}); err != nil {
			return workflowIssueMoves{}, fmt.Errorf("lock issues for workflow remap: %w", err)
		}
	}
	if beforeMove != nil {
		if err := beforeMove(); err != nil {
			return workflowIssueMoves{}, err
		}
	}
	if len(rows) == 0 {
		return workflowIssueMoves{}, nil
	}
	actor, err := ActorFromContext(ctx)
	if err != nil {
		return workflowIssueMoves{}, err
	}
	moves := workflowIssueMoves{
		ids:       movedIDs,
		parents:   slices.Compact(sortUUIDs(parentCandidates)),
		positions: make(map[string]struct{}),
	}
	for _, column := range columns {
		if column.rebalance != nil {
			if err := q.RebalanceIssueColumn(ctx, db.RebalanceIssueColumnParams{
				WorkspaceID: wsID, StatusKey: column.statusKey, OrderedIds: column.rebalance, MovedID: pgconv.UUIDPtr(nil),
			}); err != nil {
				return workflowIssueMoves{}, fmt.Errorf("rebalance workflow remap column: %w", err)
			}
		}
		if err := q.SetWorkflowRemapIssuePositions(ctx, db.SetWorkflowRemapIssuePositionsParams{
			WorkspaceID: wsID, StatusKey: column.statusKey, IssueIds: column.movedIDs, Positions: column.positions, UpdatedAt: now,
		}); err != nil {
			return workflowIssueMoves{}, fmt.Errorf("move issues for workflow remap: %w", err)
		}
	}
	for _, source := range sources {
		from := source.StatusKey
		if len(bySource[from]) == 0 {
			continue
		}
		moves.positions[from] = struct{}{}
		moves.positions[remap[from]] = struct{}{}
		after := db.Issue{WorkspaceID: wsID, UpdatedAt: now, StatusKey: remap[from]}
		if err := recordIssueActivitySet(ctx, q, actor, bySource[from], &db.Issue{StatusKey: from}, after, IssueActivityContext{StatusReason: reason}); err != nil {
			return workflowIssueMoves{}, err
		}
	}
	return moves, nil
}

func planWorkflowRemapColumn(ctx context.Context, q *db.Queries, wsID uuid.UUID, key string, ids []uuid.UUID) (workflowRemapColumn, error) {
	existing, err := q.IssueColumnPositions(ctx, db.IssueColumnPositionsParams{WorkspaceID: wsID, StatusKey: key})
	if err != nil {
		return workflowRemapColumn{}, fmt.Errorf("read column for workflow remap: %w", err)
	}
	column := workflowRemapColumn{statusKey: key, movedIDs: ids, positions: make([]float64, len(ids))}
	var next *float64
	if len(existing) > 0 {
		next = &existing[0].Position
	}
	for i := len(ids) - 1; i >= 0; i-- {
		position, fits := Between(nil, next)
		if !fits {
			// The rebalance query uses the target status to update only the existing cards.
			column.rebalance = slices.Clone(ids)
			for _, card := range existing {
				column.rebalance = append(column.rebalance, card.ID)
			}
			for slot := range ids {
				column.positions[slot] = float64(slot) * issuePositionStep
			}
			return column, nil
		}
		column.positions[i] = position
		next = &column.positions[i]
	}
	return column, nil
}
