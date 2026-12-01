package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/clipperhouse/uax29/v2/graphemes"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

var (
	ErrProjectNotFound        = errors.New("project not found")
	ErrProjectLeadForbidden   = errors.New("only an owner, admin, creator, or current member lead may change the project lead")
	ErrProjectDeleteForbidden = errors.New("only the creator or a workspace admin can delete a project")
)

type Project struct {
	db.Project
	EffectiveWorkflowID uuid.UUID
	Progress            ProjectProgress
}

type ProjectListItem struct {
	db.ListProjectsRow
	EffectiveWorkflowID uuid.UUID
	Progress            ProjectProgress
}

type ProjectProgress struct {
	Done, Total, Cancelled, Percent int64
}

type ProjectLead = Actor

type ProjectInput struct {
	Name, Icon, Description, Status, Priority *string
	Lead                                      *ProjectLead
	SetLead                                   bool
	// Nil leaves the date unchanged. An invalid pgtype.Date clears it.
	StartDate, TargetDate *pgtype.Date
	// WorkflowID is optional on project creation.
	WorkflowID *uuid.UUID
}

// ProjectDeletedHook runs inside the delete transaction after locking the project.
type ProjectDeletedHook func(ctx context.Context, tx pgx.Tx, workspaceID, projectID uuid.UUID) error

type ProjectService struct {
	eventSource
	pool             *pgxpool.Pool
	queries          *db.Queries
	now              func() time.Time
	onProjectDeleted []ProjectDeletedHook
	Runs             *RunService
}

func NewProjectService(pool *pgxpool.Pool, queries *db.Queries, now func() time.Time, onProjectDeleted []ProjectDeletedHook) *ProjectService {
	s := &ProjectService{pool: pool, queries: queries, now: now, Runs: NewRunService(pool, queries, now)}
	s.onProjectDeleted = slices.Clone(onProjectDeleted)
	return s
}

const projectListLimit = 500

func (s *ProjectService) List(ctx context.Context, wsID uuid.UUID) ([]ProjectListItem, bool, error) {
	rows, err := s.queries.ListProjects(ctx, db.ListProjectsParams{WorkspaceID: wsID, PageSize: projectListLimit + 1})
	if err != nil {
		return nil, false, fmt.Errorf("list projects: %w", err)
	}
	truncated := len(rows) > projectListLimit
	if truncated {
		rows = rows[:projectListLimit]
	}
	out := make([]ProjectListItem, 0, len(rows))
	ids := make([]uuid.UUID, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.ID)
	}
	progress, err := loadProjectProgress(ctx, s.queries, wsID, ids)
	if err != nil {
		return nil, false, err
	}
	var defaultID uuid.UUID
	for _, row := range rows {
		id := uuid.UUID(row.WorkflowID.Bytes)
		if !row.WorkflowID.Valid {
			if defaultID == uuid.Nil {
				defaultID, err = defaultWorkflowID(ctx, s.queries, wsID)
				if err != nil {
					return nil, false, err
				}
			}
			id = defaultID
		}
		out = append(out, ProjectListItem{ListProjectsRow: row, EffectiveWorkflowID: id, Progress: progress[row.ID]})
	}
	return out, truncated, nil
}

func (s *ProjectService) Get(ctx context.Context, wsID, id uuid.UUID) (Project, error) {
	row, err := s.queries.GetProject(ctx, db.GetProjectParams{WorkspaceID: wsID, ID: id})
	if err != nil {
		return Project{}, projectLookupError("get project", err)
	}
	return resolveProjectWorkflow(ctx, s.queries, row)
}

