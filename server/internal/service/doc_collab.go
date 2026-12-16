package service

import (
	"context"
	"slices"

	"errors"
	"fmt"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

type CollabDraftScope struct {
	Visibility  string     `json:"visibility"`
	OwnerUserID *uuid.UUID `json:"owner_user_id,omitempty"`
	ProjectID   *uuid.UUID `json:"project_id,omitempty"`
}

func BuildCollabDraftScope(visibility, createdByType string, createdByID uuid.UUID, project pgtype.UUID) CollabDraftScope {
	scope := CollabDraftScope{Visibility: visibility}
	if createdByType == ActorMember && createdByID != uuid.Nil {
		owner := createdByID
		scope.OwnerUserID = &owner
	}
	if project.Valid {
		pid := uuid.UUID(project.Bytes)
		scope.ProjectID = &pid
	}
	return scope
}

func SameCollabDraftScope(a, b CollabDraftScope) bool {
	if a.Visibility != b.Visibility {
		return false
	}
	aOwner := uuid.Nil
	if a.OwnerUserID != nil {
		aOwner = *a.OwnerUserID
	}
	bOwner := uuid.Nil
	if b.OwnerUserID != nil {
		bOwner = *b.OwnerUserID
	}
	if aOwner != bOwner {
		return false
	}
	aProj := uuid.Nil
	if a.ProjectID != nil {
		aProj = *a.ProjectID
	}
	bProj := uuid.Nil
	if b.ProjectID != nil {
		bProj = *b.ProjectID
	}
	return aProj == bProj
}

type CollabSnapshot struct {
	Content              string           `json:"content"`
	Revision             int32            `json:"revision"`
	StateRevision        int32            `json:"state_revision"`
	ScopeChangedRevision int32            `json:"scope_changed_revision"`
	State                []byte           `json:"state"`
	Epoch                uuid.UUID        `json:"epoch"`
	Scope                CollabDraftScope `json:"scope"`
}

func (s *DocService) CollabSnapshot(ctx context.Context, ws, id uuid.UUID) (CollabSnapshot, error) {
	return s.collabSnapshot(ctx, ws, id, false)
}

func (s *DocService) CollabRecoverSnapshot(ctx context.Context, ws, id uuid.UUID) (CollabSnapshot, error) {
	return s.collabSnapshot(ctx, ws, id, true)
}

func lockLiveDocWorkspace(ctx context.Context, q *db.Queries, ws uuid.UUID) error {
	if _, err := q.LockActiveWorkspaceForShare(ctx, ws); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrDocNotFound
		}
		return fmt.Errorf("lock live document workspace: %w", err)
	}
	return nil
}

func (s *DocService) collabSnapshot(ctx context.Context, ws, id uuid.UUID, allowArchived bool) (CollabSnapshot, error) {
	var snapshot CollabSnapshot
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if err := lockLiveDocWorkspace(ctx, q, ws); err != nil {
			return err
		}
		d, err := visibleDoc(ctx, q, ws, id, true)
		if err != nil {
			return err
		}
		if d.ArchivedAt.Valid && !allowArchived {
			return ErrDocArchived
		}
		if err = q.InitDocCollab(ctx, db.InitDocCollabParams{WorkspaceID: ws, DocID: id}); err != nil {
			return err
		}
		row, err := q.GetDocCollab(ctx, db.GetDocCollabParams{WorkspaceID: ws, DocID: id})
		scope := BuildCollabDraftScope(d.Visibility, d.CreatedByType, d.CreatedByID, d.ProjectID)
		snapshot = CollabSnapshot{
			Content:              NeutralDocMentions(d.Content),
			Revision:             d.Revision,
			Epoch:                row.Epoch,
			StateRevision:        row.Revision,
			ScopeChangedRevision: d.ScopeChangedRevision,
			State:                row.State,
			Scope:                scope,
		}
		return err
	})
	return snapshot, err
}

// WriterRange addresses half-open UTF-8 byte offsets in Content.
type WriterRange struct {
	Start int   `json:"start"`
	End   int   `json:"end"`
	Actor Actor `json:"actor"`
	Order int   `json:"order"`
}
type LiveSave struct {
	Proofs []struct {
		Token      string
		AcceptedAt int64
	} `json:"proofs"`
	ProofScopes  []CollabDraftScope `json:"-"`
	Epoch        uuid.UUID          `json:"epoch"`
	Revision     int32              `json:"revision"`
	Content      string             `json:"content"`
	State        []byte             `json:"state"`
	Contributors []Actor            `json:"contributors"`
	Writers      []WriterRange      `json:"writers"`
}

