package service

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

type IssueListInput struct {
	ProjectID, AssigneeID, ParentID      pgtype.UUID
	AssigneeType                         string
	CreatorID, LabelID                   pgtype.UUID
	CreatorType                          string
	WithoutProject, WithoutAssignee      bool
	StatusKeys                           []string
	Priority, Query, Sort, Order, Cursor string
	TypeKey                              string
	CreatedWindow, UpdatedWindow         string
	CreatedAfter, UpdatedAfter           pgtype.Timestamptz
	Limit                                int32
}

type issueCursor struct {
	Version   int       `json:"v"`
	Workspace uuid.UUID `json:"workspace_id"`
	Sort      string    `json:"sort"`
	Direction int32     `json:"direction"`
	Primary   float64   `json:"primary"`
	Value     int64     `json:"value"`
	Position  float64   `json:"position"`
	ID        uuid.UUID `json:"id"`
}

func (s *IssueService) List(ctx context.Context, wsID uuid.UUID, in IssueListInput) ([]Issue, *string, error) {
	sortKey, direction, err := issueListOrder(in.Sort, in.Order)
	if err != nil {
		return nil, nil, err
	}
	if in.Limit == 0 {
		in.Limit = 50
	}
	if in.Limit < 1 || in.Limit > 200 {
		return nil, nil, ErrValidation{Field: "limit", Message: "limit must be 1 to 200"}
	}
	if in.Priority != "" && !ValidPriority(in.Priority) {
		return nil, nil, ErrValidation{Field: "priority", Message: "invalid issue priority"}
	}
	if in.TypeKey != "" && !validIssueTypeKey(in.TypeKey) {
		return nil, nil, ErrValidation{Field: "type_key", Message: "invalid issue type key"}
	}
	var now time.Time
	if in.CreatedWindow != "" || in.UpdatedWindow != "" {
		if s.now != nil {
			now = s.now()
		} else {
			now = time.Now()
		}
	}
	createdAfter, err := resolveIssueTimeCutoff(now, "created_window", in.CreatedWindow, in.CreatedAfter)
	if err != nil {
		return nil, nil, err
	}
	updatedAfter, err := resolveIssueTimeCutoff(now, "updated_window", in.UpdatedWindow, in.UpdatedAfter)
	if err != nil {
		return nil, nil, err
	}
	if !utf8.ValidString(in.Query) || strings.ContainsRune(in.Query, 0) {
		return nil, nil, ErrValidation{Field: "q", Message: "query must be valid text without null characters"}
	}
	filterViewer, viewerUserID := viewerProjectFilter(ctx)
	params := db.ListIssuesParams{
		WorkspaceID: wsID, FilterViewer: filterViewer, ViewerUserID: viewerUserID,
		ProjectID: in.ProjectID, WithoutProject: in.WithoutProject,
		StatusKeys: in.StatusKeys, AssigneeType: in.AssigneeType, AssigneeID: in.AssigneeID, WithoutAssignee: in.WithoutAssignee,
		Priority: in.Priority, TypeKey: in.TypeKey, ParentID: in.ParentID, SortKey: sortKey, Direction: direction, PageSize: in.Limit + 1,
		CreatorType: in.CreatorType, CreatorID: in.CreatorID, LabelID: in.LabelID,
		CreatedAfter: createdAfter, UpdatedAfter: updatedAfter,
	}
	if in.Query != "" {
		pattern := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(in.Query)
		params.Pattern = "%" + pattern + "%"
	}
	if in.Cursor != "" {
		var cursor issueCursor
		raw, err := base64.RawURLEncoding.DecodeString(in.Cursor)
		if err != nil || json.Unmarshal(raw, &cursor) != nil || cursor.Version != 1 || cursor.Workspace != wsID ||
			cursor.Sort != sortKey || cursor.Direction != direction || cursor.ID == uuid.Nil {
			return nil, nil, ErrValidation{Field: "cursor", Message: "invalid issue cursor for this workspace and sort"}
		}
		params.HasCursor, params.AfterID = true, cursor.ID
		params.AfterPrimary, params.AfterValue, params.AfterPosition = cursor.Primary, cursor.Value, cursor.Position
	}
	if in.CreatorID.Valid && !ValidActorType(in.CreatorType) {
		return nil, nil, ErrValidation{Field: "creator", Message: "creator type must be member or agent"}
	}
	var rows []db.ListIssuesRow
	var out []Issue
	err = pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		workspace, err := issueWorkspace(ctx, q, wsID)
		if err != nil {
			return err
		}
		params.ExactNumber, _ = parseIssueIdentifier(workspace.IssuePrefix, strings.TrimSpace(in.Query))
		if len(in.StatusKeys) > 0 {
			statuses, err := q.ListIssueStatuses(ctx, wsID)
			if err != nil {
				return fmt.Errorf("list active issue statuses: %w", err)
			}
			for _, key := range in.StatusKeys {
				if !slices.ContainsFunc(statuses, func(status db.IssueStatus) bool { return status.Key == key }) {
					return ErrValidation{Field: "status_key", Message: "status must be active in this workspace"}
				}
			}
		}
		rows, err = q.ListIssues(ctx, params)
		if err != nil {
			return fmt.Errorf("list issues: %w", err)
		}
		page := rows[:min(len(rows), int(in.Limit))]
		out = make([]Issue, 0, len(page))
		for _, row := range page {
			out = append(out, issueDetails(workspace.IssuePrefix, row.Issue, row.SubIssueCount, row.SubIssueDoneCount))
		}
		if err := attachIssueDependencyCounts(ctx, q, wsID, out); err != nil {
			return err
		}
		if err := attachIssueLabels(ctx, q, wsID, out); err != nil {
			return err
		}
		return attachIssueTriageMeta(ctx, q, wsID, workspace.IssuePrefix, out)
	})
	if err != nil {
		return nil, nil, err
	}
	var next *string
	if len(rows) > int(in.Limit) {
		rows = rows[:in.Limit]
		last := rows[len(rows)-1]
		raw, err := json.Marshal(issueCursor{
			Version: 1, Workspace: wsID, Sort: sortKey, Direction: direction, ID: last.Issue.ID,
			Primary: last.SortPrimary, Value: last.SortValue, Position: last.SortPosition,
		})
		if err != nil {
			return nil, nil, fmt.Errorf("encode issue cursor: %w", err)
		}
		next = new(base64.RawURLEncoding.EncodeToString(raw))
	}
	return out, next, nil
}

