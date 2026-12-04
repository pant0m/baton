package service

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

type IssueUsageTotals struct {
	RunCount         int64    `json:"run_count"`
	RetryCount       int64    `json:"retry_count"`
	InputTokens      int64    `json:"input_tokens"`
	OutputTokens     int64    `json:"output_tokens"`
	CacheReadTokens  int64    `json:"cache_read_tokens"`
	CacheWriteTokens int64    `json:"cache_write_tokens"`
	TotalTokens      int64    `json:"total_tokens"`
	CostUSD          *float64 `json:"cost_usd"`
	CostMissingRuns  int64    `json:"cost_missing_runs"`
}

type IssueUsageAgent struct {
	AgentID uuid.UUID `json:"agent_id"`
	IssueUsageTotals
}

type IssueUsageSummary struct {
	Totals  IssueUsageTotals  `json:"totals"`
	ByAgent []IssueUsageAgent `json:"by_agent"`
}

func (s *UsageService) IssueSummary(ctx context.Context, wsID uuid.UUID, ref string) (IssueUsageSummary, error) {
	return s.IssueSummaryWithOptions(ctx, wsID, ref, false)
}

func (s *UsageService) IssueSummaryWithOptions(ctx context.Context, wsID uuid.UUID, ref string, includeDescendants bool) (IssueUsageSummary, error) {
	out := IssueUsageSummary{ByAgent: []IssueUsageAgent{}}
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		ws, err := issueWorkspace(ctx, q, wsID)
		if err != nil {
			return err
		}
		issue, err := LoadIssue(ctx, q, ws, ref)
		if err != nil {
			return err
		}
		if includeDescendants {
			descendants, err := listVisibleIssueDescendants(ctx, q, wsID, issue.ID)
			if err != nil {
				return err
			}
			issueIDs := make([]uuid.UUID, 0, len(descendants))
			for _, d := range descendants {
				issueIDs = append(issueIDs, d.ID)
			}
			rows, err := q.UsageByAgentForIssues(ctx, db.UsageByAgentForIssuesParams{
				WorkspaceID: wsID,
				IssueIds:    issueIDs,
			})
			if err != nil {
				return fmt.Errorf("issue descendant usage by agent: %w", err)
			}
			for _, row := range rows {
				totals := IssueUsageTotals{
					RunCount: row.RunCount, RetryCount: row.RetryCount, InputTokens: row.InputTokens,
					OutputTokens: row.OutputTokens, CacheReadTokens: row.CacheReadTokens, CacheWriteTokens: row.CacheWriteTokens,
					TotalTokens: row.TotalTokens, CostUSD: reportedCost(row.CostUsd, row.CostReportedRows), CostMissingRuns: row.CostMissingRuns,
				}
				if row.IsTotal {
					out.Totals = totals
				} else {
					out.ByAgent = append(out.ByAgent, IssueUsageAgent{AgentID: row.AgentID, IssueUsageTotals: totals})
				}
			}
			return nil
		}
		rows, err := q.UsageByAgent(ctx, db.UsageByAgentParams{WorkspaceID: wsID, IssueID: pgconv.UUID(issue.ID)})
		if err != nil {
			return fmt.Errorf("issue usage by agent: %w", err)
		}
		for _, row := range rows {
			totals := IssueUsageTotals{
				RunCount: row.RunCount, RetryCount: row.RetryCount, InputTokens: row.InputTokens,
				OutputTokens: row.OutputTokens, CacheReadTokens: row.CacheReadTokens, CacheWriteTokens: row.CacheWriteTokens,
				TotalTokens: row.TotalTokens, CostUSD: reportedCost(row.CostUsd, row.CostReportedRows), CostMissingRuns: row.CostMissingRuns,
			}
			if row.IsTotal {
				out.Totals = totals
			} else {
				out.ByAgent = append(out.ByAgent, IssueUsageAgent{AgentID: row.AgentID, IssueUsageTotals: totals})
			}
		}
		return nil
	})
	return out, err
}
