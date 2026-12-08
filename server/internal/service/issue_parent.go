package service

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

var ErrParentCycle = errors.New("an issue cannot have one of its descendants as its parent")

const issueChildrenLimit = 500

// lockIssueForUpdate requires the workspace lock when changing a parent.
func lockIssueForUpdate(ctx context.Context, q *db.Queries, row db.Issue, parent *pgtype.UUID) (db.Issue, error) {
	wsID := row.WorkspaceID
	if parent == nil || !parent.Valid {
		locked, err := q.LockIssueForWrite(ctx, db.LockIssueForWriteParams{WorkspaceID: wsID, ID: row.ID})
		if err != nil {
			return db.Issue{}, issueLookupError("lock issue for update", err)
		}
		return locked, nil
	}

	parentID := uuid.UUID(parent.Bytes)
	if parentID == row.ID {
		return db.Issue{}, ErrValidation{Field: "parent_id", Message: "an issue cannot be a parent of itself"}
	}
	ids, err := q.LockIssueSet(ctx, db.LockIssueSetParams{WorkspaceID: wsID, Ids: []uuid.UUID{row.ID, parentID}})
	if err != nil {
		return db.Issue{}, fmt.Errorf("lock issue and its proposed parent: %w", err)
	}
	if len(ids) != 2 {
		return db.Issue{}, ErrValidation{Field: "parent_id", Message: "parent must be an issue in this workspace"}
	}
	parentRow, err := q.GetIssue(ctx, db.GetIssueParams{WorkspaceID: wsID, ID: parentID})
	if errors.Is(err, pgx.ErrNoRows) {
		return db.Issue{}, ErrValidation{Field: "parent_id", Message: "parent must be an issue in this workspace"}
	}
	if err != nil {
		return db.Issue{}, fmt.Errorf("read locked parent issue: %w", err)
	}
	if err := checkIssueVisible(ctx, q, wsID, parentRow); err != nil {
		if errors.Is(err, ErrIssueNotFound) {
			return db.Issue{}, ErrValidation{Field: "parent_id", Message: "parent must be an issue in this workspace"}
		}
		return db.Issue{}, err
	}
	cycle, err := q.WouldCreateIssueParentCycle(ctx, db.WouldCreateIssueParentCycleParams{
		WorkspaceID: wsID, IssueID: row.ID, ParentID: parentID,
	})
	if err != nil {
		return db.Issue{}, fmt.Errorf("check issue parent cycle: %w", err)
	}
	if cycle {
		return db.Issue{}, ErrParentCycle
	}
	locked, err := q.GetIssue(ctx, db.GetIssueParams{WorkspaceID: wsID, ID: row.ID})
	if err != nil {
		return db.Issue{}, issueLookupError("read locked issue for update", err)
	}
	return locked, nil
}

func (s *IssueService) Children(ctx context.Context, wsID uuid.UUID, ref string) ([]Issue, bool, error) {
	var children []Issue
	var truncated bool
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		workspace, err := issueWorkspace(ctx, q, wsID)
		if err != nil {
			return err
		}
		parent, err := LoadIssue(ctx, q, workspace, ref)
		if err != nil {
			return err
		}
		rows, err := q.ListIssueChildren(ctx, db.ListIssueChildrenParams{
			WorkspaceID: wsID, ParentID: pgconv.UUID(parent.ID), PageSize: issueChildrenLimit + 1,
		})
		if err != nil {
			return fmt.Errorf("list issue children: %w", err)
		}
		truncated = len(rows) > issueChildrenLimit
		if truncated {
			rows = rows[:issueChildrenLimit]
		}
		ids := make([]uuid.UUID, 0, len(rows))
		for _, row := range rows {
			ids = append(ids, row.Issue.ID)
		}
		visible, err := visibleIssueFilter(ctx, q, wsID, ids)
		if err != nil {
			return err
		}
		children = make([]Issue, 0, len(rows))
		for _, row := range rows {
			if visible != nil && !visible[row.Issue.ID] {
				continue
			}
			children = append(children, issueDetails(workspace.IssuePrefix, row.Issue, row.SubIssueCount, row.SubIssueDoneCount))
		}
		if err := attachIssueDependencyCounts(ctx, q, wsID, children); err != nil {
			return err
		}
		if err := attachIssueLabels(ctx, q, wsID, children); err != nil {
			return err
		}
		return attachIssueTriageMeta(ctx, q, wsID, workspace.IssuePrefix, children)
	})
	return children, truncated, err
}
