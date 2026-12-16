package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

type CreatePrivateDocInput struct {
	Title   string
	Content string
	Icon    string
}

type SetDocVisibilityInput struct {
	Visibility          string
	ExpectedRevision    int32
	SetProject          bool
	ProjectID           *uuid.UUID
	SetFolder           bool
	FolderID            *uuid.UUID
	CheckCollabEpoch    bool
	ExpectedCollabEpoch uuid.UUID
}

type CollabEpochMismatchError struct {
	CurrentEpoch uuid.UUID
}

func (e *CollabEpochMismatchError) Error() string {
	return fmt.Sprintf("collaborative epoch changed to %s", e.CurrentEpoch)
}

func (s *DocService) CreatePrivate(ctx context.Context, wsID uuid.UUID, actor Actor, in CreatePrivateDocInput) (DocDetail, error) {
	if _, ok := RunPrincipalFrom(ctx); ok {
		return DocDetail{}, RunForbidden("run tokens cannot create private documents; only a signed-in workspace member may create a private document")
	}
	if actor.Type != ActorMember || actor.ID == uuid.Nil {
		return DocDetail{}, errMissingActor
	}
	if actorIsGuest(ctx, actor) {
		return DocDetail{}, ErrDocVisibilityForbidden
	}
	title, err := validateDocTitle(in.Title)
	if err != nil {
		return DocDetail{}, err
	}
	content, err := validateDocContent(in.Content)
	if err != nil {
		return DocDetail{}, err
	}
	icon, err := validateDocIcon(in.Icon)
	if err != nil {
		return DocDetail{}, err
	}

	var out DocDetail
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if _, err := q.LockActiveMemberForShare(ctx, db.LockActiveMemberForShareParams{
			WorkspaceID: wsID,
			UserID:      actor.ID,
		}); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrDocNotFound
			}
			return fmt.Errorf("lock member for private doc create: %w", err)
		}
		memberRow, err := q.GetMember(ctx, db.GetMemberParams{WorkspaceID: wsID, UserID: actor.ID})
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrDocNotFound
			}
			return fmt.Errorf("read member role for private doc create: %w", err)
		}
		if memberRow.Role == RoleGuest {
			return ErrDocVisibilityForbidden
		}
		if _, err := q.LockActiveWorkspaceForShare(ctx, wsID); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrDocNotFound
			}
			return fmt.Errorf("lock workspace for private doc create: %w", err)
		}
		pos, err := q.NextDocPosition(ctx, db.NextDocPositionParams{
			WorkspaceID: wsID,
			Visibility:  DocVisibilityPrivate,
			ParentID:    pgtype.UUID{},
			FolderID:    pgtype.UUID{},
		})
		if err != nil {
			return fmt.Errorf("next private doc position: %w", err)
		}
		now := s.now()
		created, err := q.CreateDoc(ctx, db.CreateDocParams{
			WorkspaceID: wsID,
			ProjectID:   pgtype.UUID{},
			ParentID:    pgtype.UUID{},
			FolderID:    pgtype.UUID{},
			Title:       title,
			Content:     content,
			Icon:        icon,
			Visibility:  DocVisibilityPrivate,
			Position:    pos,
			ActorType:   actor.Type,
			ActorID:     actor.ID,
			Now:         now,
		})
		if err != nil {
			return fmt.Errorf("create private doc: %w", err)
		}
		if err := grantDocAttachments(ctx, q, wsID, created.ID, actor.ID, "", content, nil); err != nil {
			return err
		}
		rev, err := q.CreateDocRevision(ctx, db.CreateDocRevisionParams{
			WorkspaceID: wsID,
			DocID:       created.ID,
			Revision:    1,
			Title:       created.Title,
			Content:     created.Content,
			Summary:     "Initial version",
			AuthorType:  actor.Type,
			AuthorID:    actor.ID,
			CreatedAt:   now,
		})
		if err != nil {
			return fmt.Errorf("create initial private doc revision: %w", err)
		}
		out, err = finishDocRevision(ctx, q, created, rev, nil, nil)
		return err
	})
	if err != nil {
		return DocDetail{}, err
	}
	s.publish(wsID, actor, EventDocChanged, out.ID)
	return out, nil
}

func (s *DocService) SetVisibility(ctx context.Context, wsID, id uuid.UUID, actor Actor, in SetDocVisibilityInput) (DocDetail, error) {
	out, _, err := s.SetVisibilityWithMeta(ctx, wsID, id, actor, in)
	return out, err
}

