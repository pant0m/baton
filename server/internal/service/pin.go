package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	db "baton/server/pkg/db/generated"
)

const pinLimit = 50

var (
	ErrPinNotFound   = errors.New("not found")
	ErrAlreadyPinned = errors.New("item is already pinned")
	ErrPinLimit      = errors.New("pin limit reached")
)

type Pin struct {
	db.Pin
	Title       string
	IssueNumber int32
	Icon        string
}

type PinService struct {
	eventSource
	pool    *pgxpool.Pool
	queries *db.Queries
	now     func() time.Time
}

func NewPinService(pool *pgxpool.Pool, queries *db.Queries, now func() time.Time) *PinService {
	return &PinService{pool: pool, queries: queries, now: now}
}

func (s *PinService) List(ctx context.Context, wsID, userID uuid.UUID) ([]Pin, error) {
	return listPins(ctx, s.queries, wsID, userID)
}

func listPins(ctx context.Context, q *db.Queries, wsID, userID uuid.UUID) ([]Pin, error) {
	rows, err := q.ListPins(ctx, db.ListPinsParams{WorkspaceID: wsID, UserID: userID})
	if err != nil {
		return nil, fmt.Errorf("list pins: %w", err)
	}
	pins := make([]Pin, 0, len(rows))
	for _, row := range rows {
		pins = append(pins, Pin{Pin: row.Pin, Title: row.Title, IssueNumber: row.IssueNumber, Icon: row.Icon})
	}
	return pins, nil
}

func (s *PinService) Create(ctx context.Context, wsID, userID uuid.UUID, itemType string, itemID uuid.UUID) (Pin, error) {
	var pin Pin
	err := s.withWrite(ctx, wsID, userID, func(q *db.Queries) error {
		switch itemType {
		case "issue":
			issue, err := q.LockPinIssueTarget(ctx, db.LockPinIssueTargetParams{WorkspaceID: wsID, ID: itemID})
			if err != nil {
				return pinTargetError(err)
			}
			if _, err := visibleIssue(ctx, q, wsID, itemID); err != nil {
				if errors.Is(err, ErrIssueNotFound) {
					return ErrPinNotFound
				}
				return err
			}
			pin.Title, pin.IssueNumber = issue.Title, issue.Number
		case "project":
			project, err := q.LockPinProjectTarget(ctx, db.LockPinProjectTargetParams{WorkspaceID: wsID, ID: itemID})
			if err != nil {
				return pinTargetError(err)
			}
			if _, err := visibleProject(ctx, q, wsID, itemID); err != nil {
				if errors.Is(err, ErrProjectNotFound) {
					return ErrPinNotFound
				}
				return err
			}
			pin.Title, pin.Icon = project.Name, project.Icon
		default:
			return ErrValidation{Field: "item_type", Message: "item_type must be issue or project"}
		}
		state, err := q.GetPinWriteState(ctx, db.GetPinWriteStateParams{
			WorkspaceID: wsID, UserID: userID, ItemType: itemType, ItemID: itemID,
		})
		if err != nil {
			return fmt.Errorf("load pin write state: %w", err)
		}
		if state.AlreadyPinned {
			return ErrAlreadyPinned
		}
		if state.PinCount >= pinLimit {
			return ErrPinLimit
		}
		pin.Pin, err = q.CreatePin(ctx, db.CreatePinParams{
			WorkspaceID: wsID, UserID: userID, ItemType: itemType, ItemID: itemID,
			Position: state.NextPosition, CreatedAt: s.now(),
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrAlreadyPinned
		}
		if err != nil {
			return fmt.Errorf("create pin: %w", err)
		}
		return nil
	})
	if err == nil {
		s.publishPin(wsID, userID)
	}
	return pin, err
}

func pinTargetError(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrPinNotFound
	}
	return fmt.Errorf("load pin target: %w", err)
}

func (s *PinService) Delete(ctx context.Context, wsID, userID uuid.UUID, itemType string, itemID uuid.UUID) error {
	err := s.withWrite(ctx, wsID, userID, func(q *db.Queries) error {
		affected, err := q.DeletePin(ctx, db.DeletePinParams{
			WorkspaceID: wsID, UserID: userID, ItemType: itemType, ItemID: itemID,
		})
		if err != nil {
			return fmt.Errorf("delete pin: %w", err)
		}
		if affected == 0 {
			return ErrPinNotFound
		}
		return nil
	})
	if err == nil {
		s.publishPin(wsID, userID)
	}
	return err
}

func (s *PinService) Reorder(ctx context.Context, wsID, userID uuid.UUID, ids []uuid.UUID) ([]Pin, error) {
	var pins []Pin
	var changed bool
	err := s.withWrite(ctx, wsID, userID, func(q *db.Queries) error {
		invalid := ErrValidation{Field: "ids", Message: "ids must contain each current pin exactly once"}
		current, err := q.ListPinIDs(ctx, db.ListPinIDsParams{WorkspaceID: wsID, UserID: userID})
		if err != nil {
			return fmt.Errorf("load pin ids for reorder: %w", err)
		}
		if len(current) != len(ids) {
			return invalid
		}
		remaining := make(map[uuid.UUID]int32, len(current))
		for _, row := range current {
			remaining[row.ID] = row.Position
		}
		for i, id := range ids {
			position, ok := remaining[id]
			if !ok {
				return invalid
			}
			changed = changed || position != int32(i)
			delete(remaining, id)
		}
		affected, err := q.ReorderPins(ctx, db.ReorderPinsParams{WorkspaceID: wsID, UserID: userID, Ids: ids})
		if err != nil {
			return fmt.Errorf("reorder pins: %w", err)
		}
		// A target deletion can remove pins without locking the member row.
		if affected != int64(len(ids)) {
			return invalid
		}
		pins, err = listPins(ctx, q, wsID, userID)
		return err
	})
	if err == nil && changed {
		s.publishPin(wsID, userID)
	}
	return pins, err
}

func (s *PinService) withWrite(ctx context.Context, wsID, userID uuid.UUID, write func(*db.Queries) error) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		_, err := q.LockPinMember(ctx, db.LockPinMemberParams{WorkspaceID: wsID, UserID: userID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotMember
		}
		if err != nil {
			return fmt.Errorf("lock pin member: %w", err)
		}
		return write(q)
	})
}

func (s *PinService) OnIssueDeleted(ctx context.Context, tx pgx.Tx, wsID, issueID uuid.UUID) error {
	return s.queries.WithTx(tx).DeletePinsForTarget(ctx, db.DeletePinsForTargetParams{
		WorkspaceID: wsID, ItemType: "issue", ItemID: issueID,
	})
}

func (s *PinService) OnProjectDeleted(ctx context.Context, tx pgx.Tx, wsID, projectID uuid.UUID) error {
	return s.queries.WithTx(tx).DeletePinsForTarget(ctx, db.DeletePinsForTargetParams{
		WorkspaceID: wsID, ItemType: "project", ItemID: projectID,
	})
}