func (s *ProjectService) Create(ctx context.Context, wsID, actor uuid.UUID, in ProjectInput) (Project, error) {
	if in.Name == nil {
		return Project{}, ErrValidation{Field: "name", Message: "name is required"}
	}
	if err := validateProjectInput(&in); err != nil {
		return Project{}, err
	}
	row := db.Project{WorkspaceID: wsID, Status: "planned", Priority: PriorityNone}
	applyProjectInput(&row, in)
	var project Project
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if err := validateProjectLead(ctx, q, wsID, in); err != nil {
			return err
		}
		var workflowID pgtype.UUID
		if in.WorkflowID != nil {
			target, err := projectWorkflowTarget(ctx, q, wsID, in.WorkflowID)
			if err != nil {
				return err
			}
			if _, err := lockWorkflow(ctx, q, wsID, target.ID); err != nil {
				return err
			}
			if !target.IsDefault {
				workflowID = pgconv.UUID(target.ID)
			}
		}
		created, err := q.CreateProject(ctx, db.CreateProjectParams{
			WorkspaceID: wsID, Name: row.Name, Icon: row.Icon, Description: row.Description,
			Status: row.Status, Priority: row.Priority, LeadType: row.LeadType, LeadID: row.LeadID,
			StartDate: row.StartDate, TargetDate: row.TargetDate, WorkflowID: workflowID,
			CreatorType: ActorMember, CreatorID: actor, CreatedAt: s.now(),
		})
		if err != nil {
			return fmt.Errorf("create project: %w", err)
		}
		project, err = resolveProjectWorkflow(ctx, q, created)
		return err
	})
	if err != nil {
		return Project{}, err
	}
	s.publish(wsID, Actor{Type: ActorMember, ID: actor}, EventProjectCreated, project)
	return project, nil
}

func (s *ProjectService) Update(ctx context.Context, wsID, id, actor uuid.UUID, role string, in ProjectInput) (Project, error) {
	if err := validateProjectInput(&in); err != nil {
		return Project{}, err
	}
	var project Project
	var changed bool
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		row, err := lockProject(ctx, q, wsID, id)
		if err != nil {
			return err
		}
		before := row
		applyProjectInput(&row, in)
		if (row.LeadType != before.LeadType || row.LeadID != before.LeadID) &&
			!canSwitchWorkflow(before, actor, role) && (before.CreatorType != ActorMember || before.CreatorID != actor) {
			return ErrProjectLeadForbidden
		}
		if err := validateProjectDates(row.StartDate, row.TargetDate); err != nil {
			return err
		}
		if err := validateProjectLead(ctx, q, wsID, in); err != nil {
			return err
		}
		changed = row != before
		if !changed {
			project, err = resolveProjectWorkflow(ctx, q, row)
			return err
		}
		updated, err := q.UpdateProject(ctx, db.UpdateProjectParams{
			WorkspaceID: wsID, ID: id, Name: row.Name, Icon: row.Icon, Description: row.Description,
			Status: row.Status, Priority: row.Priority, LeadType: row.LeadType, LeadID: row.LeadID,
			StartDate: row.StartDate, TargetDate: row.TargetDate, UpdatedAt: s.now(),
		})
		if err != nil {
			return fmt.Errorf("update project: %w", err)
		}
		project, err = resolveProjectWorkflow(ctx, q, updated)
		return err
	})
	if err != nil {
		return Project{}, err
	}
	if changed {
		s.publishByContext(ctx, wsID, EventProjectUpdated, project)
	}
	return project, nil
}

