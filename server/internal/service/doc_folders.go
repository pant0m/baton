package service

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

const (
	maxDocFolderDepth     = maxDocTreeDepth
	maxDocFolderNameRunes = 200
)

var ErrDocFolderNotFound = errors.New("document folder not found")

type DocFolder struct {
	ID            uuid.UUID  `json:"id"`
	WorkspaceID   uuid.UUID  `json:"workspace_id"`
	ParentID      *uuid.UUID `json:"parent_id"`
	Name          string     `json:"name"`
	Position      float64    `json:"position"`
	CreatedByType string     `json:"created_by_type"`
	CreatedByID   uuid.UUID  `json:"created_by_id"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
}

type CreateDocFolderInput struct {
	Name     string
	ParentID *uuid.UUID
	Position *float64
}

type UpdateDocFolderInput struct {
	Name     *string
	Position *float64
}

type MoveDocFolderInput struct {
	ParentID *uuid.UUID
	Position *float64
}

func toDocFolder(row db.DocFolder) DocFolder {
	return DocFolder{
		ID:            row.ID,
		WorkspaceID:   row.WorkspaceID,
		ParentID:      pgconv.PtrUUID(row.ParentID),
		Name:          row.Name,
		Position:      row.Position,
		CreatedByType: row.CreatedByType,
		CreatedByID:   row.CreatedByID,
		CreatedAt:     row.CreatedAt,
		UpdatedAt:     row.UpdatedAt,
	}
}

func validateDocFolderName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" || !utf8.ValidString(name) || utf8.RuneCountInString(name) > maxDocFolderNameRunes || strings.ContainsFunc(name, unicode.IsControl) {
		return "", ErrValidation{Field: "name", Message: "name must be 1 to 200 characters without control characters"}
	}
	return name, nil
}

func validateDocFolderPosition(pos *float64) error {
	if pos != nil && (math.IsNaN(*pos) || math.IsInf(*pos, 0)) {
		return ErrValidation{Field: "position", Message: "position must be finite"}
	}
	return nil
}

func validateDocFolderTreePlacement(rows []db.ListWorkspaceDocFolderParentsRow, movingID uuid.UUID, newParentID *uuid.UUID) error {
	parentOf := make(map[uuid.UUID]pgtype.UUID, len(rows))
	childrenOf := make(map[uuid.UUID][]uuid.UUID, len(rows))
	for _, r := range rows {
		parentOf[r.ID] = r.ParentID
		if r.ParentID.Valid && r.ID != movingID {
			childrenOf[r.ParentID.Bytes] = append(childrenOf[r.ParentID.Bytes], r.ID)
		}
	}

	ancestors := 0
	if newParentID != nil {
		if *newParentID == uuid.Nil {
			return ErrValidation{Field: "parent_id", Message: "parent folder not found"}
		}
		if movingID != uuid.Nil && *newParentID == movingID {
			return ErrValidation{Field: "parent_id", Message: "cannot move a folder into itself"}
		}
		if _, exists := parentOf[*newParentID]; !exists {
			return ErrValidation{Field: "parent_id", Message: "parent folder must belong to this workspace"}
		}
		visited := make(map[uuid.UUID]struct{}, maxDocFolderDepth+2)
		cur := *newParentID
		for {
			if movingID != uuid.Nil && cur == movingID {
				return ErrValidation{Field: "parent_id", Message: "cannot move a folder into its own descendant"}
			}
			if _, seen := visited[cur]; seen {
				return ErrValidation{Field: "parent_id", Message: "folder hierarchy contains a cycle"}
			}
			visited[cur] = struct{}{}
			ancestors++
			if ancestors >= maxDocFolderDepth {
				return ErrValidation{Field: "parent_id", Message: "folder tree depth cannot exceed 32"}
			}
			next, exists := parentOf[cur]
			if !exists || !next.Valid {
				break
			}
			cur = next.Bytes
		}
	}

	subtreeHeight := 1
	if movingID != uuid.Nil {
		type item struct {
			id    uuid.UUID
			depth int
		}
		seen := map[uuid.UUID]struct{}{movingID: {}}
		queue := []item{{id: movingID, depth: 1}}
		for len(queue) > 0 {
			cur := queue[0]
			queue = queue[1:]
			if cur.depth > subtreeHeight {
				subtreeHeight = cur.depth
			}
			for _, child := range childrenOf[cur.id] {
				if _, ok := seen[child]; ok {
					continue
				}
				seen[child] = struct{}{}
				queue = append(queue, item{id: child, depth: cur.depth + 1})
			}
		}
	}

	if ancestors+subtreeHeight > maxDocFolderDepth {
		return ErrValidation{Field: "parent_id", Message: "folder tree depth cannot exceed 32"}
	}
	return nil
}

func validateActiveDocFolder(ctx context.Context, q *db.Queries, wsID uuid.UUID, folderID *uuid.UUID) error {
	if folderID == nil {
		return nil
	}
	if *folderID == uuid.Nil {
		return ErrValidation{Field: "folder_id", Message: "folder must belong to this workspace"}
	}
	if _, err := q.GetDocFolder(ctx, db.GetDocFolderParams{WorkspaceID: wsID, ID: *folderID}); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrValidation{Field: "folder_id", Message: "folder must belong to this workspace"}
		}
		return fmt.Errorf("validate doc folder: %w", err)
	}
	return nil
}

func (s *DocService) ListFolders(ctx context.Context, wsID uuid.UUID) ([]DocFolder, error) {
	if run, ok := RunPrincipalFrom(ctx); ok && run.WorkspaceID != wsID {
		return nil, runWorkspaceForbidden(run.WorkspaceID)
	}
	rows, err := s.queries.ListDocFolders(ctx, wsID)
	if err != nil {
		return nil, fmt.Errorf("list doc folders: %w", err)
	}
	keep := func(db.DocFolder) bool { return true }
	if viewer, ok := ViewerFromContext(ctx); ok && viewerIsGuest(ctx) {
		// A guest sees the folders that lead to their documents and no other names.
		docs, err := s.queries.ListDocs(ctx, db.ListDocsParams{WorkspaceID: wsID, IncludeArchived: true, FilterViewer: true, ViewerUserID: viewer.UserID})
		if err != nil {
			return nil, fmt.Errorf("list guest documents for folders: %w", err)
		}
		parents := make(map[uuid.UUID]uuid.UUID, len(rows))
		for _, r := range rows {
			if r.ParentID.Valid {
				parents[r.ID] = r.ParentID.Bytes
			}
		}
		visible := map[uuid.UUID]bool{}
		for _, doc := range docs {
			for folder := doc.FolderID; folder.Valid && !visible[folder.Bytes]; {
				visible[folder.Bytes] = true
				parent, ok := parents[folder.Bytes]
				folder = pgtype.UUID{Bytes: parent, Valid: ok}
			}
		}
		keep = func(r db.DocFolder) bool { return visible[r.ID] }
	}
	out := make([]DocFolder, 0, len(rows))
	for _, r := range rows {
		if keep(r) {
			out = append(out, toDocFolder(r))
		}
	}
	return out, nil
}

func (s *DocService) CreateFolder(ctx context.Context, wsID uuid.UUID, actor Actor, in CreateDocFolderInput) (DocFolder, error) {
	if err := checkDocWorkspaceActor(ctx, wsID, actor); err != nil {
		return DocFolder{}, err
	}
	name, err := validateDocFolderName(in.Name)
	if err != nil {
		return DocFolder{}, err
	}
	if err := validateDocFolderPosition(in.Position); err != nil {
		return DocFolder{}, err
	}

	var out DocFolder
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if _, err := q.LockActiveWorkspaceForShare(ctx, wsID); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrDocFolderNotFound
			}
			return fmt.Errorf("lock workspace for doc folder create: %w", err)
		}
		if in.ParentID != nil {
			parents, err := q.ListWorkspaceDocFolderParents(ctx, wsID)
			if err != nil {
				return fmt.Errorf("list doc folder hierarchy: %w", err)
			}
			if err := validateDocFolderTreePlacement(parents, uuid.Nil, in.ParentID); err != nil {
				return err
			}
		}
		parentParam := pgconv.UUIDPtr(in.ParentID)
		pos := 0.0
		if in.Position != nil {
			pos = *in.Position
		} else {
			pos, err = q.NextDocFolderPosition(ctx, db.NextDocFolderPositionParams{
				WorkspaceID: wsID,
				ParentID:    parentParam,
			})
			if err != nil {
				return fmt.Errorf("next doc folder position: %w", err)
			}
		}
		created, err := q.CreateDocFolder(ctx, db.CreateDocFolderParams{
			WorkspaceID: wsID,
			ParentID:    parentParam,
			Name:        name,
			Position:    pos,
			ActorType:   actor.Type,
			ActorID:     actor.ID,
			Now:         s.now(),
		})
		if err != nil {
			return fmt.Errorf("create doc folder: %w", err)
		}
		if err := fenceRunTokenWrite(ctx, q, wsID, s.now); err != nil {
			return err
		}
		out = toDocFolder(created)
		return nil
	})
	if err != nil {
		return DocFolder{}, err
	}
	s.publish(wsID, actor, EventDocFolderChanged, out.ID)
	return out, nil
}

func (s *DocService) UpdateFolder(ctx context.Context, wsID, id uuid.UUID, actor Actor, in UpdateDocFolderInput) (DocFolder, error) {
	if err := checkDocWorkspaceActor(ctx, wsID, actor); err != nil {
		return DocFolder{}, err
	}
	if in.Name == nil && in.Position == nil {
		return DocFolder{}, ErrValidation{Field: "name", Message: "expected name or position"}
	}
	var newName *string
	if in.Name != nil {
		n, err := validateDocFolderName(*in.Name)
		if err != nil {
			return DocFolder{}, err
		}
		newName = &n
	}
	if err := validateDocFolderPosition(in.Position); err != nil {
		return DocFolder{}, err
	}

	var out DocFolder
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if _, err := q.LockActiveWorkspaceForShare(ctx, wsID); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrDocFolderNotFound
			}
			return fmt.Errorf("lock workspace for doc folder update: %w", err)
		}
		current, err := q.LockDocFolderForWrite(ctx, db.LockDocFolderForWriteParams{
			WorkspaceID: wsID,
			ID:          id,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrDocFolderNotFound
		}
		if err != nil {
			return fmt.Errorf("lock doc folder for update: %w", err)
		}
		name := current.Name
		if newName != nil {
			name = *newName
		}
		pos := current.Position
		if in.Position != nil {
			pos = *in.Position
		}
		updated, err := q.UpdateDocFolder(ctx, db.UpdateDocFolderParams{
			Name:        name,
			Position:    pos,
			UpdatedAt:   s.now(),
			WorkspaceID: wsID,
			ID:          id,
		})
		if err != nil {
			return fmt.Errorf("update doc folder: %w", err)
		}
		if err := fenceRunTokenWrite(ctx, q, wsID, s.now); err != nil {
			return err
		}
		out = toDocFolder(updated)
		return nil
	})
	if err != nil {
		return DocFolder{}, err
	}
	s.publish(wsID, actor, EventDocFolderChanged, out.ID)
	return out, nil
}

func (s *DocService) MoveFolder(ctx context.Context, wsID, id uuid.UUID, actor Actor, in MoveDocFolderInput) (DocFolder, error) {
	if err := checkDocWorkspaceActor(ctx, wsID, actor); err != nil {
		return DocFolder{}, err
	}
	if err := validateDocFolderPosition(in.Position); err != nil {
		return DocFolder{}, err
	}
	if in.ParentID != nil && *in.ParentID == id {
		return DocFolder{}, ErrValidation{Field: "parent_id", Message: "cannot move a folder into itself"}
	}

	var out DocFolder
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if _, err := q.LockWorkspaceForWrite(ctx, wsID); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrDocFolderNotFound
			}
			return fmt.Errorf("lock workspace for doc folder move: %w", err)
		}
		if _, err := q.LockDocFolderForWrite(ctx, db.LockDocFolderForWriteParams{
			WorkspaceID: wsID,
			ID:          id,
		}); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrDocFolderNotFound
			}
			return fmt.Errorf("lock doc folder for move: %w", err)
		}
		parents, err := q.ListWorkspaceDocFolderParents(ctx, wsID)
		if err != nil {
			return fmt.Errorf("list doc folder hierarchy: %w", err)
		}
		if err := validateDocFolderTreePlacement(parents, id, in.ParentID); err != nil {
			return err
		}
		parentParam := pgconv.UUIDPtr(in.ParentID)
		pos := 0.0
		if in.Position != nil {
			pos = *in.Position
		} else {
			pos, err = q.NextDocFolderPosition(ctx, db.NextDocFolderPositionParams{
				WorkspaceID: wsID,
				ParentID:    parentParam,
			})
			if err != nil {
				return fmt.Errorf("next doc folder position: %w", err)
			}
		}
		moved, err := q.MoveDocFolder(ctx, db.MoveDocFolderParams{
			ParentID:    parentParam,
			Position:    pos,
			UpdatedAt:   s.now(),
			WorkspaceID: wsID,
			ID:          id,
		})
		if err != nil {
			return fmt.Errorf("move doc folder: %w", err)
		}
		if err := fenceRunTokenWrite(ctx, q, wsID, s.now); err != nil {
			return err
		}
		out = toDocFolder(moved)
		return nil
	})
	if err != nil {
		return DocFolder{}, err
	}
	s.publish(wsID, actor, EventDocFolderChanged, out.ID)
	return out, nil
}

// DeleteFolder soft-deletes a folder (human-only) and atomically promotes its
// direct child folders and documents up to the deleted folder's parent (or root).
func (s *DocService) DeleteFolder(ctx context.Context, wsID, id uuid.UUID, actor Actor, role string) error {
	if err := checkDocWorkspaceActor(ctx, wsID, actor); err != nil {
		return err
	}
	if actor.Type == ActorAgent {
		return RunForbidden("run tokens cannot delete document folders; only a signed-in workspace member may delete a folder")
	}

	var movedDocs int64
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if _, err := q.LockWorkspaceForWrite(ctx, wsID); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrDocFolderNotFound
			}
			return fmt.Errorf("lock workspace for doc folder delete: %w", err)
		}
		folder, err := q.LockDocFolderForWrite(ctx, db.LockDocFolderForWriteParams{
			WorkspaceID: wsID,
			ID:          id,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrDocFolderNotFound
		}
		if err != nil {
			return fmt.Errorf("lock doc folder for delete: %w", err)
		}
		allowed, err := canDeleteDocResource(ctx, q, wsID, folder.CreatedByType, folder.CreatedByID, actor, role)
		if err != nil {
			return err
		}
		if !allowed {
			return ErrDocDeleteForbidden
		}
		now := s.now()
		if err := q.ReparentDocFolderChildren(ctx, db.ReparentDocFolderChildrenParams{
			NewParentID: folder.ParentID,
			UpdatedAt:   now,
			WorkspaceID: wsID,
			FolderID:    id,
		}); err != nil {
			return fmt.Errorf("reparent doc folder children: %w", err)
		}
		movedDocs, err = q.ReparentFolderDocs(ctx, db.ReparentFolderDocsParams{
			NewFolderID: folder.ParentID,
			UpdatedAt:   now,
			WorkspaceID: wsID,
			FolderID:    id,
		})
		if err != nil {
			return fmt.Errorf("reparent folder docs: %w", err)
		}
		if err := q.SoftDeleteDocFolder(ctx, db.SoftDeleteDocFolderParams{
			DeletedAt:   pgconv.Timestamptz(now),
			WorkspaceID: wsID,
			ID:          id,
		}); err != nil {
			return fmt.Errorf("soft delete doc folder: %w", err)
		}
		return nil
	})
	if err != nil {
		return err
	}
	s.publish(wsID, actor, EventDocFolderChanged, id)
	if movedDocs > 0 {
		s.publish(wsID, Actor{}, EventDocAccessChanged, nil)
	}
	return nil
}