func issueListOrder(sortKey, order string) (string, int32, error) {
	if sortKey == "" {
		sortKey = "position"
	}
	if order != "" && order != "asc" && order != "desc" {
		return "", 0, ErrValidation{Field: "order", Message: "order must be asc or desc"}
	}
	switch sortKey {
	case "position":
		if order != "" {
			return "", 0, ErrValidation{Field: "order", Message: "position has a fixed sort order"}
		}
	case "updated", "created":
		if order == "" {
			order = "desc"
		}
	case "number", "priority":
	default:
		return "", 0, ErrValidation{Field: "sort", Message: "invalid issue sort"}
	}
	if order == "desc" {
		return sortKey, -1, nil
	}
	return sortKey, 1, nil
}

func resolveIssueTimeCutoff(now time.Time, field, window string, explicit pgtype.Timestamptz) (pgtype.Timestamptz, error) {
	cutoff := explicit
	if window != "" {
		d, ok := IssueTimeWindowDuration(window)
		if !ok {
			return pgtype.Timestamptz{}, ErrValidation{Field: field, Message: issueTimeWindowValidationMessage}
		}
		windowCutoff := now.Add(-d)
		if !cutoff.Valid || windowCutoff.After(cutoff.Time) {
			cutoff = pgconv.Timestamptz(windowCutoff)
		}
	}
	return cutoff, nil
}