func (s *DocService) SaveLive(ctx context.Context, ws, id uuid.UUID, actor Actor, in LiveSave) (DocDetail, error) {
	if len(in.State) > 8<<20 {
		return DocDetail{}, ErrValidation{Field: "state", Message: "snapshot exceeds 8 MiB"}
	}
	if len(in.State) == 0 || in.Epoch == uuid.Nil {
		return DocDetail{}, ErrValidation{Field: "state", Message: "missing snapshot"}
	}
	if len(in.Contributors) > 0 {
		for _, writer := range in.Contributors {
			if writer.Type != ActorMember || writer.ID == uuid.Nil {
				return DocDetail{}, ErrValidation{Field: "contributors", Message: "invalid contributor"}
			}
		}
		actor = in.Contributors[len(in.Contributors)-1]
	}
	end := 0
	for _, r := range in.Writers {
		if !validRange(in.Content, r.Start, r.End, end) || !slices.Contains(in.Contributors, r.Actor) {
			return DocDetail{}, ErrValidation{Field: "writers", Message: "invalid writer range"}
		}
		end = r.End
	}
	// Neutralization changes label widths. Translate the two ordered streams
	// of endpoints into the offsets of the actual saved Markdown.
	if normalized, compact := neutralDocContent(in.Content); normalized != in.Content {
		var labels [][2]int
		scanMentions(in.Content, func(start, end int) { labels = append(labels, [2]int{start, end}) })
		idx, shift := 0, 0
		translate := func(pos int) int {
			for idx < len(labels) && labels[idx][1] <= pos {
				width := labels[idx][1] - labels[idx][0]
				replacement := 3
				if compact {
					replacement = min(3, width)
				}
				shift += replacement - width
				idx++
			}
			if idx < len(labels) && labels[idx][0] < pos {
				return labels[idx][0] + shift
			}
			return pos + shift
		}
		mapped := make([]WriterRange, 0, len(in.Writers))
		for _, r := range in.Writers {
			r.Start = translate(r.Start)
			r.End = translate(r.End)
			if r.End > r.Start {
				mapped = append(mapped, r)
			}
		}
		in.Writers = mapped
		in.Content = normalized
	}
	return s.Update(ctx, ws, id, actor, UpdateDocInput{ExpectedRevision: in.Revision, Content: &in.Content, live: &in})
}
func (in *LiveSave) persist(ctx context.Context, q *db.Queries, d DocDetail) error {
	count, err := q.SaveDocCollab(ctx, db.SaveDocCollabParams{WorkspaceID: d.WorkspaceID, DocID: d.ID, Revision: d.Revision, Epoch: in.Epoch, State: in.State})
	if err != nil {
		return err
	}
	if count == 0 {
		return &DocRevisionConflictError{Code: "stale_epoch", CurrentDoc: d}
	}
	return nil
}

type collabInternalUserKey struct{}

func WithCollabInternalUser(ctx context.Context, user uuid.UUID) context.Context {
	return context.WithValue(ctx, collabInternalUserKey{}, user)
}

func collabInternalUserFrom(ctx context.Context) (uuid.UUID, bool) {
	user, ok := ctx.Value(collabInternalUserKey{}).(uuid.UUID)
	return user, ok && user != uuid.Nil
}

func (s *DocService) CollabViewer(ctx context.Context, ws, user uuid.UUID) (context.Context, error) {
	m, err := s.queries.GetMember(ctx, db.GetMemberParams{WorkspaceID: ws, UserID: user})
	if errors.Is(err, pgx.ErrNoRows) {
		return ctx, ErrDocNotFound
	}
	return WithViewer(WithMemberActor(ctx, user), user, m.Role), err
}

type CollabHead struct {
	Archived     bool              `json:"archived"`
	Epoch        uuid.UUID         `json:"epoch"`
	Revision     int32             `json:"revision"`
	ContentBytes int32             `json:"content_bytes"`
	Scope        *CollabDraftScope `json:"scope,omitempty"`
}

func (s *DocService) CollabHead(ctx context.Context, ws, id uuid.UUID) (CollabHead, error) {
	var head CollabHead
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		row, e := q.DocCollabHead(ctx, db.DocCollabHeadParams{WorkspaceID: ws, ID: id})
		if errors.Is(e, pgx.ErrNoRows) {
			return ErrDocNotFound
		}
		if e != nil {
			return e
		}
		if e = visibleDocAccess(ctx, q, ws, id, row.Visibility, row.CreatedByType, row.CreatedByID, row.ProjectID); e != nil {
			return e
		}
		scope := BuildCollabDraftScope(row.Visibility, row.CreatedByType, row.CreatedByID, row.ProjectID)
		head = CollabHead{
			Archived:     row.Archived,
			Epoch:        row.Epoch,
			Revision:     row.Revision,
			ContentBytes: row.ContentBytes,
			Scope:        &scope,
		}
		return nil
	})
	return head, err
}

