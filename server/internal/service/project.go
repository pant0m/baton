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

const (
	ProjectVisibilityWorkspace = "workspace"
	ProjectVisibilityPrivate   = "private"
	ProjectRoleLead            = "lead"
	ProjectRoleMember          = "member"
)

var (
	ErrProjectNotFound        = errors.New("project not found")
	ErrProjectMemberNotFound  = errors.New("project member not found")
	ErrProjectLeadActive      = errors.New("transfer or clear the project lead before removing them from project members")
	ErrProjectForbidden       = errors.New("only an owner, admin, creator, or current project lead may manage project access")
	ErrProjectLeadForbidden   = errors.New("only an owner, admin, creator, or current member lead may change the project lead")
	ErrProjectDeleteForbidden = errors.New("only the creator or a workspace admin can delete a project")
)

type Project struct {
	db.Project
	Progress    ProjectProgress
	MemberCount int64
}

type ProjectListItem struct {
	db.ListProjectsRow
	Progress ProjectProgress
}

type ProjectProgress struct {
	Done, Total, Cancelled, Percent int64
}

type ProjectMemberView struct {
	ProjectID uuid.UUID `json:"project_id"`
	UserID    uuid.UUID `json:"user_id"`
	Role      string    `json:"role"`
	Name      string    `json:"name"`
	Email     string    `json:"email"`
	Avatar    string    `json:"avatar"`
	AddedBy   uuid.UUID `json:"added_by"`
	CreatedAt time.Time `json:"created_at"`
}

type AddProjectMemberInput struct {
	UserID uuid.UUID `json:"user_id"`
	Role   string    `json:"role"`
}

type ProjectLead = Actor