func (s *ProjectService) Delete(ctx context.Context, wsID, id, actor uuid.UUID, role string) error {
	ctx = WithMemberActor(ctx, actor)
	var detachedIDs []uuid.UUID
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		// Issue writes use the same workspace guard before attaching to a project.
		if _, err := q.LockWorkspaceForWrite(ctx, wsID); err != nil {
			return projectLookupError("lock workspace for project deletion", err)
		}
		row, err := lockProject(ctx, q, wsID, id)
		if err != nil {
			return err
		}
		if (row.CreatorType != ActorMember || row.CreatorID != actor) && !CanAdministerWorkspace(role) {
			return ErrProjectDeleteForbidden
		}
		if row.WorkflowID.Valid {
			steps, err := ApplicableIssueSteps(ctx, q, wsID, pgconv.UUID(id), "")
			if err != nil {
				return err
			}
			if err := applyReviewMigration(ctx, q, wsID, workflowIssueScope{projectIDs: []uuid.UUID{id}}, steps, nil, row.WorkflowID.Bytes, uuid.Nil, nil, s.now()); err != nil {
				return err
			}
		}
		detachedIDs, err = s.detachIssues(ctx, q, wsID, id)
		if err != nil {
			return err
		}
		for _, hook := range s.onProjectDeleted {
			if err := hook(ctx, tx, wsID, id); err != nil {
				return fmt.Errorf("run project delete hook: %w", err)
			}
		}
		if err := q.DeleteProjectResources(ctx, db.DeleteProjectResourcesParams{WorkspaceID: wsID, ProjectID: id}); err != nil {
			return fmt.Errorf("delete project's resources: %w", err)
		}
		if err := q.DeleteProject(ctx, db.DeleteProjectParams{WorkspaceID: wsID, ID: id}); err != nil {
			return fmt.Errorf("delete project: %w", err)
		}
		return nil
	})
	if err == nil {
		s.publishByContext(ctx, wsID, EventProjectDeleted, id)
		s.Runs.checkChangedIssueDependencies(ctx, wsID, Actor{Type: ActorMember, ID: actor}, detachedIDs)
	}
	return err
}

func lockProject(ctx context.Context, q *db.Queries, wsID, id uuid.UUID) (db.Project, error) {
	row, err := q.LockProjectForWrite(ctx, db.LockProjectForWriteParams{WorkspaceID: wsID, ID: id})
	if err != nil {
		return db.Project{}, projectLookupError("lock project", err)
	}
	return row, nil
}

func projectLookupError(action string, err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrProjectNotFound
	}
	return fmt.Errorf("%s: %w", action, err)
}

func resolveProjectWorkflow(ctx context.Context, q *db.Queries, row db.Project) (Project, error) {
	id := uuid.UUID(row.WorkflowID.Bytes)
	if !row.WorkflowID.Valid {
		var err error
		id, err = defaultWorkflowID(ctx, q, row.WorkspaceID)
		if err != nil {
			return Project{}, err
		}
	}
	progress, err := loadProjectProgress(ctx, q, row.WorkspaceID, []uuid.UUID{row.ID})
	if err != nil {
		return Project{}, err
	}
	return Project{Project: row, EffectiveWorkflowID: id, Progress: progress[row.ID]}, nil
}

func validateProjectInput(in *ProjectInput) error {
	if in.Name != nil {
		name, err := validateDisplayName(*in.Name)
		if err != nil {
			return err
		}
		in.Name = &name
	}
	if in.Icon != nil {
		icon := *in.Icon
		if icon != "" && (len(icon) > 16 || !utf8.ValidString(icon) || strings.ContainsFunc(icon, unicode.IsControl) ||
			graphemes.FromString(icon).First() != icon) {
			return ErrValidation{Field: "icon", Message: "icon must be empty or a single character of at most 16 bytes"}
		}
	}
	if in.Description != nil {
		description := *in.Description
		if utf8.RuneCountInString(description) > 100_000 || strings.ContainsRune(description, 0) {
			return ErrValidation{Field: "description", Message: "description must be at most 100000 characters and contain no null characters"}
		}
	}
	if in.Status != nil {
		switch *in.Status {
		case "planned", "in_progress", "paused", "completed", "cancelled":
		default:
			return ErrValidation{Field: "status", Message: "invalid project status"}
		}
	}
	if in.Priority != nil {
		if !ValidPriority(*in.Priority) {
			return ErrValidation{Field: "priority", Message: "invalid project priority"}
		}
	}
	if in.StartDate != nil && in.TargetDate != nil {
		if err := validateProjectDates(*in.StartDate, *in.TargetDate); err != nil {
			return err
		}
	}
	if in.SetLead && in.Lead != nil {
		switch in.Lead.Type {
		case ActorAgent, ActorSquad:
			return ErrNotSupportedYet
		case ActorMember:
		default:
			return ErrValidation{Field: "lead", Message: "lead type must be member"}
		}
	}
	return nil
}

