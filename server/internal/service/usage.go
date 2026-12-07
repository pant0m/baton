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
	"github.com/jackc/pgx/v5/pgxpool"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

var ErrModelPricingNotFound = errors.New("model pricing override not found")

type UpsertModelPricingInput struct {
	Provider        string  `json:"provider"`
	Model           string  `json:"model"`
	InputPer1M      float64 `json:"input_per_1m"`
	OutputPer1M     float64 `json:"output_per_1m"`
	CacheReadPer1M  float64 `json:"cache_read_per_1m"`
	CacheWritePer1M float64 `json:"cache_write_per_1m"`
}

const (
	UsageRange7d      = "7d"
	UsageRange30d     = "30d"
	UsageRangeAll     = "all"
	UsageScopeIssue   = "issue"
	UsageScopeMyChats = "my_chats"

	usageDateLayout = "2006-01-02"
)

type UsageTotals struct {
	RunCount         int64    `json:"run_count"`
	CompletedRuns    int64    `json:"completed_runs"`
	FailedRuns       int64    `json:"failed_runs"`
	CancelledRuns    int64    `json:"cancelled_runs"`
	DurationMS       int64    `json:"duration_ms"`
	InputTokens      int64    `json:"input_tokens"`
	OutputTokens     int64    `json:"output_tokens"`
	CacheReadTokens  int64    `json:"cache_read_tokens"`
	CacheWriteTokens int64    `json:"cache_write_tokens"`
	TotalTokens      int64    `json:"total_tokens"`
	CostUSD          *float64 `json:"cost_usd"`
	CostReportedRows int64    `json:"cost_reported_rows"`
	CostTotalRows    int64    `json:"cost_total_rows"`
}

type UsageDay struct {
	Date             string   `json:"date"`
	RunCount         int64    `json:"run_count"`
	DurationMS       int64    `json:"duration_ms"`
	InputTokens      int64    `json:"input_tokens"`
	OutputTokens     int64    `json:"output_tokens"`
	CacheReadTokens  int64    `json:"cache_read_tokens"`
	CacheWriteTokens int64    `json:"cache_write_tokens"`
	TotalTokens      int64    `json:"total_tokens"`
	CostUSD          *float64 `json:"cost_usd"`
}

type UsageModel struct {
	Provider         string   `json:"provider"`
	Model            string   `json:"model"`
	RunCount         int64    `json:"run_count"`
	DurationMS       int64    `json:"duration_ms"`
	InputTokens      int64    `json:"input_tokens"`
	OutputTokens     int64    `json:"output_tokens"`
	CacheReadTokens  int64    `json:"cache_read_tokens"`
	CacheWriteTokens int64    `json:"cache_write_tokens"`
	TotalTokens      int64    `json:"total_tokens"`
	CostUSD          *float64 `json:"cost_usd"`
	CostReportedRows int64    `json:"cost_reported_rows"`
	CostTotalRows    int64    `json:"cost_total_rows"`
}

type UsageAgent struct {
	AgentID          uuid.UUID `json:"agent_id"`
	RunCount         int64     `json:"run_count"`
	CompletedRuns    int64     `json:"completed_runs"`
	FailedRuns       int64     `json:"failed_runs"`
	DurationMS       int64     `json:"duration_ms"`
	TotalTokens      int64     `json:"total_tokens"`
	CostUSD          *float64  `json:"cost_usd"`
	CostReportedRows int64     `json:"cost_reported_rows"`
	CostTotalRows    int64     `json:"cost_total_rows"`
	CostMissingRuns  int64     `json:"cost_missing_runs"`
}

type UsageSummary struct {
	Range   string       `json:"range"`
	Scope   string       `json:"scope"`
	Totals  UsageTotals  `json:"totals"`
	Daily   []UsageDay   `json:"daily"`
	ByModel []UsageModel `json:"by_model"`
	ByAgent []UsageAgent `json:"by_agent"`
}

type UsageService struct {
	pool    *pgxpool.Pool
	queries *db.Queries
	now     func() time.Time
}

func NewUsageService(pool *pgxpool.Pool, queries *db.Queries, now func() time.Time) *UsageService {
	return &UsageService{pool: pool, queries: queries, now: now}
}

// reportedCost returns nil when no usage row carried a cost, so clients can tell
// "unknown" apart from a real zero.
func reportedCost(sum float64, reported int64) *float64 {
	if reported == 0 {
		return nil
	}
	return &sum
}

// usageRangeDays returns the number of UTC calendar days in a bounded range, or 0 for "all".
func usageRangeDays(rangeKey string) (int, error) {
	switch rangeKey {
	case UsageRange7d:
		return 7, nil
	case UsageRange30d:
		return 30, nil
	case UsageRangeAll:
		return 0, nil
	}
	return 0, ErrValidation{Field: "range", Message: "range must be 7d, 30d, or all"}
}