type ProjectInput struct {
	Name, Icon, Description, Status, Priority, Visibility *string
	Lead                                                  *ProjectLead
	SetLead                                               bool
	// Nil leaves the date unchanged. An invalid pgtype.Date clears it.
	StartDate, TargetDate *pgtype.Date
	// WorkflowID is optional on project creation.
	WorkflowID *uuid.UUID
	// SetFolder indicates whether FolderID should be applied (nil clears the folder).
	FolderID  *uuid.UUID
	SetFolder bool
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

func viewerProjectFilter(ctx context.Context) (bool, uuid.UUID) {
	// A run sees what the member who started its chain sees. A run with no origin
	// member (scheduled autopilot, pre-backfill history) keeps workspace-wide access.
	if run, ok := RunPrincipalFrom(ctx); ok {
		hasOrigin, originID, originRole := run.OriginViewer()
		if !hasOrigin || originRole == RoleOwner {
			return false, uuid.Nil
		}
		return true, originID
	}
	viewer, ok := ViewerFromContext(ctx)
	if !ok || viewer.Role == RoleOwner {
		return false, uuid.Nil
	}
	return true, viewer.UserID
}

func runBoundProjectID(ctx context.Context, q *db.Queries, wsID uuid.UUID) pgtype.UUID {
	run, ok := RunPrincipalFrom(ctx)
	if !ok || run.Scope == "chat" {
		return pgtype.UUID{}
	}
	if run.BoundProjectID != uuid.Nil {
		return pgconv.UUID(run.BoundProjectID)
	}
	if q != nil && run.IssueID != uuid.Nil {
		if bound, err := q.GetIssue(ctx, db.GetIssueParams{WorkspaceID: wsID, ID: run.IssueID}); err == nil && bound.ProjectID.Valid {
			return bound.ProjectID
		}
	}
	return pgtype.UUID{}
}

func isProjectVisibleToUser(ctx context.Context, q *db.Queries, row db.Project, userID uuid.UUID) (bool, error) {
	if userID == uuid.Nil {
		return row.Visibility != ProjectVisibilityPrivate, nil
	}
	role, err := memberRole(ctx, q, row.WorkspaceID, userID)
	if err != nil {
		return false, err
	}
	if role != RoleGuest {
		if row.Visibility != ProjectVisibilityPrivate {
			return true, nil
		}
		if row.CreatorType == ActorMember && row.CreatorID == userID {
			return true, nil
		}
		if row.LeadType.Valid && row.LeadType.String == ActorMember && row.LeadID == pgconv.UUID(userID) {
			return true, nil
		}
	}
	_, err = q.GetProjectMemberRole(ctx, db.GetProjectMemberRoleParams{
		WorkspaceID: row.WorkspaceID,
		ProjectID:   row.ID,
		UserID:      userID,
	})
	if err == nil {
		return true, nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return false, fmt.Errorf("check project member visibility: %w", err)
}

func ensureProjectVisible(ctx context.Context, q *db.Queries, row db.Project, notFound error) error {
	filter, viewerUserID := viewerProjectFilter(ctx)
	if !filter {
		return nil
	}
	if bound := runBoundProjectID(ctx, q, row.WorkspaceID); bound.Valid && bound.Bytes == row.ID {
		return nil
	}
	visible, err := isProjectVisibleToUser(ctx, q, row, viewerUserID)
	if err != nil {
		return err
	}
	if !visible {
		return notFound
	}
	return nil
}

func ensureOptionalProjectIDVisible(ctx context.Context, q *db.Queries, wsID uuid.UUID, projectID pgtype.UUID, notFound error) error {
	filter, viewerUserID := viewerProjectFilter(ctx)
	if !filter {
		return nil
	}
	if !projectID.Valid {
		// Work outside projects is shared with members, not with guests.
		if viewerIsGuest(ctx) {
			return notFound
		}
		return nil
	}
	proj, err := q.GetProject(ctx, db.GetProjectParams{WorkspaceID: wsID, ID: projectID.Bytes})
	if errors.Is(err, pgx.ErrNoRows) {
		if viewerIsGuest(ctx) {
			return notFound
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("load project for visibility check: %w", err)
	}
	visible, err := isProjectVisibleToUser(ctx, q, proj, viewerUserID)
	if err != nil {
		return err
	}
	if !visible {
		return notFound
	}
	return nil
}

func canManageProjectAccessTx(ctx context.Context, q *db.Queries, project db.Project, actor uuid.UUID, role string) (bool, error) {
	if CanAdministerWorkspace(role) {
		return true, nil
	}
	if project.CreatorType == ActorMember && project.CreatorID == actor {
		return true, nil
	}
	if project.LeadType.Valid && project.LeadType.String == ActorMember && project.LeadID == pgconv.UUID(actor) {
		return true, nil
	}
	pmRole, err := q.GetProjectMemberRole(ctx, db.GetProjectMemberRoleParams{
		WorkspaceID: project.WorkspaceID,
		ProjectID:   project.ID,
		UserID:      actor,
	})
	if err == nil && pmRole == ProjectRoleLead {
		return true, nil
	}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return false, fmt.Errorf("check project member lead role: %w", err)
	}
	return false, nil
}

func seedPrivateProjectLeadsTx(ctx context.Context, q *db.Queries, project db.Project, addedBy uuid.UUID, now time.Time) error {
	if project.CreatorType == ActorMember && project.CreatorID != uuid.Nil {
		if _, err := q.UpsertProjectMember(ctx, db.UpsertProjectMemberParams{
			WorkspaceID: project.WorkspaceID,
			ProjectID:   project.ID,
			UserID:      project.CreatorID,
			Role:        ProjectRoleLead,
			AddedBy:     addedBy,
			CreatedAt:   now,
		}); err != nil {
			return fmt.Errorf("seed private project creator member: %w", err)
		}
	}
	if project.LeadType.Valid && project.LeadType.String == ActorMember && project.LeadID.Valid && project.LeadID.Bytes != uuid.Nil {
		if _, err := q.UpsertProjectMember(ctx, db.UpsertProjectMemberParams{
			WorkspaceID: project.WorkspaceID,
			ProjectID:   project.ID,
			UserID:      project.LeadID.Bytes,
			Role:        ProjectRoleLead,
			AddedBy:     addedBy,
			CreatedAt:   now,
		}); err != nil {
			return fmt.Errorf("seed private project lead member: %w", err)
		}
	}
	return nil
}

func (s *ProjectService) List(ctx context.Context, wsID uuid.UUID) ([]ProjectListItem, bool, error) {
	filterViewer, viewerUserID := viewerProjectFilter(ctx)
	rows, err := s.queries.ListProjects(ctx, db.ListProjectsParams{
		WorkspaceID:            wsID,
		FilterViewer:           filterViewer,
		ViewerUserID:           viewerUserID,
		AlwaysVisibleProjectID: runBoundProjectID(ctx, s.queries, wsID),
		PageSize:               projectListLimit + 1,
	})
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
	for _, row := range rows {
		out = append(out, ProjectListItem{ListProjectsRow: row, Progress: progress[row.ID]})
	}
	return out, truncated, nil
}

func visibleProject(ctx context.Context, q *db.Queries, ws, id uuid.UUID) (db.Project, error) {
	row, err := q.GetProject(ctx, db.GetProjectParams{WorkspaceID: ws, ID: id})
	if err != nil {
		return db.Project{}, projectLookupError("get project", err)
	}
	if err := ensureProjectVisible(ctx, q, row, ErrProjectNotFound); err != nil {
		return db.Project{}, err
	}
	return row, nil
}

func (s *ProjectService) ConnectedReaders(ctx context.Context, wsID, projectID uuid.UUID, users []uuid.UUID) ([]uuid.UUID, error) {
	return s.queries.ConnectedProjectReaders(ctx, db.ConnectedProjectReadersParams{
		WorkspaceID: wsID,
		ProjectID:   projectID,
		UserIds:     users,
	})
}

func (s *ProjectService) Get(ctx context.Context, wsID, id uuid.UUID) (Project, error) {
	row, err := visibleProject(ctx, s.queries, wsID, id)
	if err != nil {
		return Project{}, err
	}
	return loadProjectDetails(ctx, s.queries, row)
}

func (s *ProjectService) Create(ctx context.Context, wsID, actor uuid.UUID, in ProjectInput) (Project, error) {
	if in.Name == nil {
		return Project{}, ErrValidation{Field: "name", Message: "name is required"}
	}
	if err := validateProjectInput(&in); err != nil {
		return Project{}, err
	}
	row := db.Project{WorkspaceID: wsID, Status: "planned", Priority: PriorityNone, Visibility: ProjectVisibilityWorkspace}
	applyProjectInput(&row, in)
	var project Project
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if _, err := q.LockWorkspaceForWrite(ctx, wsID); err != nil {
			return fmt.Errorf("lock workspace for project creation: %w", err)
		}
		if err := validateProjectLead(ctx, q, wsID, in); err != nil {
			return err
		}
		target, err := projectWorkflowTarget(ctx, q, wsID, in.WorkflowID)
		if err != nil {
			return err
		}
		if _, err := lockWorkflow(ctx, q, wsID, target.ID); err != nil {
			return err
		}
		if in.SetFolder {
			if err := validateAndLockProjectFolderTx(ctx, q, wsID, in.FolderID); err != nil {
				return err
			}
		}
		now := s.now()
		created, err := q.CreateProject(ctx, db.CreateProjectParams{
			WorkspaceID: wsID, Name: row.Name, Icon: row.Icon, Description: row.Description,
			Status: row.Status, Priority: row.Priority, Visibility: row.Visibility, LeadType: row.LeadType, LeadID: row.LeadID,
			StartDate: row.StartDate, TargetDate: row.TargetDate, WorkflowID: target.ID, FolderID: row.FolderID,
			CreatorType: ActorMember, CreatorID: actor, CreatedAt: now,
		})
		if err != nil {
			return fmt.Errorf("create project: %w", err)
		}
		if created.Visibility == ProjectVisibilityPrivate {
			if err := seedPrivateProjectLeadsTx(ctx, q, created, actor, now); err != nil {
				return err
			}
		}
		if err := fenceRunTokenWrite(ctx, q, wsID, s.now); err != nil {
			return err
		}
		project, err = loadProjectDetails(ctx, q, created)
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
	var changed, accessChanged bool
	var notified []uuid.UUID
	changeActor, actorErr := ActorFromContext(ctx)
	if actorErr != nil {
		changeActor = Actor{Type: ActorMember, ID: actor}
	}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if in.SetFolder {
			if _, err := q.LockWorkspaceForWrite(ctx, wsID); err != nil {
				return projectLookupError("lock workspace for project folder change", err)
			}
			if err := validateAndLockProjectFolderTx(ctx, q, wsID, in.FolderID); err != nil {
				return err
			}
		}
		row, err := lockProject(ctx, q, wsID, id)
		if err != nil {
			return err
		}
		if err := ensureProjectVisible(ctx, q, row, ErrProjectNotFound); err != nil {
			return err
		}
		before := row
		applyProjectInput(&row, in)
		if row.Visibility != before.Visibility {
			canManage, err := canManageProjectAccessTx(ctx, q, before, actor, role)
			if err != nil {
				return err
			}
			if !canManage {
				return ErrProjectForbidden
			}
		}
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
		accessChanged = row.Visibility != before.Visibility || row.Visibility == ProjectVisibilityPrivate && (row.LeadID != before.LeadID || row.LeadType != before.LeadType)
		changed = row != before
		if !changed {
			project, err = loadProjectDetails(ctx, q, row)
			return err
		}
		now := s.now()
		updated, err := q.UpdateProject(ctx, db.UpdateProjectParams{
			WorkspaceID: wsID, ID: id, Name: row.Name, Icon: row.Icon, Description: row.Description,
			Status: row.Status, Priority: row.Priority, Visibility: row.Visibility, LeadType: row.LeadType, LeadID: row.LeadID,
			StartDate: row.StartDate, TargetDate: row.TargetDate, FolderID: row.FolderID, UpdatedAt: now,
		})
		if err != nil {
			return fmt.Errorf("update project: %w", err)
		}
		if updated.Status != before.Status {
			notified, err = notifyProjectSubscribersTx(ctx, q, updated, changeActor, CreateInboxItemInput{
				Kind: ProjectInboxStatusChanged, Title: updated.Name,
				Details: map[string]any{"from": before.Status, "to": updated.Status},
			}, nil, now)
			if err != nil {
				return err
			}
		}
		if updated.Visibility == ProjectVisibilityPrivate {
			if before.Visibility != ProjectVisibilityPrivate {
				if err := seedPrivateProjectLeadsTx(ctx, q, updated, actor, now); err != nil {
					return err
				}
			} else if updated.LeadType.Valid && updated.LeadType.String == ActorMember && updated.LeadID.Valid &&
				(before.LeadType != updated.LeadType || before.LeadID != updated.LeadID) {
				if _, err := q.UpsertProjectMember(ctx, db.UpsertProjectMemberParams{
					WorkspaceID: wsID,
					ProjectID:   updated.ID,
					UserID:      updated.LeadID.Bytes,
					Role:        ProjectRoleLead,
					AddedBy:     actor,
					CreatedAt:   now,
				}); err != nil {
					return fmt.Errorf("upsert updated private project lead: %w", err)
				}
			}
		}
		if err := fenceRunTokenWrite(ctx, q, wsID, s.now); err != nil {
			return err
		}
		project, err = loadProjectDetails(ctx, q, updated)
		return err
	})
	if err != nil {
		return Project{}, err
	}
	if changed {
		s.publishByContext(ctx, wsID, EventProjectUpdated, project)
		s.publishInboxRecipients(wsID, changeActor, notified)
	}
	if accessChanged {
		s.publish(wsID, Actor{}, EventDocAccessChanged, nil)
	}
	return project, nil
}

