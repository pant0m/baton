package service

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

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
	var snapshot CollabSnapshot
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		d, err := visibleDoc(ctx, q, ws, id, true)
		if err != nil {
			return err
		}
		if err = q.InitDocCollab(ctx, db.InitDocCollabParams{WorkspaceID: ws, DocID: id}); err != nil {
			return err
		}
		row, err := q.GetDocCollab(ctx, db.GetDocCollabParams{WorkspaceID: ws, DocID: id})
		snapshot = CollabSnapshot{Content: d.Content, Revision: d.Revision, Epoch: row.Epoch, StateRevision: row.Revision, State: row.State}
		return err
	})
	return snapshot, err
}

type LiveSave struct {
	Epoch        uuid.UUID     `json:"epoch"`
	Revision     int32         `json:"revision"`
	Content      string        `json:"content"`
	State        []byte        `json:"state"`
	Contributors []Actor       `json:"contributors"`
	Writers      map[int]Actor `json:"writers"`
}

func (s *DocService) SaveLive(ctx context.Context, ws, id uuid.UUID, actor Actor, in LiveSave) (DocDetail, error) {
	if len(in.State) == 0 || in.Epoch == uuid.Nil {
		return DocDetail{}, ErrValidation{Field: "state", Message: "missing snapshot"}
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
	if d.Revision == in.Revision {
		return nil
	}
	if len(in.Contributors) == 0 {
		return ErrValidation{Field: "contributors", Message: "missing writers"}
	}
	for index, actor := range in.Writers {
		if index < 0 || index >= len(d.BlockAuthors) || !slices.Contains(in.Contributors, actor) {
			return ErrValidation{Field: "writers", Message: "invalid block writer"}
		}
		d.BlockAuthors[index] = BlockAuthor{Actor: actor, UpdatedAt: d.UpdatedAt}
	}
	authors, err := json.Marshal(d.BlockAuthors)
	if err != nil {
		return err
	}
	contributors, err := json.Marshal(in.Contributors)
	if err != nil {
		return err
	}
	return q.SetLiveAuthors(ctx, db.SetLiveAuthorsParams{WorkspaceID: d.WorkspaceID, DocID: d.ID, Revision: d.Revision, Contributors: contributors, BlockAuthors: authors})
}

func (s *DocService) CollabViewer(ctx context.Context, ws, user uuid.UUID) (context.Context, error) {
	m, err := s.queries.GetMember(ctx, db.GetMemberParams{WorkspaceID: ws, UserID: user})
	if errors.Is(err, pgx.ErrNoRows) {
		return ctx, ErrDocNotFound
	}
	return WithViewer(WithMemberActor(ctx, user), user, m.Role), err
}