func (s *DocService) SetVisibilityWithMeta(ctx context.Context, wsID, id uuid.UUID, actor Actor, in SetDocVisibilityInput) (DocDetail, bool, error) {
	if _, ok := RunPrincipalFrom(ctx); ok {
		return DocDetail{}, false, RunForbidden("run tokens cannot change document visibility; only a signed-in workspace member may do so")
	}
	if actor.Type != ActorMember || actor.ID == uuid.Nil {
		return DocDetail{}, false, errMissingActor
	}
	if actorIsGuest(ctx, actor) {
		return DocDetail{}, false, ErrDocVisibilityForbidden
	}
	visibility := strings.TrimSpace(in.Visibility)
	if visibility != DocVisibilityWorkspace && visibility != DocVisibilityPrivate {
		return DocDetail{}, false, ErrValidation{Field: "visibility", Message: "visibility must be workspace or private"}
	}
	if in.ExpectedRevision < 1 {
		return DocDetail{}, false, ErrValidation{Field: "expected_revision", Message: "expected_revision must be a positive integer"}
	}
	if visibility == DocVisibilityPrivate {
		if in.ProjectID != nil {
			return DocDetail{}, false, ErrValidation{Field: "project_id", Message: "private documents cannot belong to a project"}
		}
		if in.FolderID != nil {
			return DocDetail{}, false, ErrValidation{Field: "folder_id", Message: "private documents cannot belong to a folder"}
		}
	}

	var out DocDetail
	var changed bool
	var cancelledRuns []cancelledDiscussionRun
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if _, err := q.LockPinMember(ctx, db.LockPinMemberParams{WorkspaceID: wsID, UserID: actor.ID}); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrDocNotFound
			}
			return fmt.Errorf("lock member for doc visibility change: %w", err)
		}
		role, err := memberRole(ctx, q, wsID, actor.ID)
		if err != nil {
			return err
		}
		if role == "" || role == RoleGuest {
			return ErrDocVisibilityForbidden
		}
		if _, err := q.LockWorkspaceForWrite(ctx, wsID); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrDocNotFound
			}
			return fmt.Errorf("lock workspace for doc visibility change: %w", err)
		}
		if visibility == DocVisibilityWorkspace {
			if err := validateActiveDocFolder(ctx, q, wsID, in.FolderID); err != nil {
				return err
			}
			if in.ProjectID != nil {
				if *in.ProjectID == uuid.Nil {
					return ErrValidation{Field: "project_id", Message: "project must belong to this workspace"}
				}
				if err := visibleDocProject(ctx, q, wsID, pgconv.UUID(*in.ProjectID)); err != nil {
					return err
				}
				if _, err := q.GetProject(ctx, db.GetProjectParams{WorkspaceID: wsID, ID: *in.ProjectID}); err != nil {
					if errors.Is(err, pgx.ErrNoRows) {
						return ErrValidation{Field: "project_id", Message: "project must belong to this workspace"}
					}
					return fmt.Errorf("validate doc project: %w", err)
				}
			}
		}

		current, err := visibleDoc(ctx, q, wsID, id, true)
		if err != nil {
			return err
		}
		if current.CreatedByType != ActorMember || current.CreatedByID != actor.ID {
			return ErrDocVisibilityForbidden
		}
		if current.ArchivedAt.Valid {
			return ErrDocArchived
		}
		if in.CheckCollabEpoch {
			headRow, headErr := q.DocCollabHead(ctx, db.DocCollabHeadParams{WorkspaceID: wsID, ID: id})
			if errors.Is(headErr, pgx.ErrNoRows) {
				return ErrDocNotFound
			}
			if headErr != nil {
				return fmt.Errorf("verify collaborative epoch for visibility change: %w", headErr)
			}
			if headRow.Epoch != in.ExpectedCollabEpoch {
				return &CollabEpochMismatchError{CurrentEpoch: headRow.Epoch}
			}
		}
		if current.Revision != in.ExpectedRevision {
			return &DocRevisionConflictError{CurrentDoc: toDocDetail(current)}
		}
		folderParam := pgconv.UUIDPtr(in.FolderID)
		projectParam := pgconv.UUIDPtr(in.ProjectID)
		if current.Visibility == DocVisibilityWorkspace && visibility == DocVisibilityWorkspace {
			if !in.SetProject {
				projectParam = current.ProjectID
			}
			if !in.SetFolder {
				folderParam = current.FolderID
			}
		}
		if current.Visibility == visibility &&
			(visibility == DocVisibilityPrivate ||
				(current.ProjectID == projectParam && current.FolderID == folderParam)) {
			out = toDocDetail(current)
			rev, err := q.GetDocRevision(ctx, db.GetDocRevisionParams{WorkspaceID: wsID, DocID: id, Revision: current.Revision})
			if err != nil {
				return err
			}
			out.BlockAuthors, err = revisionAuthors(rev)
			return err
		}

		if visibility == DocVisibilityPrivate {
			hasChildren, err := q.DocHasChildren(ctx, db.DocHasChildrenParams{WorkspaceID: wsID, DocID: id})
			if err != nil {
				return fmt.Errorf("check doc children for private visibility: %w", err)
			}
			if hasChildren {
				return ErrDocPrivateHasChildren
			}
			inUse, err := q.IsDocReferencedByDeliverable(ctx, db.IsDocReferencedByDeliverableParams{
				WorkspaceID: wsID,
				DocID:       id,
			})
			if err != nil {
				return fmt.Errorf("check doc deliverables for private visibility: %w", err)
			}
			if inUse {
				return ErrDocInUse
			}
		}

		pos, err := q.NextDocPosition(ctx, db.NextDocPositionParams{
			WorkspaceID: wsID,
			Visibility:  visibility,
			ParentID:    pgtype.UUID{},
			FolderID:    folderParam,
		})
		if err != nil {
			return fmt.Errorf("next doc position for visibility change: %w", err)
		}
		now := s.now()
		updated, err := q.SetDocVisibility(ctx, db.SetDocVisibilityParams{
			Visibility:       visibility,
			ProjectID:        projectParam,
			FolderID:         folderParam,
			Position:         pos,
			UpdatedByType:    actor.Type,
			UpdatedByID:      actor.ID,
			UpdatedAt:        now,
			WorkspaceID:      wsID,
			ID:               id,
			ExpectedRevision: in.ExpectedRevision,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			latest, latestErr := visibleDoc(ctx, q, wsID, id, true)
			if latestErr != nil {
				return latestErr
			}
			return &DocRevisionConflictError{CurrentDoc: toDocDetail(latest)}
		}
		if err != nil {
			return fmt.Errorf("set doc visibility: %w", err)
		}
		if err := q.BumpDocCollabEpoch(ctx, db.BumpDocCollabEpochParams{WorkspaceID: wsID, DocID: id}); err != nil {
			return fmt.Errorf("bump doc collab epoch: %w", err)
		}
		rev, err := q.CreateDocRevision(ctx, db.CreateDocRevisionParams{
			WorkspaceID: wsID,
			DocID:       updated.ID,
			Revision:    updated.Revision,
			Title:       updated.Title,
			Content:     updated.Content,
			Summary:     "",
			AuthorType:  actor.Type,
			AuthorID:    actor.ID,
			CreatedAt:   now,
		})
		if err != nil {
			return fmt.Errorf("create doc revision for visibility change: %w", err)
		}
		out, err = finishDocRevision(ctx, q, updated, rev, nil, nil)
		if err != nil {
			return err
		}

		if visibility == DocVisibilityPrivate {
			cancelledRuns, err = settleReclaimedDocDiscussionsTx(ctx, q, wsID, id, actor.ID, now)
			if err != nil {
				return err
			}
			if _, err := q.DeleteNonCreatorDocInboxItems(ctx, db.DeleteNonCreatorDocInboxItemsParams{
				WorkspaceID: wsID,
				DocIDText:   id.String(),
				CreatorID:   actor.ID,
			}); err != nil {
				return fmt.Errorf("delete non-creator doc inbox items on reclaim: %w", err)
			}
		}

		changed = true
		return nil
	})
	if err != nil {
		return DocDetail{}, false, err
	}
	if changed {
		s.publishCancelledDiscussionRuns(actor, cancelledRuns)
		s.publish(wsID, actor, EventDocChanged, out.ID)
		s.publish(wsID, Actor{}, EventDocAccessChanged, nil)
	}
	return out, changed, nil
}