// Summary aggregates run usage for one workspace. Issue scope covers only runs on issues
// the caller can see; my_chats covers only chat runs in chats owned by caller. Other members'
// chats are never read.
func (s *UsageService) Summary(ctx context.Context, wsID, caller uuid.UUID, rangeKey, scope string) (UsageSummary, error) {
	if rangeKey == "" {
		rangeKey = UsageRange30d
	}
	if scope == "" {
		scope = UsageScopeIssue
	}
	days, err := usageRangeDays(rangeKey)
	if err != nil {
		return UsageSummary{}, err
	}
	var chatOwner pgtype.UUID
	switch scope {
	case UsageScopeIssue:
	case UsageScopeMyChats:
		if caller == uuid.Nil {
			return UsageSummary{}, fmt.Errorf("usage summary: my_chats scope requires a caller")
		}
		chatOwner = pgconv.UUID(caller)
	default:
		return UsageSummary{}, ErrValidation{Field: "scope", Message: "scope must be issue or my_chats"}
	}
	now := s.now().UTC()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	var since pgtype.Timestamptz
	var start time.Time
	if days > 0 {
		start = today.AddDate(0, 0, -(days - 1))
		since = pgconv.Timestamptz(start)
	}

	out := UsageSummary{Range: rangeKey, Scope: scope, Daily: []UsageDay{}, ByModel: []UsageModel{}, ByAgent: []UsageAgent{}}
	var (
		totals  db.UsageTotalsRow
		daily   []db.UsageDailyRow
		byModel []db.UsageByModelRow
		byAgent []db.UsageByAgentRow
	)
	// One snapshot keeps totals, daily buckets, and breakdowns consistent with each other.
	filter, viewer := viewerProjectFilter(ctx)
	err = pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		var err error
		if totals, err = q.UsageTotals(ctx, db.UsageTotalsParams{WorkspaceID: wsID, Since: since, ChatOwner: chatOwner, FilterViewer: filter, ViewerUserID: viewer}); err != nil {
			return fmt.Errorf("usage totals: %w", err)
		}
		if daily, err = q.UsageDaily(ctx, db.UsageDailyParams{WorkspaceID: wsID, Since: since, ChatOwner: chatOwner, FilterViewer: filter, ViewerUserID: viewer}); err != nil {
			return fmt.Errorf("usage daily: %w", err)
		}
		if byModel, err = q.UsageByModel(ctx, db.UsageByModelParams{WorkspaceID: wsID, Since: since, ChatOwner: chatOwner, FilterViewer: filter, ViewerUserID: viewer}); err != nil {
			return fmt.Errorf("usage by model: %w", err)
		}
		if byAgent, err = q.UsageByAgent(ctx, db.UsageByAgentParams{WorkspaceID: wsID, Since: since, ChatOwner: chatOwner, FilterViewer: filter, ViewerUserID: viewer}); err != nil {
			return fmt.Errorf("usage by agent: %w", err)
		}
		return nil
	})
	if err != nil {
		return UsageSummary{}, err
	}

	out.Totals = UsageTotals{
		RunCount: totals.RunCount, CompletedRuns: totals.CompletedRuns, FailedRuns: totals.FailedRuns, CancelledRuns: totals.CancelledRuns,
		DurationMS:  totals.DurationMs,
		InputTokens: totals.InputTokens, OutputTokens: totals.OutputTokens,
		CacheReadTokens: totals.CacheReadTokens, CacheWriteTokens: totals.CacheWriteTokens, TotalTokens: totals.TotalTokens,
		CostUSD:          reportedCost(totals.CostUsd, totals.CostReportedRows),
		CostReportedRows: totals.CostReportedRows, CostTotalRows: totals.CostTotalRows,
	}
	toDay := func(row db.UsageDailyRow) UsageDay {
		return UsageDay{
			Date:             row.Day,
			RunCount:         row.RunCount,
			DurationMS:       row.DurationMs,
			InputTokens:      row.InputTokens,
			OutputTokens:     row.OutputTokens,
			CacheReadTokens:  row.CacheReadTokens,
			CacheWriteTokens: row.CacheWriteTokens,
			TotalTokens:      row.TotalTokens,
			CostUSD:          reportedCost(row.CostUsd, row.CostReportedRows),
		}
	}
	if days > 0 {
		byDate := make(map[string]db.UsageDailyRow, len(daily))
		for _, row := range daily {
			byDate[row.Day] = row
		}
		out.Daily = make([]UsageDay, 0, days)
		for i := range days {
			date := start.AddDate(0, 0, i).Format(usageDateLayout)
			if row, ok := byDate[date]; ok {
				out.Daily = append(out.Daily, toDay(row))
			} else {
				out.Daily = append(out.Daily, UsageDay{Date: date})
			}
		}
	} else {
		for _, row := range daily {
			out.Daily = append(out.Daily, toDay(row))
		}
	}
	for _, row := range byModel {
		out.ByModel = append(out.ByModel, UsageModel{
			Provider: row.Provider, Model: row.Model, RunCount: row.RunCount, DurationMS: row.DurationMs,
			InputTokens: row.InputTokens, OutputTokens: row.OutputTokens,
			CacheReadTokens: row.CacheReadTokens, CacheWriteTokens: row.CacheWriteTokens, TotalTokens: row.TotalTokens,
			CostUSD:          reportedCost(row.CostUsd, row.CostReportedRows),
			CostReportedRows: row.CostReportedRows, CostTotalRows: row.CostTotalRows,
		})
	}
	for _, row := range byAgent {
		out.ByAgent = append(out.ByAgent, UsageAgent{
			AgentID: row.AgentID, RunCount: row.RunCount, CompletedRuns: row.CompletedRuns, FailedRuns: row.FailedRuns,
			DurationMS:       row.DurationMs,
			TotalTokens:      row.TotalTokens,
			CostUSD:          reportedCost(row.CostUsd, row.CostReportedRows),
			CostReportedRows: row.CostReportedRows, CostTotalRows: row.CostTotalRows,
			CostMissingRuns: row.CostMissingRuns,
		})
	}
	return out, nil
}