type ProjectContents struct {
	Tasks int64 `json:"tasks"`
	Docs  int64 `json:"docs"`
}

func (c ProjectContents) Error() string {
	return fmt.Sprintf("Update the app to delete a private project that still contains tasks or docs. Deleting this project will make %d tasks and %d documents visible to everyone in the workspace.", c.Tasks, c.Docs)
}

func (s *ProjectService) Delete(ctx context.Context, wsID, id, actor uuid.UUID, role string, acknowledgement *ProjectContents) error {
	ctx = WithMemberActor(ctx, actor)
	var detachedIDs []uuid.UUID
	var pausedAutopilotIDs []uuid.UUID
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
		if err := ensureProjectVisible(ctx, q, row, ErrProjectNotFound); err != nil {
			return err
		}
		if (row.CreatorType != ActorMember || row.CreatorID != actor) && !CanAdministerWorkspace(role) {
			return ErrProjectDeleteForbidden
		}
		if row.Visibility == ProjectVisibilityPrivate {
			counts, err := q.CountProjectContents(ctx, db.CountProjectContentsParams{WorkspaceID: wsID, ProjectID: id})
			if err != nil {
				return fmt.Errorf("count retained project contents: %w", err)
			}
			contents := ProjectContents{Tasks: counts.Tasks, Docs: counts.Docs}
			if contents != (ProjectContents{}) && (acknowledgement == nil || *acknowledgement != contents) {
				return contents
			}
		}
		defaultID, err := defaultWorkflowID(ctx, q, wsID)
		if err != nil {
			return err
		}
		pausedAutopilotIDs, err = q.PauseAndClearProjectAutopilots(ctx, db.PauseAndClearProjectAutopilotsParams{
			WorkspaceID: wsID, ProjectID: id, UpdatedAt: s.now(),
		})
		if err != nil {
			return fmt.Errorf("pause and clear project autopilots: %w", err)
		}
		for _, hook := range s.onProjectDeleted {
			if err := hook(ctx, tx, wsID, id); err != nil {
				return fmt.Errorf("run project delete hook: %w", err)
			}
		}
		if row.WorkflowID != defaultID {
			steps, err := ApplicableIssueSteps(ctx, q, wsID, pgconv.UUID(id), "")
			if err != nil {
				return err
			}
			if err := applyReviewMigration(ctx, q, wsID, workflowIssueScope{projectIDs: []uuid.UUID{id}}, steps, nil, row.WorkflowID, uuid.Nil, nil, s.now()); err != nil {
				return err
			}
		}
		detachedIDs, err = s.detachIssues(ctx, q, wsID, id)
		if err != nil {
			return err
		}
		if err := q.DeleteProjectMembersByProject(ctx, db.DeleteProjectMembersByProjectParams{WorkspaceID: wsID, ProjectID: id}); err != nil {
			return fmt.Errorf("delete project members: %w", err)
		}
		if err := q.DeleteProjectSubscribersByProject(ctx, db.DeleteProjectSubscribersByProjectParams{WorkspaceID: wsID, ProjectID: id}); err != nil {
			return fmt.Errorf("delete project subscribers: %w", err)
		}
		if err := q.DeleteProjectActivitiesByProject(ctx, db.DeleteProjectActivitiesByProjectParams{WorkspaceID: wsID, ProjectID: id}); err != nil {
			return fmt.Errorf("delete project activities: %w", err)
		}
		if err := q.DeleteProjectResources(ctx, db.DeleteProjectResourcesParams{WorkspaceID: wsID, ProjectID: id}); err != nil {
			return fmt.Errorf("delete project's resources: %w", err)
		}
		if err := q.DeleteProjectPluginData(ctx, db.DeleteProjectPluginDataParams{WorkspaceID: wsID, ProjectID: pgconv.UUID(id)}); err != nil {
			return fmt.Errorf("delete project plugin data: %w", err)
		}
		if err := q.DeleteProject(ctx, db.DeleteProjectParams{WorkspaceID: wsID, ID: id}); err != nil {
			return fmt.Errorf("delete project: %w", err)
		}
		return nil
	})
	if err == nil {
		s.publishByContext(ctx, wsID, EventProjectDeleted, id)
		for _, autopilotID := range pausedAutopilotIDs {
			s.publishProjectScoped(ctx, wsID, &id, EventAutopilotChanged, autopilotID)
		}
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

func loadProjectDetails(ctx context.Context, q *db.Queries, row db.Project) (Project, error) {
	progress, err := loadProjectProgress(ctx, q, row.WorkspaceID, []uuid.UUID{row.ID})
	if err != nil {
		return Project{}, err
	}
	memberCount, err := q.CountProjectMembers(ctx, db.CountProjectMembersParams{
		WorkspaceID: row.WorkspaceID,
		ProjectID:   row.ID,
	})
	if err != nil {
		return Project{}, fmt.Errorf("count project members: %w", err)
	}
	return Project{Project: row, Progress: progress[row.ID], MemberCount: memberCount}, nil
}

func (s *ProjectService) ListMembers(ctx context.Context, wsID, projectID uuid.UUID) ([]ProjectMemberView, error) {
	var out []ProjectMemberView
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		proj, err := q.GetProject(ctx, db.GetProjectParams{WorkspaceID: wsID, ID: projectID})
		if err != nil {
			return projectLookupError("get project for members", err)
		}
		if err := ensureProjectVisible(ctx, q, proj, ErrProjectNotFound); err != nil {
			return err
		}
		rows, err := q.ListProjectMembers(ctx, db.ListProjectMembersParams{
			WorkspaceID: wsID,
			ProjectID:   projectID,
		})
		if err != nil {
			return fmt.Errorf("list project members: %w", err)
		}
		out = make([]ProjectMemberView, 0, len(rows))
		for _, r := range rows {
			out = append(out, ProjectMemberView{
				ProjectID: r.ProjectID,
				UserID:    r.UserID,
				Role:      r.Role,
				Name:      r.Name,
				Email:     r.Email,
				Avatar:    r.Avatar,
				AddedBy:   r.AddedBy,
				CreatedAt: r.CreatedAt,
			})
		}
		return nil
	})
	return out, err
}

