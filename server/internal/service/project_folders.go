package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	db "baton/server/pkg/db/generated"
)

var (
	ErrProjectFolderNotFound  = errors.New("project folder not found")
	ErrProjectFolderForbidden = errors.New("only a workspace owner, admin, or folder creator can manage project folders")
)

type ProjectFolder struct {
	ID          uuid.UUID `json:"id"`
	WorkspaceID uuid.UUID `json:"workspace_id"`
	Name        string    `json:"name"`
	Position    int32     `json:"position"`
	CreatedBy   uuid.UUID `json:"created_by"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type CreateProjectFolderInput struct {
	Name     string
	Position *int32
}

type UpdateProjectFolderInput struct {
	Name     *string
	Position *int32
}

func toProjectFolder(row db.ProjectFolder) ProjectFolder {
	return ProjectFolder{
		ID:          row.ID,
		WorkspaceID: row.WorkspaceID,
		Name:        row.Name,
		Position:    row.Position,
		CreatedBy:   row.CreatedBy,
		CreatedAt:   row.CreatedAt,
		UpdatedAt:   row.UpdatedAt,
	}
}

func validateProjectFolderPosition(pos *int32) error {
	if pos != nil && *pos < 0 {
		return ErrValidation{Field: "position", Message: "position must be a non-negative integer"}
	}
	return nil
}

func validateAndLockProjectFolderTx(ctx context.Context, q *db.Queries, wsID uuid.UUID, folderID *uuid.UUID) error {
	if folderID == nil {
		return nil
	}
	if *folderID == uuid.Nil {
		return ErrValidation{Field: "folder_id", Message: "folder must belong to this workspace"}
	}
	if _, err := q.LockProjectFolderForShare(ctx, db.LockProjectFolderForShareParams{
		WorkspaceID: wsID,
		ID:          *folderID,
	}); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrValidation{Field: "folder_id", Message: "folder must belong to this workspace"}
		}
		return fmt.Errorf("lock project folder: %w", err)
	}
	return nil
}

func (s *ProjectService) ListFolders(ctx context.Context, wsID uuid.UUID) ([]ProjectFolder, error) {
	rows, err := s.queries.ListProjectFolders(ctx, wsID)
	if err != nil {
		return nil, fmt.Errorf("list project folders: %w", err)
	}
	var holding map[uuid.UUID]bool
	if viewerIsGuest(ctx) {
		// A guest sees the folders of their own projects and no other names.
		projects, _, err := s.List(ctx, wsID)
		if err != nil {
			return nil, err
		}
		holding = make(map[uuid.UUID]bool, len(projects))
		for _, project := range projects {
			if project.FolderID.Valid {
				holding[project.FolderID.Bytes] = true
			}
		}
	}
	out := make([]ProjectFolder, 0, len(rows))
	for _, r := range rows {
		if holding == nil || holding[r.ID] {
			out = append(out, toProjectFolder(r))
		}
	}
	return out, nil
}

func (s *ProjectService) CreateFolder(ctx context.Context, wsID, actorID uuid.UUID, actorRole string, in CreateProjectFolderInput) (ProjectFolder, error) {
	if actorID == uuid.Nil || !CanAdministerWorkspace(actorRole) {
		return ProjectFolder{}, ErrProjectFolderForbidden
	}
	name, err := validateDisplayName(in.Name)
	if err != nil {
		return ProjectFolder{}, err
	}
	if err := validateProjectFolderPosition(in.Position); err != nil {
		return ProjectFolder{}, err
	}
	var out ProjectFolder
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if _, err := q.LockWorkspaceForWrite(ctx, wsID); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrProjectFolderNotFound
			}
			return fmt.Errorf("lock workspace for project folder creation: %w", err)
		}
		var pos int32
		if in.Position != nil {
			pos = *in.Position
		} else {
			next, err := q.NextProjectFolderPosition(ctx, wsID)
			if err != nil {
				return fmt.Errorf("next project folder position: %w", err)
			}
			pos = int32(next)
		}
		row, err := q.CreateProjectFolder(ctx, db.CreateProjectFolderParams{
			WorkspaceID: wsID,
			Name:        name,
			Position:    pos,
			CreatedBy:   actorID,
			CreatedAt:   s.now(),
		})
		if err != nil {
			return fmt.Errorf("create project folder: %w", err)
		}
		out = toProjectFolder(row)
		return nil
	})
	if err != nil {
		return ProjectFolder{}, err
	}
	s.publishByContext(ctx, wsID, EventProjectFolderChanged, out.ID)
	return out, nil
}

func (s *ProjectService) UpdateFolder(ctx context.Context, wsID, id, actorID uuid.UUID, actorRole string, in UpdateProjectFolderInput) (ProjectFolder, error) {
	if actorID == uuid.Nil {
		return ProjectFolder{}, ErrProjectFolderForbidden
	}
	if in.Name == nil && in.Position == nil {
		return ProjectFolder{}, ErrValidation{Field: "name", Message: "provide name or position to update"}
	}
	var cleanName *string
	if in.Name != nil {
		n, err := validateDisplayName(*in.Name)
		if err != nil {
			return ProjectFolder{}, err
		}
		cleanName = &n
	}
	if err := validateProjectFolderPosition(in.Position); err != nil {
		return ProjectFolder{}, err
	}
	var out ProjectFolder
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if _, err := q.LockWorkspaceForWrite(ctx, wsID); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrProjectFolderNotFound
			}
			return fmt.Errorf("lock workspace for project folder update: %w", err)
		}
		current, err := q.LockProjectFolderForWrite(ctx, db.LockProjectFolderForWriteParams{
			WorkspaceID: wsID,
			ID:          id,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrProjectFolderNotFound
		}
		if err != nil {
			return fmt.Errorf("lock project folder: %w", err)
		}
		if !CanAdministerWorkspace(actorRole) && current.CreatedBy != actorID {
			return ErrProjectFolderForbidden
		}
		name := current.Name
		if cleanName != nil {
			name = *cleanName
		}
		pos := current.Position
		if in.Position != nil {
			pos = *in.Position
		}
		updated, err := q.UpdateProjectFolder(ctx, db.UpdateProjectFolderParams{
			Name:        name,
			Position:    pos,
			UpdatedAt:   s.now(),
			WorkspaceID: wsID,
			ID:          id,
		})
		if err != nil {
			return fmt.Errorf("update project folder: %w", err)
		}
		out = toProjectFolder(updated)
		return nil
	})
	if err != nil {
		return ProjectFolder{}, err
	}
	s.publishByContext(ctx, wsID, EventProjectFolderChanged, out.ID)
	return out, nil
}

func (s *ProjectService) DeleteFolder(ctx context.Context, wsID, id, actorID uuid.UUID, actorRole string) error {
	if actorID == uuid.Nil {
		return ErrProjectFolderForbidden
	}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if _, err := q.LockWorkspaceForWrite(ctx, wsID); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrProjectFolderNotFound
			}
			return fmt.Errorf("lock workspace for project folder delete: %w", err)
		}
		current, err := q.LockProjectFolderForWrite(ctx, db.LockProjectFolderForWriteParams{
			WorkspaceID: wsID,
			ID:          id,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrProjectFolderNotFound
		}
		if err != nil {
			return fmt.Errorf("lock project folder for delete: %w", err)
		}
		if !CanAdministerWorkspace(actorRole) && current.CreatedBy != actorID {
			return ErrProjectFolderForbidden
		}
		if _, err := q.LockProjectsInFolder(ctx, db.LockProjectsInFolderParams{
			WorkspaceID: wsID,
			FolderID:    id,
		}); err != nil {
			return fmt.Errorf("lock projects in folder: %w", err)
		}
		if _, err := q.ClearProjectsFolder(ctx, db.ClearProjectsFolderParams{
			UpdatedAt:   s.now(),
			WorkspaceID: wsID,
			FolderID:    id,
		}); err != nil {
			return fmt.Errorf("clear projects folder: %w", err)
		}
		if _, err := q.DeleteProjectFolder(ctx, db.DeleteProjectFolderParams{
			WorkspaceID: wsID,
			ID:          id,
		}); err != nil {
			return fmt.Errorf("delete project folder: %w", err)
		}
		return nil
	})
	if err != nil {
		return err
	}
	s.publishByContext(ctx, wsID, EventProjectFolderChanged, id)
	return nil
}

func (s *ProjectService) ReorderFolders(ctx context.Context, wsID uuid.UUID, role string, ids []uuid.UUID) error {
	if !CanAdministerWorkspace(role) {
		return ErrProjectFolderForbidden
	}
	var changed []uuid.UUID
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if _, err := q.LockWorkspaceForWrite(ctx, wsID); err != nil {
			return fmt.Errorf("lock workspace for folder reorder: %w", err)
		}
		current, err := q.LockProjectFolderIDs(ctx, wsID)
		if err != nil {
			return fmt.Errorf("lock project folders: %w", err)
		}
		invalid := ErrValidation{Field: "folder_ids", Message: "include every workspace folder exactly once"}
		if ids == nil || len(ids) != len(current) {
			return invalid
		}
		remaining := make(map[uuid.UUID]bool, len(current))
		for _, id := range current {
			remaining[id] = true
		}
		for _, id := range ids {
			if !remaining[id] {
				return invalid
			}
			delete(remaining, id)
		}
		changed, err = q.ReorderProjectFolders(ctx, db.ReorderProjectFoldersParams{WorkspaceID: wsID, FolderIds: ids, UpdatedAt: s.now()})
		if err != nil {
			return fmt.Errorf("reorder project folders: %w", err)
		}
		return nil
	})
	if err == nil && len(changed) > 0 {
		// A folder event refreshes the entire ordered list.
		s.publishByContext(ctx, wsID, EventProjectFolderChanged, changed[0])
	}
	return err
}
