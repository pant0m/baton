package service

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	db "baton/server/pkg/db/generated"
)

const (
	maxUsageBudgetTokens  = 1_000_000_000_000
	maxUsageBudgetCostUSD = 1_000_000
)

// UsageBudgetCurrent is the workspace's issue-run usage for the budget period.
// Private chat runs are never counted.
type UsageBudgetCurrent struct {
	Scope            string   `json:"scope"`
	TotalTokens      int64    `json:"total_tokens"`
	CostUSD          *float64 `json:"cost_usd"`
	CostReportedRows int64    `json:"cost_reported_rows"`
	CostTotalRows    int64    `json:"cost_total_rows"`
}

type UsageBudget struct {
	Configured   bool               `json:"configured"`
	Period       string             `json:"period"`
	TokenLimit   *int64             `json:"token_limit"`
	CostUSDLimit *float64           `json:"cost_usd_limit"`
	UpdatedAt    *time.Time         `json:"updated_at"`
	Current      UsageBudgetCurrent `json:"current"`
}

type UsageBudgetInput struct {
	Period       string   `json:"period"`
	TokenLimit   *int64   `json:"token_limit"`
	CostUSDLimit *float64 `json:"cost_usd_limit"`
}

func validateUsageBudget(in UsageBudgetInput) error {
	if in.Period != UsageRange7d && in.Period != UsageRange30d {
		return ErrValidation{Field: "period", Message: "period must be 7d or 30d"}
	}
	if in.TokenLimit != nil && (*in.TokenLimit < 1 || *in.TokenLimit > maxUsageBudgetTokens) {
		return ErrValidation{Field: "token_limit", Message: "token limit must be between 1 and 1000000000000"}
	}
	if in.CostUSDLimit != nil {
		v := *in.CostUSDLimit
		if math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 || v > maxUsageBudgetCostUSD {
			return ErrValidation{Field: "cost_usd_limit", Message: "cost limit must be greater than 0 and at most 1000000"}
		}
	}
	return nil
}

func (s *UsageService) GetBudget(ctx context.Context, wsID uuid.UUID) (UsageBudget, error) {
	var out UsageBudget
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		row, err := q.GetUsageBudget(ctx, wsID)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			out = UsageBudget{Period: UsageRange30d}
		case err != nil:
			return fmt.Errorf("read usage budget: %w", err)
		default:
			out = usageBudgetFromRow(row)
		}
		out.Current, err = s.budgetCurrent(ctx, q, wsID, out.Period)
		return err
	})
	if err != nil {
		return UsageBudget{}, err
	}
	return out, nil
}

func (s *UsageService) UpdateBudget(ctx context.Context, wsID uuid.UUID, in UsageBudgetInput) (UsageBudget, error) {
	if err := validateUsageBudget(in); err != nil {
		return UsageBudget{}, err
	}
	params := db.UpsertUsageBudgetParams{WorkspaceID: wsID, Period: in.Period, UpdatedAt: s.now().UTC()}
	if in.TokenLimit != nil {
		params.TokenLimit = pgtype.Int8{Int64: *in.TokenLimit, Valid: true}
	}
	if in.CostUSDLimit != nil {
		params.CostUsdLimit = pgtype.Float8{Float64: *in.CostUSDLimit, Valid: true}
	}
	var out UsageBudget
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		row, err := q.UpsertUsageBudget(ctx, params)
		if err != nil {
			return fmt.Errorf("save usage budget: %w", err)
		}
		out = usageBudgetFromRow(row)
		out.Current, err = s.budgetCurrent(ctx, q, wsID, out.Period)
		return err
	})
	if err != nil {
		return UsageBudget{}, err
	}
	return out, nil
}

func usageBudgetFromRow(row db.WorkspaceUsageBudget) UsageBudget {
	out := UsageBudget{Period: row.Period}
	if row.TokenLimit.Valid {
		v := row.TokenLimit.Int64
		out.TokenLimit = &v
	}
	if row.CostUsdLimit.Valid {
		v := row.CostUsdLimit.Float64
		out.CostUSDLimit = &v
	}
	updated := row.UpdatedAt.UTC()
	out.UpdatedAt = &updated
	out.Configured = out.TokenLimit != nil || out.CostUSDLimit != nil
	return out
}

// budgetCurrent sums issue runs only: a NULL chat owner never selects chat runs.
func (s *UsageService) budgetCurrent(ctx context.Context, q *db.Queries, wsID uuid.UUID, period string) (UsageBudgetCurrent, error) {
	days, err := usageRangeDays(period)
	if err != nil || days == 0 {
		return UsageBudgetCurrent{}, fmt.Errorf("usage budget: unsupported period %q", period)
	}
	now := s.now().UTC()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	since := pgtype.Timestamptz{Time: today.AddDate(0, 0, -(days - 1)), Valid: true}
	totals, err := q.UsageTotals(ctx, db.UsageTotalsParams{WorkspaceID: wsID, Since: since, ChatOwner: pgtype.UUID{}})
	if err != nil {
		return UsageBudgetCurrent{}, fmt.Errorf("usage budget totals: %w", err)
	}
	return UsageBudgetCurrent{
		Scope:            UsageScopeIssue,
		TotalTokens:      totals.TotalTokens,
		CostUSD:          reportedCost(totals.CostUsd, totals.CostReportedRows),
		CostReportedRows: totals.CostReportedRows,
		CostTotalRows:    totals.CostTotalRows,
	}, nil
}