func (s *ProjectService) AddMember(ctx context.Context, wsID, projectID, actor uuid.UUID, actorRole string, in AddProjectMemberInput) (ProjectMemberView, error) {
	if in.UserID == uuid.Nil {
		return ProjectMemberView{}, ErrValidation{Field: "user_id", Message: "user_id is required"}
	}
	role := strings.TrimSpace(in.Role)
	if role == "" {
		role = ProjectRoleMember
	}
	if role != ProjectRoleMember && role != ProjectRoleLead {
		return ProjectMemberView{}, ErrValidation{Field: "role", Message: "role must be member or lead"}
	}

	var out ProjectMemberView
	var project Project
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		row, err := lockProject(ctx, q, wsID, projectID)
		if err != nil {
			return err
		}
		if err := ensureProjectVisible(ctx, q, row, ErrProjectNotFound); err != nil {
			return err
		}
		canManage, err := canManageProjectAccessTx(ctx, q, row, actor, actorRole)
		if err != nil {
			return err
		}
		if !canManage {
			return ErrProjectForbidden
		}
		target, err := q.GetMember(ctx, db.GetMemberParams{WorkspaceID: wsID, UserID: in.UserID})
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrValidation{Field: "user_id", Message: "user must be a member of this workspace"}
			}
			return fmt.Errorf("verify workspace member: %w", err)
		}
		if err := checkGuestProjectAccessChange(target.Role, actorRole, role); err != nil {
			return err
		}
		user, err := q.GetUserByID(ctx, in.UserID)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrValidation{Field: "user_id", Message: "user must be a member of this workspace"}
			}
			return fmt.Errorf("load added project member user: %w", err)
		}
		saved, err := q.UpsertProjectMember(ctx, db.UpsertProjectMemberParams{
			WorkspaceID: wsID,
			ProjectID:   projectID,
			UserID:      in.UserID,
			Role:        role,
			AddedBy:     actor,
			CreatedAt:   s.now(),
		})
		if err != nil {
			return fmt.Errorf("upsert project member: %w", err)
		}
		out = ProjectMemberView{
			ProjectID: saved.ProjectID,
			UserID:    saved.UserID,
			Role:      saved.Role,
			Name:      user.Name,
			Email:     user.Email,
			Avatar:    user.Avatar,
			AddedBy:   saved.AddedBy,
			CreatedAt: saved.CreatedAt,
		}
		project, err = loadProjectDetails(ctx, q, row)
		return err
	})
	if err != nil {
		return ProjectMemberView{}, err
	}
	s.publishByContext(ctx, wsID, EventProjectUpdated, project)
	return out, nil
}