func settleReclaimedDocDiscussionsTx(ctx context.Context, q *db.Queries, wsID, docID, creatorID uuid.UUID, now time.Time) ([]cancelledDiscussionRun, error) {
	chats, err := q.LockDocThreadChats(ctx, db.LockDocThreadChatsParams{
		WorkspaceID: wsID,
		DocID:       pgconv.UUID(docID),
	})
	if err != nil {
		return nil, fmt.Errorf("lock doc thread chats on reclaim: %w", err)
	}
	if len(chats) == 0 {
		return nil, nil
	}
	if err := q.UnlinkNonOwnerDocThreadChats(ctx, db.UnlinkNonOwnerDocThreadChatsParams{
		WorkspaceID: wsID,
		DocID:       pgconv.UUID(docID),
		OwnerUserID: creatorID,
	}); err != nil {
		return nil, fmt.Errorf("unlink non-creator doc thread chats: %w", err)
	}
	chatIDs := make([]uuid.UUID, 0, len(chats))
	ownerByChat := make(map[uuid.UUID]uuid.UUID, len(chats))
	audiences := make(map[uuid.UUID]*uuid.UUID, len(chats))
	for _, chat := range chats {
		chatIDs = append(chatIDs, chat.ID)
		ownerByChat[chat.ID] = chat.OwnerUserID
		audiences[chat.ID] = chatAudience(chat)
	}
	runs, err := q.LockActiveRunsByChats(ctx, db.LockActiveRunsByChatsParams{
		WorkspaceID: wsID,
		ChatIds:     chatIDs,
	})
	if err != nil {
		return nil, fmt.Errorf("lock active doc discussion runs on reclaim: %w", err)
	}
	var cancelled []cancelledDiscussionRun
	for _, run := range runs {
		chatOwner := ownerByChat[run.ChatID.Bytes]
		nonCreatorTrigger := run.TriggeredByType == ActorMember && run.TriggeredByID != creatorID
		if chatOwner == creatorID && !nonCreatorTrigger {
			continue
		}
		saved, err := cancelRunTx(ctx, q, run, now)
		if err != nil {
			return nil, err
		}
		cancelled = append(cancelled, cancelledDiscussionRun{
			run:      saved,
			audience: audiences[saved.ChatID.Bytes],
		})
	}
	if err := terminalizeCancelledDiscussionInputsTx(ctx, q, wsID, cancelled, now); err != nil {
		return nil, err
	}
	return cancelled, nil
}

