package service

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

const (
	DashboardRange7d  = "7d"
	DashboardRange30d = "30d"
	DashboardRange90d = "90d"
)

type DashboardTotals struct {
	RunCount       int64   `json:"run_count"`
	CompletedRuns  int64   `json:"completed_runs"`
	FailedRuns     int64   `json:"failed_runs"`
	CancelledRuns  int64   `json:"cancelled_runs"`
	SuccessRatePct float64 `json:"success_rate_pct"`
	DurationMS     int64   `json:"duration_ms"`
	TotalTokens    int64   `json:"total_tokens"`
	CostUSD        float64 `json:"cost_usd"`
}

type DashboardDailyBucket struct {
	Date          string  `json:"date"`
	RunCount      int64   `json:"run_count"`
	CompletedRuns int64   `json:"completed_runs"`
	FailedRuns    int64   `json:"failed_runs"`
	DurationMS    int64   `json:"duration_ms"`
	InputTokens   int64   `json:"input_tokens"`
	OutputTokens  int64   `json:"output_tokens"`
	TotalTokens   int64   `json:"total_tokens"`
	CostUSD       float64 `json:"cost_usd"`
}

type DashboardLeaderboardItem struct {
	AgentID        uuid.UUID `json:"agent_id"`
	AgentName      string    `json:"agent_name"`
	AgentAvatar    string    `json:"agent_avatar"`
	RunCount       int64     `json:"run_count"`
	CompletedRuns  int64     `json:"completed_runs"`
	FailedRuns     int64     `json:"failed_runs"`
	SuccessRatePct float64   `json:"success_rate_pct"`
	AvgDurationMS  int64     `json:"avg_duration_ms"`
	TotalTokens    int64     `json:"total_tokens"`
	CostUSD        float64   `json:"cost_usd"`
}

type DashboardErrorCategory struct {
	Category string    `json:"category"`
	Count    int64     `json:"count"`
	SharePct float64   `json:"share_pct"`
	LatestAt time.Time `json:"latest_at"`
}

type DashboardAgentError struct {
	AgentID     uuid.UUID `json:"agent_id"`
	AgentName   string    `json:"agent_name"`
	FailedRuns  int64     `json:"failed_runs"`
	TopCategory string    `json:"top_category"`
}

type DashboardSummary struct {
	Range            string                     `json:"range"`
	Totals           DashboardTotals            `json:"totals"`
	Daily            []DashboardDailyBucket     `json:"daily"`
	Leaderboard      []DashboardLeaderboardItem `json:"leaderboard"`
	ErrorsByCategory []DashboardErrorCategory   `json:"errors_by_category"`
	ErrorsByAgent    []DashboardAgentError      `json:"errors_by_agent"`
}

type DashboardService struct {
	pool    *pgxpool.Pool
	queries *db.Queries
	now     func() time.Time
}

func NewDashboardService(pool *pgxpool.Pool, queries *db.Queries, now func() time.Time) *DashboardService {
	if now == nil {
		now = time.Now
	}
	return &DashboardService{pool: pool, queries: queries, now: now}
}

func dashboardRangeDays(rangeKey string) (int, error) {
	switch rangeKey {
	case DashboardRange7d:
		return 7, nil
	case DashboardRange30d:
		return 30, nil
	case DashboardRange90d:
		return 90, nil
	default:
		return 0, ErrValidation{Field: "range", Message: "range must be 7d, 30d, or 90d"}
	}
}

func calcSuccessRatePct(completed, failed int64) float64 {
	denom := completed + failed
	if denom <= 0 {
		return 0
	}
	return float64(completed) * 100.0 / float64(denom)
}

func CategorizeRunFailure(failureKind, failureMessage string) string {
	switch failureMessage {
	case runQuotaExceeded, runRateLimited:
		return "quota_exceeded"
	case runAuthFailed:
		return "auth_failed"
	case runVerificationFailed:
		return "verification_failed"
	case runBudgetExceeded:
		return "budget_exceeded"
	case runDoomLoopDetected:
		return "doom_loop"
	case runRuntimeOffline, runGenerationReplaced:
		return "runtime_offline"
	case runHeartbeatExpired, runModelUnresponsive:
		return "timeout"
	case runWorktreeUnsupported, runDockerSandboxUnsupported, runWorktreeNotGitRepo,
		runWorktreeNoCommits, runWorktreeUntrackedLimit, runWorktreeReplayFailed,
		runWorktreeUnresolvedMerge, runWorktreeBranchCheckedOut, runWorktreeDeliveryRefused, runIncompatibleWorktree,
		runInvalidPath, runMachineMismatch, runInvalidRepository, runRepositoryAuthRequired, runInvalidRef:
		return "worktree_error"
	case runModelUnavailable, runThinkingLevelUnsupported, runContextExhausted, runContentFiltered:
		return "other"
	}
	if isDetailedModelFailure(failureMessage) {
		return "other"
	}
	lower := strings.ToLower(failureMessage)
	switch {
	case strings.Contains(lower, "quota") || strings.Contains(lower, "rate limit") || strings.Contains(lower, "rate_limit") || strings.Contains(lower, "billing") || strings.Contains(lower, "429"):
		return "quota_exceeded"
	case strings.Contains(lower, "authentication") || strings.Contains(lower, "auth ") || strings.Contains(lower, "unauthorized") || strings.Contains(lower, "401"):
		return "auth_failed"
	case strings.Contains(lower, "verification"):
		return "verification_failed"
	case strings.Contains(lower, "budget"):
		return "budget_exceeded"
	case strings.Contains(lower, "doom-loop") || strings.Contains(lower, "doom_loop"):
		return "doom_loop"
	case strings.Contains(lower, "runtime offline") || strings.Contains(lower, "generation replaced"):
		return "runtime_offline"
	case strings.Contains(lower, "heartbeat expired") || strings.Contains(lower, "timeout") || strings.Contains(lower, "timed out") || strings.Contains(lower, "deadline"):
		return "timeout"
	case strings.Contains(lower, "worktree") || strings.Contains(lower, "local directory") || strings.Contains(lower, "repository"):
		return "worktree_error"
	default:
		_ = failureKind
		return "other"
	}
}

