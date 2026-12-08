package service

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

var (
	ErrProjectArchived         = errors.New("project is archived; restore it before adding issues")
	ErrProjectArchiveForbidden = errors.New("only an owner, admin, creator, or project lead can archive or restore a project")
)

func projectArchivedError(project db.Project) error {
	return wrapSentinelReason(ErrProjectArchived, fmt.Sprintf("project %q (%s) is archived; restore it with \"baton project restore %s\" or choose another active project", project.Name, project.ID, project.ID))
}

// projectAcceptsIssuesFrom answers a caller who cannot see the project with notFound, the answer a
// project that does not exist gets, and tells everyone else when it is archived.
func projectAcceptsIssuesFrom(ctx context.Context, q *db.Queries, project db.Project, notFound error) error {
	if err := ensureProjectVisible(ctx, q, project, notFound); err != nil {
		return err
	}
	if project.ArchivedAt.Valid {
		return projectArchivedError(project)
	}
	return nil
}

const (
	ProjectActivityArchived = "project_archived"
	ProjectActivityRestored = "project_restored"
)

type ProjectArchiveResult struct {
	Project            Project
	PausedAutopilotIDs []uuid.UUID
}

// ensureProjectAcceptsIssues refuses new work for an archived project. Issue
// creation and project moves call it under the workspace lock that archiving
// also takes first.
func ensureProjectAcceptsIssues(ctx context.Context, q *db.Queries, wsID uuid.UUID, projectID pgtype.UUID) error {
	guest := viewerIsGuest(ctx)
	if !projectID.Valid {
		if guest {
			return ErrValidation{Field: "project_id", Message: "a guest's issues must belong to one of their projects"}
		}
		return nil
	}
	project, err := q.GetProject(ctx, db.GetProjectParams{WorkspaceID: wsID, ID: projectID.Bytes})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrValidation{Field: "project_id", Message: "project must exist in this workspace"}
	}
	if err != nil {
		return fmt.Errorf("load issue project: %w", err)
	}
	// A project the caller cannot see is answered like one that does not exist.
	if err := ensureProjectVisible(ctx, q, project, ErrValidation{Field: "project_id", Message: "project must exist in this workspace"}); err != nil {
		return err
	}
	if project.ArchivedAt.Valid {
		return projectArchivedError(project)
	}
	return nil
}

// Archive hides the project from the default list, refuses new issues, and
// pauses its enabled autopilots in the same transaction. Archiving an
// archived project changes nothing.
func (s *ProjectService) Archive(ctx context.Context, wsID, id, originator uuid.UUID, role string) (ProjectArchiveResult, error) {
	return s.setArchived(ctx, wsID, id, originator, role, true)
}

// Restore lets the project take new issues again. Autopilots paused by the
// archive stay paused.
func (s *ProjectService) Restore(ctx context.Context, wsID, id, originator uuid.UUID, role string) (Project, error) {
	result, err := s.setArchived(ctx, wsID, id, originator, role, false)
	return result.Project, err
}