func (s *ProjectService) RemoveMember(ctx context.Context, wsID, projectID, targetUserID, actor uuid.UUID, actorRole string) error {
	var project Project
	var cancelledWakeups []db.Wakeup
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		row, err := lockProject(ctx, q, wsID, projectID)
		if err != nil {
			return err
		}
		if err := ensureProjectVisible(ctx, q, row, ErrProjectNotFound); err != nil {
			return err
		}
		canManage, err := canManageProjectAccessTx(ctx, q, row, actor, actorRole)
		if err != nil {
			return err
		}
		if !canManage {
			return ErrProjectForbidden
		}
		if row.LeadType.String == ActorMember && row.LeadID.Valid && row.LeadID.Bytes == targetUserID {
			return ErrProjectLeadActive
		}
		target, err := q.GetMember(ctx, db.GetMemberParams{WorkspaceID: wsID, UserID: targetUserID})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("read removed project member: %w", err)
		}
		if err := checkGuestProjectAccessChange(target.Role, actorRole, ProjectRoleMember); err != nil {
			return err
		}
		deleted, err := q.RemoveProjectMember(ctx, db.RemoveProjectMemberParams{
			WorkspaceID: wsID,
			ProjectID:   projectID,
			UserID:      targetUserID,
		})
		if err != nil {
			return fmt.Errorf("remove project member: %w", err)
		}
		if deleted == 0 {
			return ErrProjectMemberNotFound
		}
		stillVisible := false
		if target.UserID != uuid.Nil {
			if target.Role == RoleOwner {
				stillVisible = true
			} else if target.Role != RoleGuest {
				stillVisible, err = isProjectVisibleToUser(ctx, q, row, targetUserID)
				if err != nil {
					return err
				}
			}
		}
		if !stillVisible {
			if err := q.RemoveProjectSubscriber(ctx, db.RemoveProjectSubscriberParams{
				WorkspaceID: wsID,
				ProjectID:   projectID,
				UserID:      targetUserID,
			}); err != nil {
				return fmt.Errorf("remove project subscriber for removed member: %w", err)
			}
			if err := q.DeleteIssueSubscribersForProjectUser(ctx, db.DeleteIssueSubscribersForProjectUserParams{
				WorkspaceID: wsID,
				UserID:      targetUserID,
				ProjectID:   projectID,
			}); err != nil {
				return fmt.Errorf("remove issue subscribers for removed project member: %w", err)
			}
			cancelledWakeups, err = q.CancelPendingWakeupsForProjectUser(ctx, db.CancelPendingWakeupsForProjectUserParams{
				WorkspaceID: wsID,
				ProjectID:   projectID,
				UserID:      targetUserID,
				UpdatedAt:   s.now(),
			})
			if err != nil {
				return fmt.Errorf("cancel pending wakeups for removed project member: %w", err)
			}
		}
		project, err = loadProjectDetails(ctx, q, row)
		return err
	})
	if err != nil {
		return err
	}
	s.publishByContext(ctx, wsID, EventProjectUpdated, project)
	for _, w := range cancelledWakeups {
		s.publishProjectScoped(ctx, wsID, &projectID, EventWakeupChanged, WakeupChanged{
			ID:      w.ID,
			IssueID: pgconv.PtrUUID(w.IssueID),
			ChatID:  pgconv.PtrUUID(w.ChatID),
		})
	}
	s.publish(wsID, Actor{}, EventDocAccessChanged, nil)
	return nil
}

