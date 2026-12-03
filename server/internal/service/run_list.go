package service

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

type RunListInput struct {
	IssueID, AgentID pgtype.UUID
	IssueRef         string
	Status, Cursor   string
	Limit            int32
}

type IssueRunDetails struct {
	TriggerCommentID      *uuid.UUID
	TriggerCommentExcerpt string
	CostUSD               *float64
}

func (s *RunService) IssueRunDetails(ctx context.Context, wsID uuid.UUID, runs []db.Run) (map[uuid.UUID]IssueRunDetails, error) {
	details := make(map[uuid.UUID]IssueRunDetails, len(runs))
	if len(runs) == 0 {
		return details, nil
	}
	ids := make([]uuid.UUID, 0, len(runs))
	for _, run := range runs {
		ids = append(ids, run.ID)
	}
	origins, err := s.queries.ListIssueRunOrigins(ctx, db.ListIssueRunOriginsParams{WorkspaceID: wsID, RunIds: ids})
	if err != nil {
		return nil, fmt.Errorf("list issue run origins: %w", err)
	}
	for _, origin := range origins {
		if !origin.DeletedAt.Valid {
			details[origin.RunID] = IssueRunDetails{TriggerCommentID: &origin.CommentID, TriggerCommentExcerpt: NeutralDocMentions(origin.Excerpt)}
		}
	}
	costs, err := s.queries.ListRunCosts(ctx, db.ListRunCostsParams{WorkspaceID: wsID, RunIds: ids})
	if err != nil {
		return nil, fmt.Errorf("list issue run costs: %w", err)
	}
	for _, cost := range costs {
		detail := details[cost.RunID]
		detail.CostUSD = &cost.CostUsd
		details[cost.RunID] = detail
	}
	return details, nil
}

type runCursor struct {
	WorkspaceID uuid.UUID `json:"workspace_id"`
	CreatedAt   time.Time `json:"created_at"`
	ID          uuid.UUID `json:"id"`
}

func (s *RunService) Get(ctx context.Context, wsID, id uuid.UUID) (db.Run, error) {
	row, err := s.queries.GetRun(ctx, db.GetRunParams{WorkspaceID: wsID, ID: id})
	if err != nil {
		return db.Run{}, runLookupError(err)
	}
	return row, nil
}

func (s *RunService) getRunScope(ctx context.Context, wsID, id uuid.UUID) (db.Run, error) {
	row, err := s.queries.GetRunInternal(ctx, db.GetRunInternalParams{WorkspaceID: wsID, ID: id})
	if err != nil {
		return db.Run{}, runLookupError(err)
	}
	return row, nil
}

func (s *RunService) List(ctx context.Context, wsID uuid.UUID, in RunListInput) ([]db.Run, *string, error) {
	if in.Limit == 0 {
		in.Limit = 50
	}
	if in.Limit < 1 || in.Limit > 200 {
		return nil, nil, ErrValidation{Field: "limit", Message: "limit must be 1 to 200"}
	}
	if in.Status != "" && in.Status != "queued" && !activeRun(in.Status) && !terminalRun(in.Status) {
		return nil, nil, ErrValidation{Field: "status", Message: "invalid run status"}
	}
	params := db.ListRunsParams{WorkspaceID: wsID, IssueID: in.IssueID, AgentID: in.AgentID, FilterStatus: in.Status, PageSize: in.Limit + 1}
	if in.Cursor != "" {
		var cursor runCursor
		raw, err := base64.RawURLEncoding.DecodeString(in.Cursor)
		if err != nil || json.Unmarshal(raw, &cursor) != nil || cursor.WorkspaceID != wsID ||
			cursor.ID == uuid.Nil || cursor.CreatedAt.IsZero() {
			return nil, nil, ErrValidation{Field: "cursor", Message: "invalid run cursor for this workspace"}
		}
		params.HasCursor, params.AfterID, params.AfterCreatedAt = true, cursor.ID, cursor.CreatedAt
	}
	var rows []db.Run
	var err error
	if in.IssueRef == "" {
		rows, err = s.queries.ListRuns(ctx, params)
	} else {
		err = pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
			q := s.queries.WithTx(tx)
			workspace, err := issueWorkspace(ctx, q, wsID)
			if err != nil {
				return err
			}
			issue, err := LoadIssue(ctx, q, workspace, in.IssueRef)
			if err != nil {
				return err
			}
			params.IssueID = pgconv.UUID(issue.ID)
			rows, err = q.ListRuns(ctx, params)
			return err
		})
	}
	if err != nil {
		return nil, nil, fmt.Errorf("list runs: %w", err)
	}
	if len(rows) <= int(in.Limit) {
		return rows, nil, nil
	}
	rows = rows[:in.Limit]
	last := rows[len(rows)-1]
	raw, err := json.Marshal(runCursor{WorkspaceID: wsID, CreatedAt: last.CreatedAt, ID: last.ID})
	if err != nil {
		return nil, nil, fmt.Errorf("encode run cursor: %w", err)
	}
	return rows, new(base64.RawURLEncoding.EncodeToString(raw)), nil
}