func (s *DocService) NudgePurgeWorker() {
	if s == nil || s.purgeNudge == nil {
		return
	}
	select {
	case s.purgeNudge <- struct{}{}:
	default:
	}
}

func (s *DocService) PurgePendingDoc(ctx context.Context, wsID, docID uuid.UUID) error {
	var cancelledRuns []cancelledDiscussionRun
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if _, err := q.LockActiveWorkspaceForShare(ctx, wsID); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			return fmt.Errorf("lock workspace for pending doc purge: %w", err)
		}
		doc, err := q.LockPurgePendingDoc(ctx, db.LockPurgePendingDocParams{
			WorkspaceID: wsID,
			ID:          docID,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("lock pending doc for purge: %w", err)
		}
		cancelledRuns, err = cancelDocThreadRunsTx(ctx, q, wsID, doc.ID, nil, s.now())
		if err != nil {
			return err
		}
		if err := q.DeleteDocCommentsByDoc(ctx, db.DeleteDocCommentsByDocParams{
			WorkspaceID: wsID,
			DocID:       doc.ID,
		}); err != nil {
			return fmt.Errorf("purge pending doc comments: %w", err)
		}
		if err := q.DeleteDocRevisionsByDoc(ctx, db.DeleteDocRevisionsByDocParams{
			WorkspaceID: wsID,
			DocID:       doc.ID,
		}); err != nil {
			return fmt.Errorf("purge pending doc revisions: %w", err)
		}
		if err := q.DeleteDocCollab(ctx, db.DeleteDocCollabParams{
			WorkspaceID: wsID,
			DocID:       doc.ID,
		}); err != nil {
			return fmt.Errorf("purge pending doc collab: %w", err)
		}
		if err := q.DeleteDocumentAttachmentGrants(ctx, db.DeleteDocumentAttachmentGrantsParams{
			WorkspaceID: wsID,
			DocID:       doc.ID,
		}); err != nil {
			return fmt.Errorf("purge pending doc attachment grants: %w", err)
		}
		if err := q.DeleteDocInboxItems(ctx, db.DeleteDocInboxItemsParams{
			WorkspaceID: wsID,
			DocIDText:   doc.ID.String(),
		}); err != nil {
			return fmt.Errorf("purge pending doc inbox items: %w", err)
		}
		if err := q.DeleteDoc(ctx, db.DeleteDocParams{
			WorkspaceID: wsID,
			ID:          doc.ID,
		}); err != nil {
			return fmt.Errorf("delete pending doc: %w", err)
		}
		return nil
	})
	if err != nil {
		return err
	}
	s.publishCancelledDiscussionRuns(Actor{}, cancelledRuns)
	return nil
}

func (s *DocService) PurgePendingDocs(ctx context.Context) error {
	var failures []error
	for ctx.Err() == nil {
		rows, err := s.queries.ListPurgePendingDocs(ctx, 50)
		if err != nil {
			return fmt.Errorf("list purge-pending docs: %w", err)
		}
		if len(rows) == 0 {
			break
		}
		progressed := false
		for _, row := range rows {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err := s.PurgePendingDoc(ctx, row.WorkspaceID, row.ID); err != nil {
				failures = append(failures, fmt.Errorf("purge pending doc %s: %w", row.ID, err))
			} else {
				progressed = true
			}
		}
		if !progressed {
			break
		}
	}
	return errors.Join(failures...)
}

func (s *DocService) StartPurgeWorker(ctx context.Context, logger *slog.Logger) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for ctx.Err() == nil {
			if err := s.PurgePendingDocs(ctx); err != nil && ctx.Err() == nil && logger != nil {
				logger.Error("purge pending private documents", "error", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			case <-s.purgeNudge:
			}
		}
	}()
	return done
}