// checkGuestProjectAccessChange keeps the projects a guest may open under
// workspace administration: project leads and creators manage members only.
func checkGuestProjectAccessChange(targetRole, actorRole, projectRole string) error {
	if targetRole != RoleGuest {
		return nil
	}
	if !CanAdministerWorkspace(actorRole) {
		return ErrProjectForbidden
	}
	if projectRole == ProjectRoleLead {
		return ErrValidation{Field: "role", Message: "a guest cannot lead a project"}
	}
	return nil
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
			return InvalidEnumError("status", *in.Status, AllowedProjectStatuses...)
		}
	}
	if in.Priority != nil {
		if !ValidPriority(*in.Priority) {
			return InvalidEnumError("priority", *in.Priority, AllowedIssuePriorities...)
		}
	}
	if in.Visibility != nil {
		switch *in.Visibility {
		case ProjectVisibilityWorkspace, ProjectVisibilityPrivate:
		default:
			return ErrValidation{Field: "visibility", Message: "visibility must be workspace or private"}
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
	if in.Visibility != nil {
		row.Visibility = *in.Visibility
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
	if in.SetFolder {
		row.FolderID = pgconv.UUIDPtr(in.FolderID)
	}
}

func validateProjectLead(ctx context.Context, q *db.Queries, wsID uuid.UUID, in ProjectInput) error {
	if !in.SetLead || in.Lead == nil {
		return nil
	}
	member, err := q.GetMember(ctx, db.GetMemberParams{WorkspaceID: wsID, UserID: in.Lead.ID})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrValidation{Field: "lead", Message: "lead must be a member of this workspace"}
	}
	if err != nil {
		return fmt.Errorf("validate project lead: %w", err)
	}
	if member.Role == RoleGuest {
		return ErrValidation{Field: "lead", Message: "a guest cannot lead a project"}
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
