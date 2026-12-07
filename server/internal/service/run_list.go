package service

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

const (
	maxDescendantDepth  = 10
	maxDescendantIssues = 500
)

type RunListInput struct {
	IssueID, AgentID   pgtype.UUID
	IssueRef           string
	Status, Cursor     string
	Limit              int32
	IncludeDescendants bool
}

type IssueRunDetails struct {
	TriggerCommentID      *uuid.UUID
	TriggerCommentExcerpt string
	CostUSD               *float64
	TotalTokens           *int64
	IssueIdentifier       string
	IssueTitle            string
}

func listVisibleIssueDescendants(ctx context.Context, q *db.Queries, wsID, rootID uuid.UUID) ([]db.ListIssueDescendantsRow, error) {
	filter, viewerUserID := viewerProjectFilter(ctx)
	rows, err := q.ListIssueDescendants(ctx, db.ListIssueDescendantsParams{
		WorkspaceID:      wsID,
		RootID:           rootID,
		MaxDepth:         maxDescendantDepth,
		MaxIssues:        maxDescendantIssues,
		FilterVisibility: filter,
		ViewerUserID:     viewerUserID,
	})
	if err != nil {
		return nil, fmt.Errorf("list issue descendants: %w", err)
	}
	return rows, nil
}

func (s *RunService) IssueRunDetails(ctx context.Context, wsID uuid.UUID, runs []db.Run) (map[uuid.UUID]IssueRunDetails, error) {
	return s.IssueRunDetailsWithOptions(ctx, wsID, runs, false)
}

func (s *RunService) IssueRunDetailsWithOptions(ctx context.Context, wsID uuid.UUID, runs []db.Run, includeDescendants bool) (map[uuid.UUID]IssueRunDetails, error) {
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
	if !includeDescendants {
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

	usageRows, err := s.queries.ListRunUsageSummary(ctx, db.ListRunUsageSummaryParams{WorkspaceID: wsID, RunIds: ids})
	if err != nil {
		return nil, fmt.Errorf("list issue run usage summary: %w", err)
	}
	for _, u := range usageRows {
		detail := details[u.RunID]
		tokens := u.TotalTokens
		detail.TotalTokens = &tokens
		if u.CostReportedRows > 0 {
			cost := u.CostUsd
			detail.CostUSD = &cost
		}
		details[u.RunID] = detail
	}

	issueIDSet := make(map[uuid.UUID]struct{})
	issueIDs := make([]uuid.UUID, 0, len(runs))
	for _, run := range runs {
		if run.IssueID.Valid {
			if _, seen := issueIDSet[run.IssueID.Bytes]; !seen {
				issueIDSet[run.IssueID.Bytes] = struct{}{}
				issueIDs = append(issueIDs, run.IssueID.Bytes)
			}
		}
	}
	if len(issueIDs) > 0 {
		workspace, err := issueWorkspace(ctx, s.queries, wsID)
		if err != nil {
			return nil, err
		}
		headers, err := s.queries.ListIssueHeadersByIDs(ctx, db.ListIssueHeadersByIDsParams{
			WorkspaceID: wsID,
			Ids:         issueIDs,
		})
		if err != nil {
			return nil, fmt.Errorf("list issue headers for runs: %w", err)
		}
		type headerInfo struct {
			identifier string
			title      string
		}
		byIssue := make(map[uuid.UUID]headerInfo, len(headers))
		for _, h := range headers {
			byIssue[h.ID] = headerInfo{
				identifier: FormatIssueIdentifier(workspace.IssuePrefix, h.Number),
				title:      h.Title,
			}
		}
		for _, run := range runs {
			if run.IssueID.Valid {
				if info, ok := byIssue[run.IssueID.Bytes]; ok {
					detail := details[run.ID]
					detail.IssueIdentifier = info.identifier
					detail.IssueTitle = info.title
					details[run.ID] = detail
				}
			}
		}
	}
	return details, nil
}

type runCursor struct {
	WorkspaceID uuid.UUID `json:"workspace_id"`
	CreatedAt   time.Time `json:"created_at"`
	ID          uuid.UUID `json:"id"`
}

func checkRunIssueVisible(ctx context.Context, q *db.Queries, wsID, issueID uuid.UUID) error {
	issue, err := q.GetIssue(ctx, db.GetIssueParams{WorkspaceID: wsID, ID: issueID})
	if errors.Is(err, pgx.ErrNoRows) {
		if viewerIsGuest(ctx) {
			return ErrRunNotFound
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("load run issue for visibility check: %w", err)
	}
	if err := checkIssueVisible(ctx, q, wsID, issue); err != nil {
		if errors.Is(err, ErrIssueNotFound) {
			return ErrRunNotFound
		}
		return err
	}
	return nil
}

func (s *RunService) Get(ctx context.Context, wsID, id uuid.UUID) (db.Run, error) {
	row, err := s.queries.GetRun(ctx, db.GetRunParams{WorkspaceID: wsID, ID: id})
	if err != nil {
		return db.Run{}, runLookupError(err)
	}
	if row.IssueID.Valid {
		if err := checkRunIssueVisible(ctx, s.queries, wsID, row.IssueID.Bytes); err != nil {
			return db.Run{}, err
		}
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
	if in.IncludeDescendants && in.IssueRef == "" {
		return nil, nil, ErrValidation{Field: "include_descendants", Message: "include_descendants requires an issue path"}
	}
	if in.Limit == 0 {
		in.Limit = 50
	}
	if in.Limit < 1 || in.Limit > 200 {
		return nil, nil, ErrValidation{Field: "limit", Message: "limit must be 1 to 200"}
	}
	if in.Status != "" && in.Status != "queued" && !activeRun(in.Status) && !terminalRun(in.Status) {
		return nil, nil, InvalidEnumError("status", in.Status, AllowedRunStatuses...)
	}
	filterViewer, viewerUserID := viewerProjectFilter(ctx)
	alwaysVisibleIssueID, alwaysVisibleChildren := runVisibleIssueExemption(ctx)
	params := db.ListRunsParams{
		WorkspaceID:           wsID,
		IssueID:               in.IssueID,
		AgentID:               in.AgentID,
		FilterStatus:          in.Status,
		FilterViewer:          filterViewer,
		ViewerUserID:          viewerUserID,
		AlwaysVisibleIssueID:  alwaysVisibleIssueID,
		AlwaysVisibleChildren: alwaysVisibleChildren,
		PageSize:              in.Limit + 1,
	}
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
			if in.IncludeDescendants {
				descendants, err := listVisibleIssueDescendants(ctx, q, wsID, issue.ID)
				if err != nil {
					return err
				}
				issueIDs := make([]uuid.UUID, 0, len(descendants))
				for _, d := range descendants {
					issueIDs = append(issueIDs, d.ID)
				}
				rows, err = q.ListRunsForIssues(ctx, db.ListRunsForIssuesParams{
					WorkspaceID:    wsID,
					IssueIds:       issueIDs,
					AgentID:        params.AgentID,
					FilterStatus:   params.FilterStatus,
					HasCursor:      params.HasCursor,
					AfterCreatedAt: params.AfterCreatedAt,
					AfterID:        params.AfterID,
					PageSize:       params.PageSize,
				})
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
