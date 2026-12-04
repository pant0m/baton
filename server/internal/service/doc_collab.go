package service

import (
	"context"
	"slices"

	"errors"
	"fmt"

	db "baton/server/pkg/db/generated"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type CollabSnapshot struct {
	Content       string    `json:"content"`
	Revision      int32     `json:"revision"`
	StateRevision int32     `json:"state_revision"`
	State         []byte    `json:"state"`
	Epoch         uuid.UUID `json:"epoch"`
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
		snapshot = CollabSnapshot{Content: NeutralDocMentions(d.Content), Revision: d.Revision, Epoch: row.Epoch, StateRevision: row.Revision, State: row.State}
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
	Epoch        uuid.UUID     `json:"epoch"`
	Revision     int32         `json:"revision"`
	Content      string        `json:"content"`
	State        []byte        `json:"state"`
	Contributors []Actor       `json:"contributors"`
	Writers      []WriterRange `json:"writers"`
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

func (s *DocService) CollabViewer(ctx context.Context, ws, user uuid.UUID) (context.Context, error) {
	m, err := s.queries.GetMember(ctx, db.GetMemberParams{WorkspaceID: ws, UserID: user})
	if errors.Is(err, pgx.ErrNoRows) {
		return ctx, ErrDocNotFound
	}
	return WithViewer(WithMemberActor(ctx, user), user, m.Role), err
}

type CollabHead struct {
	Archived     bool      `json:"archived"`
	Epoch        uuid.UUID `json:"epoch"`
	Revision     int32     `json:"revision"`
	ContentBytes int32     `json:"content_bytes"`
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
		if e = visibleDocProject(ctx, q, ws, row.ProjectID); e != nil {
			return e
		}
		head = CollabHead{Archived: row.Archived, Epoch: row.Epoch, Revision: row.Revision, ContentBytes: row.ContentBytes}
		return nil
	})
	return head, err
}