func (s *DashboardService) Summary(ctx context.Context, wsID uuid.UUID, rangeKey string, projectID *uuid.UUID) (DashboardSummary, error) {
	if rangeKey == "" {
		rangeKey = DashboardRange30d
	}
	days, err := dashboardRangeDays(rangeKey)
	if err != nil {
		return DashboardSummary{}, err
	}
	var projParam pgtype.UUID
	if projectID != nil {
		if *projectID == uuid.Nil {
			return DashboardSummary{}, ErrValidation{Field: "project_id", Message: "project_id must be a valid UUID"}
		}
		projParam = pgconv.UUID(*projectID)
	}

	now := s.now().UTC()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	start := today.AddDate(0, 0, -(days - 1))
	filterViewer, viewerUserID := viewerProjectFilter(ctx)

	var (
		totalsRow  db.DashboardTotalsRow
		dailyRows  []db.DashboardDailyRow
		leaderRows []db.DashboardLeaderboardRow
		failedRows []db.DashboardFailedRunsRow
	)

	err = pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if projectID != nil {
			proj, pErr := q.GetProject(ctx, db.GetProjectParams{WorkspaceID: wsID, ID: *projectID})
			if errors.Is(pErr, pgx.ErrNoRows) {
				return ErrProjectNotFound
			}
			if pErr != nil {
				return fmt.Errorf("load dashboard project: %w", pErr)
			}
			if err := ensureProjectVisible(ctx, q, proj, ErrProjectNotFound); err != nil {
				return err
			}
		}
		var qErr error
		totalsRow, qErr = q.DashboardTotals(ctx, db.DashboardTotalsParams{
			WorkspaceID:  wsID,
			Since:        start,
			ProjectID:    projParam,
			FilterViewer: filterViewer,
			ViewerUserID: viewerUserID,
		})
		if qErr != nil {
			return fmt.Errorf("dashboard totals: %w", qErr)
		}
		dailyRows, qErr = q.DashboardDaily(ctx, db.DashboardDailyParams{
			WorkspaceID:  wsID,
			Since:        start,
			ProjectID:    projParam,
			FilterViewer: filterViewer,
			ViewerUserID: viewerUserID,
		})
		if qErr != nil {
			return fmt.Errorf("dashboard daily: %w", qErr)
		}
		leaderRows, qErr = q.DashboardLeaderboard(ctx, db.DashboardLeaderboardParams{
			WorkspaceID:  wsID,
			Since:        start,
			ProjectID:    projParam,
			FilterViewer: filterViewer,
			ViewerUserID: viewerUserID,
		})
		if qErr != nil {
			return fmt.Errorf("dashboard leaderboard: %w", qErr)
		}
		failedRows, qErr = q.DashboardFailedRuns(ctx, db.DashboardFailedRunsParams{
			WorkspaceID:  wsID,
			Since:        start,
			ProjectID:    projParam,
			FilterViewer: filterViewer,
			ViewerUserID: viewerUserID,
		})
		if qErr != nil {
			return fmt.Errorf("dashboard failed runs: %w", qErr)
		}
		return nil
	})
	if err != nil {
		return DashboardSummary{}, err
	}

	out := DashboardSummary{
		Range: rangeKey,
		Totals: DashboardTotals{
			RunCount:       totalsRow.RunCount,
			CompletedRuns:  totalsRow.CompletedRuns,
			FailedRuns:     totalsRow.FailedRuns,
			CancelledRuns:  totalsRow.CancelledRuns,
			SuccessRatePct: calcSuccessRatePct(totalsRow.CompletedRuns, totalsRow.FailedRuns),
			DurationMS:     totalsRow.DurationMs,
			TotalTokens:    totalsRow.TotalTokens,
			CostUSD:        totalsRow.CostUsd,
		},
		Daily:            make([]DashboardDailyBucket, 0, days),
		Leaderboard:      make([]DashboardLeaderboardItem, 0, len(leaderRows)),
		ErrorsByCategory: []DashboardErrorCategory{},
		ErrorsByAgent:    []DashboardAgentError{},
	}

	byDay := make(map[string]db.DashboardDailyRow, len(dailyRows))
	for _, r := range dailyRows {
		byDay[r.Day] = r
	}
	for i := range days {
		date := start.AddDate(0, 0, i).Format(usageDateLayout)
		if r, ok := byDay[date]; ok {
			out.Daily = append(out.Daily, DashboardDailyBucket{
				Date:          date,
				RunCount:      r.RunCount,
				CompletedRuns: r.CompletedRuns,
				FailedRuns:    r.FailedRuns,
				DurationMS:    r.DurationMs,
				InputTokens:   r.InputTokens,
				OutputTokens:  r.OutputTokens,
				TotalTokens:   r.TotalTokens,
				CostUSD:       r.CostUsd,
			})
		} else {
			out.Daily = append(out.Daily, DashboardDailyBucket{Date: date})
		}
	}

	for _, r := range leaderRows {
		var avgDur int64
		if r.DurationRunCount > 0 {
			avgDur = r.DurationMs / r.DurationRunCount
		}
		out.Leaderboard = append(out.Leaderboard, DashboardLeaderboardItem{
			AgentID:        r.AgentID,
			AgentName:      r.AgentName,
			AgentAvatar:    r.AgentAvatar,
			RunCount:       r.RunCount,
			CompletedRuns:  r.CompletedRuns,
			FailedRuns:     r.FailedRuns,
			SuccessRatePct: calcSuccessRatePct(r.CompletedRuns, r.FailedRuns),
			AvgDurationMS:  avgDur,
			TotalTokens:    r.TotalTokens,
			CostUSD:        r.CostUsd,
		})
	}

	if len(failedRows) > 0 {
		type catAgg struct {
			count    int64
			latestAt time.Time
		}
		type agentErrAgg struct {
			agentID   uuid.UUID
			agentName string
			total     int64
			byCat     map[string]*catAgg
		}

		catMap := make(map[string]*catAgg)
		agentMap := make(map[uuid.UUID]*agentErrAgg)
		totalFailed := int64(len(failedRows))

		for _, fr := range failedRows {
			cat := CategorizeRunFailure(fr.FailureKind, fr.FailureMessage)
			ca := catMap[cat]
			if ca == nil {
				ca = &catAgg{latestAt: fr.FailedAt}
				catMap[cat] = ca
			}
			ca.count++
			if fr.FailedAt.After(ca.latestAt) {
				ca.latestAt = fr.FailedAt
			}

			aa := agentMap[fr.AgentID]
			if aa == nil {
				aa = &agentErrAgg{
					agentID:   fr.AgentID,
					agentName: fr.AgentName,
					byCat:     make(map[string]*catAgg),
				}
				agentMap[fr.AgentID] = aa
			}
			aa.total++
			aca := aa.byCat[cat]
			if aca == nil {
				aca = &catAgg{latestAt: fr.FailedAt}
				aa.byCat[cat] = aca
			}
			aca.count++
			if fr.FailedAt.After(aca.latestAt) {
				aca.latestAt = fr.FailedAt
			}
		}

		out.ErrorsByCategory = make([]DashboardErrorCategory, 0, len(catMap))
		for cat, agg := range catMap {
			out.ErrorsByCategory = append(out.ErrorsByCategory, DashboardErrorCategory{
				Category: cat,
				Count:    agg.count,
				SharePct: float64(agg.count) * 100.0 / float64(totalFailed),
				LatestAt: agg.latestAt,
			})
		}
		slices.SortFunc(out.ErrorsByCategory, func(a, b DashboardErrorCategory) int {
			if c := cmp.Compare(b.Count, a.Count); c != 0 {
				return c
			}
			if !a.LatestAt.Equal(b.LatestAt) {
				if a.LatestAt.After(b.LatestAt) {
					return -1
				}
				return 1
			}
			return cmp.Compare(a.Category, b.Category)
		})

		out.ErrorsByAgent = make([]DashboardAgentError, 0, len(agentMap))
		for _, aa := range agentMap {
			topCat := "other"
			var topCount int64
			var topLatest time.Time
			for cat, agg := range aa.byCat {
				better := agg.count > topCount ||
					(agg.count == topCount && agg.latestAt.After(topLatest)) ||
					(agg.count == topCount && agg.latestAt.Equal(topLatest) && cat < topCat)
				if better {
					topCat = cat
					topCount = agg.count
					topLatest = agg.latestAt
				}
			}
			out.ErrorsByAgent = append(out.ErrorsByAgent, DashboardAgentError{
				AgentID:     aa.agentID,
				AgentName:   aa.agentName,
				FailedRuns:  aa.total,
				TopCategory: topCat,
			})
		}
		slices.SortFunc(out.ErrorsByAgent, func(a, b DashboardAgentError) int {
			if c := cmp.Compare(b.FailedRuns, a.FailedRuns); c != 0 {
				return c
			}
			if c := cmp.Compare(a.AgentName, b.AgentName); c != 0 {
				return c
			}
			return slices.Compare(a.AgentID[:], b.AgentID[:])
		})
	}

	return out, nil
}