func validateProjectDates(start, target pgtype.Date) error {
	if start.Valid && target.Valid && target.Time.Before(start.Time) {
		return ErrValidation{Field: "target_date", Message: "target date must be on or after start date"}
	}
	return nil
}

func applyProjectInput(row *db.Project, in ProjectInput) {
	if in.Name != nil {
		row.Name = *in.Name
	}
	if in.Icon != nil {
		row.Icon = *in.Icon
	}
	if in.Description != nil {
		row.Description = *in.Description
	}
	if in.Status != nil {
		row.Status = *in.Status
	}
	if in.Priority != nil {
		row.Priority = *in.Priority
	}
	if in.StartDate != nil {
		row.StartDate = *in.StartDate
	}
	if in.TargetDate != nil {
		row.TargetDate = *in.TargetDate
	}
	if in.SetLead {
		row.LeadType, row.LeadID = pgtype.Text{}, pgtype.UUID{}
		if in.Lead != nil {
			row.LeadType = pgconv.Text(in.Lead.Type)
			row.LeadID = pgconv.UUID(in.Lead.ID)
		}
	}
}

func validateProjectLead(ctx context.Context, q *db.Queries, wsID uuid.UUID, in ProjectInput) error {
	if !in.SetLead || in.Lead == nil {
		return nil
	}
	_, err := q.GetMember(ctx, db.GetMemberParams{WorkspaceID: wsID, UserID: in.Lead.ID})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrValidation{Field: "lead", Message: "lead must be a member of this workspace"}
	}
	if err != nil {
		return fmt.Errorf("validate project lead: %w", err)
	}
	return nil
}

func (s *ProjectService) detachIssues(ctx context.Context, q *db.Queries, wsID, projectID uuid.UUID) ([]uuid.UUID, error) {
	if _, err := q.LockProjectIssues(ctx, db.LockProjectIssuesParams{WorkspaceID: wsID, ProjectID: pgconv.UUID(projectID)}); err != nil {
		return nil, fmt.Errorf("lock project issues: %w", err)
	}
	detached := db.Issue{WorkspaceID: wsID, UpdatedAt: s.now()}
	previousProject := pgconv.UUID(projectID)
	ids, err := q.DetachProjectIssues(ctx, db.DetachProjectIssuesParams{
		WorkspaceID: wsID, ProjectID: previousProject, UpdatedAt: detached.UpdatedAt,
	})
	if err != nil {
		return nil, fmt.Errorf("detach project issues: %w", err)
	}
	actor, err := ActorFromContext(ctx)
	if err != nil {
		return nil, err
	}
	return ids, recordIssueActivitySet(ctx, q, actor, ids, &db.Issue{ProjectID: previousProject}, detached, IssueActivityContext{})
}

func loadProjectProgress(ctx context.Context, q *db.Queries, wsID uuid.UUID, ids []uuid.UUID) (map[uuid.UUID]ProjectProgress, error) {
	out := make(map[uuid.UUID]ProjectProgress, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := q.CountProjectIssueProgress(ctx, db.CountProjectIssueProgressParams{WorkspaceID: wsID, ProjectIds: ids})
	if err != nil {
		return nil, fmt.Errorf("count project issue progress: %w", err)
	}
	for _, row := range rows {
		p := ProjectProgress{Done: row.Done, Total: row.Total, Cancelled: row.Cancelled}
		if p.Total > 0 {
			p.Percent = 100 * p.Done / p.Total
		}
		out[row.ProjectID.Bytes] = p
	}
	return out, nil
}