func validateModelPricingTokenField(raw, field string) (string, error) {
	v := strings.TrimSpace(raw)
	if v == "" || !utf8.ValidString(v) || utf8.RuneCountInString(v) > 128 || strings.ContainsFunc(v, unicode.IsControl) {
		return "", ErrValidation{Field: field, Message: field + " must be 1 to 128 characters without control characters"}
	}
	return v, nil
}

func validateModelPricingRate(v float64, field string) error {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 10000 {
		return ErrValidation{Field: field, Message: field + " must be a finite number between 0 and 10000"}
	}
	return nil
}

func (s *UsageService) ListModelPricing(ctx context.Context, wsID uuid.UUID) ([]db.RuntimeModelPricing, error) {
	rows, err := s.queries.ListRuntimeModelPricing(ctx, wsID)
	if err != nil {
		return nil, fmt.Errorf("list runtime model pricing: %w", err)
	}
	if rows == nil {
		rows = []db.RuntimeModelPricing{}
	}
	return rows, nil
}

func (s *UsageService) UpsertModelPricing(ctx context.Context, wsID, updatedBy uuid.UUID, in UpsertModelPricingInput) (db.RuntimeModelPricing, error) {
	provider, err := validateModelPricingTokenField(in.Provider, "provider")
	if err != nil {
		return db.RuntimeModelPricing{}, err
	}
	model, err := validateModelPricingTokenField(in.Model, "model")
	if err != nil {
		return db.RuntimeModelPricing{}, err
	}
	for _, check := range []struct {
		v     float64
		field string
	}{
		{in.InputPer1M, "input_per_1m"},
		{in.OutputPer1M, "output_per_1m"},
		{in.CacheReadPer1M, "cache_read_per_1m"},
		{in.CacheWritePer1M, "cache_write_per_1m"},
	} {
		if err := validateModelPricingRate(check.v, check.field); err != nil {
			return db.RuntimeModelPricing{}, err
		}
	}
	row, err := s.queries.UpsertRuntimeModelPricing(ctx, db.UpsertRuntimeModelPricingParams{
		WorkspaceID:     wsID,
		Provider:        provider,
		Model:           model,
		InputPer1m:      in.InputPer1M,
		OutputPer1m:     in.OutputPer1M,
		CacheReadPer1m:  in.CacheReadPer1M,
		CacheWritePer1m: in.CacheWritePer1M,
		UpdatedBy:       updatedBy,
		Now:             s.now(),
	})
	if err != nil {
		return db.RuntimeModelPricing{}, fmt.Errorf("upsert runtime model pricing: %w", err)
	}
	return row, nil
}

func (s *UsageService) DeleteModelPricing(ctx context.Context, wsID, id uuid.UUID) error {
	deleted, err := s.queries.DeleteRuntimeModelPricing(ctx, db.DeleteRuntimeModelPricingParams{
		WorkspaceID: wsID,
		ID:          id,
	})
	if err != nil {
		return fmt.Errorf("delete runtime model pricing: %w", err)
	}
	if deleted == 0 {
		return ErrModelPricingNotFound
	}
	return nil
}