func (s *DocService) CurrentCollabEpoch(ctx context.Context, ws, id uuid.UUID) (uuid.UUID, error) {
	row, err := s.queries.DocCollabHead(ctx, db.DocCollabHeadParams{WorkspaceID: ws, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, nil
	}
	if err != nil {
		return uuid.Nil, err
	}
	return row.Epoch, nil
}

func (s *DocService) ProjectCollabHeads(ctx context.Context, ws, projectID uuid.UUID) ([]db.ListProjectDocCollabHeadsRow, error) {
	return s.queries.ListProjectDocCollabHeads(ctx, db.ListProjectDocCollabHeadsParams{
		WorkspaceID: ws,
		ProjectID:   pgconv.UUID(projectID),
	})
}

type RecoveredDraftAuthEntry struct {
	Scope        *CollabDraftScope
	Contributors []uuid.UUID
}

// AuthorizeRecoveredDrafts verifies in one snapshot that the viewer can read
// both the document's current state and each recovery archive's formation scope.
func (s *DocService) AuthorizeRecoveredDrafts(ctx context.Context, ws, id uuid.UUID, scopes []*CollabDraftScope) ([]bool, error) {
	entries := make([]RecoveredDraftAuthEntry, len(scopes))
	for i, scope := range scopes {
		entries[i] = RecoveredDraftAuthEntry{Scope: scope}
	}
	return s.AuthorizeRecoveredDraftEntries(ctx, ws, id, entries)
}

func (s *DocService) AuthorizeRecoveredDraftEntries(ctx context.Context, ws, id uuid.UUID, entries []RecoveredDraftAuthEntry) ([]bool, error) {
	var allowed []bool
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		doc, e := visibleDoc(ctx, q, ws, id, false)
		if e != nil {
			return e
		}
		_, viewerID := docViewer(ctx)
		if viewerID == uuid.Nil {
			if collabUser, ok := collabInternalUserFrom(ctx); ok {
				viewerID = collabUser
			}
		}
		allowed = make([]bool, len(entries))
		for i, entry := range entries {
			scope := entry.Scope
			var accessErr error
			switch {
			case scope == nil:
				accessErr = visibleDocAccess(ctx, q, ws, id, DocVisibilityPrivate, doc.CreatedByType, doc.CreatedByID, pgtype.UUID{})
			case scope.Visibility == DocVisibilityPrivate:
				if scope.OwnerUserID == nil || *scope.OwnerUserID == uuid.Nil {
					accessErr = ErrDocNotFound
				} else {
					accessErr = visibleDocAccess(ctx, q, ws, id, DocVisibilityPrivate, ActorMember, *scope.OwnerUserID, pgtype.UUID{})
				}
			case scope.Visibility == DocVisibilityWorkspace:
				if scope.ProjectID != nil && *scope.ProjectID != uuid.Nil {
					_, projErr := q.GetProject(ctx, db.GetProjectParams{WorkspaceID: ws, ID: *scope.ProjectID})
					switch {
					case projErr == nil:
						accessErr = visibleDocAccess(ctx, q, ws, id, DocVisibilityWorkspace, ActorMember, uuid.Nil, pgconv.UUIDPtr(scope.ProjectID))
					case errors.Is(projErr, pgx.ErrNoRows):
						// The project was physically deleted while retaining its documents.
						// Only active non-guest workspace members who were authenticated
						// contributors to the draft or created the document may recover it.
						role, roleErr := memberRole(ctx, q, ws, viewerID)
						if roleErr != nil {
							return roleErr
						}
						isContributor := viewerID != uuid.Nil && slices.Contains(entry.Contributors, viewerID)
						isOwner := viewerID != uuid.Nil && ((scope.OwnerUserID != nil && *scope.OwnerUserID == viewerID) ||
							(doc.CreatedByType == ActorMember && doc.CreatedByID == viewerID))
						if role == "" || role == RoleGuest || (!isContributor && !isOwner) {
							accessErr = ErrDocNotFound
						}
					default:
						return projErr
					}
				} else {
					accessErr = visibleDocAccess(ctx, q, ws, id, DocVisibilityWorkspace, ActorMember, uuid.Nil, pgtype.UUID{})
				}
			default:
				accessErr = ErrDocNotFound
			}
			if accessErr != nil && !errors.Is(accessErr, ErrDocNotFound) {
				return accessErr
			}
			allowed[i] = accessErr == nil
		}
		return nil
	})
	return allowed, err
}