func (s *ProjectService) setArchived(ctx context.Context, wsID, id, originator uuid.UUID, role string, archive bool) (ProjectArchiveResult, error) {
	if originator == uuid.Nil {
		return ProjectArchiveResult{}, ErrProjectArchiveForbidden
	}
	actor, err := ActorFromContext(ctx)
	if err != nil {
		actor = Actor{Type: ActorMember, ID: originator}
	}
	var out ProjectArchiveResult
	var changed bool
	var notified []uuid.UUID
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		// Issue creation and project moves check the archive under this lock.
		if _, err := q.LockWorkspaceForWrite(ctx, wsID); err != nil {
			return projectLookupError("lock workspace for project archive", err)
		}
		row, err := lockProject(ctx, q, wsID, id)
		if err != nil {
			return err
		}
		if err := ensureProjectVisible(ctx, q, row, ErrProjectNotFound); err != nil {
			return err
		}
		canManage, err := canManageProjectAccessTx(ctx, q, row, originator, role)
		if err != nil {
			return err
		}
		if !canManage {
			return ErrProjectArchiveForbidden
		}
		if row.ArchivedAt.Valid == archive {
			out.Project, err = loadProjectDetails(ctx, q, row)
			return err
		}
		changed = true
		now := s.now()
		action, kind := ProjectActivityRestored, ProjectInboxRestored
		details := map[string]any{}
		if archive {
			action, kind = ProjectActivityArchived, ProjectInboxArchived
			row, err = q.ArchiveProject(ctx, db.ArchiveProjectParams{
				WorkspaceID: wsID, ID: id, ArchivedAt: pgconv.Timestamptz(now), ArchivedBy: pgconv.UUID(originator),
			})
			if err != nil {
				return fmt.Errorf("archive project: %w", err)
			}
			out.PausedAutopilotIDs, err = q.PauseProjectAutopilots(ctx, db.PauseProjectAutopilotsParams{
				WorkspaceID: wsID, ProjectID: id, UpdatedAt: now,
			})
			if err != nil {
				return fmt.Errorf("pause project autopilots: %w", err)
			}
			slices.SortFunc(out.PausedAutopilotIDs, func(a, b uuid.UUID) int { return cmp.Compare(a.String(), b.String()) })
			details["paused_autopilot_ids"] = out.PausedAutopilotIDs
		} else {
			row, err = q.RestoreProject(ctx, db.RestoreProjectParams{WorkspaceID: wsID, ID: id, UpdatedAt: now})
			if err != nil {
				return fmt.Errorf("restore project: %w", err)
			}
		}
		encoded, err := json.Marshal(details)
		if err != nil {
			return fmt.Errorf("encode project activity: %w", err)
		}
		if err := q.InsertProjectActivity(ctx, db.InsertProjectActivityParams{
			WorkspaceID: wsID, ProjectID: id, ActorType: actor.Type, ActorID: actor.ID,
			Action: action, Details: encoded, CreatedAt: now,
		}); err != nil {
			return fmt.Errorf("record project activity: %w", err)
		}
		notified, err = notifyProjectSubscribersTx(ctx, q, row, actor, CreateInboxItemInput{Kind: kind, Title: row.Name}, nil, now)
		if err != nil {
			return err
		}
		if err := fenceRunTokenWrite(ctx, q, wsID, s.now); err != nil {
			return err
		}
		out.Project, err = loadProjectDetails(ctx, q, row)
		return err
	})
	if err != nil {
		return ProjectArchiveResult{}, err
	}
	if out.PausedAutopilotIDs == nil {
		out.PausedAutopilotIDs = []uuid.UUID{}
	}
	if changed {
		s.publish(wsID, actor, EventProjectUpdated, out.Project)
		for _, autopilotID := range out.PausedAutopilotIDs {
			s.publish(wsID, actor, EventAutopilotChanged, autopilotID)
		}
		s.publishInboxRecipients(wsID, actor, notified)
	}
	return out, nil
}

func (s *ProjectService) publishInboxRecipients(wsID uuid.UUID, actor Actor, users []uuid.UUID) {
	for _, userID := range users {
		s.publishScoped(wsID, actor, &userID, EventInboxChanged, nil)
	}
}

func projectActivityEntries(ctx context.Context, q *db.Queries, wsID, projectID uuid.UUID, limit int32) ([]ProjectActivity, error) {
	rows, err := q.ListProjectActivityEntries(ctx, db.ListProjectActivityEntriesParams{WorkspaceID: wsID, ProjectID: projectID, PageSize: limit})
	if err != nil {
		return nil, fmt.Errorf("list project-level activities: %w", err)
	}
	out := make([]ProjectActivity, 0, len(rows))
	for _, row := range rows {
		out = append(out, ProjectActivity{
			IssueActivity: db.IssueActivity{
				ID: row.ID, WorkspaceID: row.WorkspaceID, ActorType: row.ActorType, ActorID: row.ActorID,
				Action: row.Action, Details: row.Details, CreatedAt: row.CreatedAt, PublicID: row.PublicID,
			},
			ProjectLevel: true,
		})
	}
	return out, nil
}
