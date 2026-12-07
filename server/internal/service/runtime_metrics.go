package service

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

var ErrRuntimeRateLimitForbidden = errors.New("only a workspace admin or the runtime owner may update rate limits")

type RuntimeDailyMetric struct {
	Date          string  `json:"date"`
	RunCount      int64   `json:"run_count"`
	CompletedRuns int64   `json:"completed_runs"`
	FailedRuns    int64   `json:"failed_runs"`
	TotalTokens   int64   `json:"total_tokens"`
	CostUSD       float64 `json:"cost_usd"`
}

type RuntimeRateLimitWindow struct {
	ID             uuid.UUID  `json:"id"`
	RuntimeID      uuid.UUID  `json:"runtime_id"`
	WindowKind     string     `json:"window_kind"`
	UtilizationPct float64    `json:"utilization_pct"`
	ResetsAt       *time.Time `json:"resets_at"`
	Detail         string     `json:"detail"`
	UpdatedAt      time.Time  `json:"updated_at"`
}

type RuntimeMetricsResult struct {
	RuntimeID  uuid.UUID                `json:"runtime_id"`
	MachineID  string                   `json:"machine_id"`
	Days       int                      `json:"days"`
	Daily      []RuntimeDailyMetric     `json:"daily"`
	RateLimits []RuntimeRateLimitWindow `json:"rate_limits"`
}

type RuntimeRateLimitWindowInput struct {
	WindowKind     string     `json:"window_kind"`
	UtilizationPct float64    `json:"utilization_pct"`
	ResetsAt       *time.Time `json:"resets_at"`
	Detail         string     `json:"detail"`
}

type UpdateRuntimeRateLimitsInput struct {
	Windows []RuntimeRateLimitWindowInput `json:"windows"`
}

func toRuntimeRateLimitWindow(r db.RuntimeRateLimit) RuntimeRateLimitWindow {
	return RuntimeRateLimitWindow{
		ID:             r.ID,
		RuntimeID:      r.RuntimeID,
		WindowKind:     r.WindowKind,
		UtilizationPct: r.UtilizationPct,
		ResetsAt:       pgconv.PtrTimestamptz(r.ResetsAt),
		Detail:         r.Detail,
		UpdatedAt:      r.UpdatedAt,
	}
}

func (s *RuntimeService) GetMetrics(ctx context.Context, wsID, runtimeID uuid.UUID, days int, scope string) (RuntimeMetricsResult, error) {
	if days == 0 {
		days = 180
	}
	if days < 1 || days > 365 {
		return RuntimeMetricsResult{}, ErrValidation{Field: "days", Message: "days must be between 1 and 365"}
	}
	if scope == "" {
		scope = "runtime"
	}
	if scope != "runtime" && scope != "machine" {
		return RuntimeMetricsResult{}, ErrValidation{Field: "scope", Message: "scope must be runtime or machine"}
	}

	now := s.now().UTC()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	start := today.AddDate(0, 0, -(days - 1))

	var out RuntimeMetricsResult
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		rt, err := q.GetRuntime(ctx, db.GetRuntimeParams{WorkspaceID: wsID, ID: runtimeID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrRuntimeNotFound
		}
		if err != nil {
			return fmt.Errorf("load runtime for metrics: %w", err)
		}
		if viewer, ok := ViewerFromContext(ctx); ok {
			usable, err := runtimeUsable(ctx, q, rt, viewer)
			if err != nil {
				return err
			}
			if !usable {
				return ErrRuntimeNotShared
			}
		}

		runtimeIDs := []uuid.UUID{rt.ID}
		if scope == "machine" {
			machineRows, err := q.ListMachineRuntimes(ctx, db.ListMachineRuntimesParams{
				WorkspaceID: wsID,
				MachineID:   rt.MachineID,
			})
			if err != nil {
				return fmt.Errorf("list machine runtimes for metrics: %w", err)
			}
			runtimeIDs = make([]uuid.UUID, 0, len(machineRows))
			for _, mr := range machineRows {
				runtimeIDs = append(runtimeIDs, mr.ID)
			}
			if len(runtimeIDs) == 0 {
				runtimeIDs = []uuid.UUID{rt.ID}
			}
		}

		filterViewer, viewerUserID := viewerProjectFilter(ctx)
		dailyRows, err := q.RuntimeDailyMetrics(ctx, db.RuntimeDailyMetricsParams{
			WorkspaceID:  wsID,
			RuntimeIds:   runtimeIDs,
			Since:        start,
			FilterViewer: filterViewer,
			ViewerUserID: viewerUserID,
		})
		if err != nil {
			return fmt.Errorf("load runtime daily metrics: %w", err)
		}
		rateRows, err := q.ListRuntimeRateLimitsByRuntimes(ctx, db.ListRuntimeRateLimitsByRuntimesParams{
			WorkspaceID: wsID,
			RuntimeIds:  runtimeIDs,
		})
		if err != nil {
			return fmt.Errorf("load runtime rate limits: %w", err)
		}

		byDay := make(map[string]db.RuntimeDailyMetricsRow, len(dailyRows))
		for _, r := range dailyRows {
			byDay[r.Day] = r
		}
		daily := make([]RuntimeDailyMetric, 0, days)
		for i := range days {
			date := start.AddDate(0, 0, i).Format(usageDateLayout)
			if r, ok := byDay[date]; ok {
				daily = append(daily, RuntimeDailyMetric{
					Date:          date,
					RunCount:      r.RunCount,
					CompletedRuns: r.CompletedRuns,
					FailedRuns:    r.FailedRuns,
					TotalTokens:   r.TotalTokens,
					CostUSD:       r.CostUsd,
				})
			} else {
				daily = append(daily, RuntimeDailyMetric{Date: date})
			}
		}

		limits := make([]RuntimeRateLimitWindow, 0, len(rateRows))
		for _, lr := range rateRows {
			limits = append(limits, toRuntimeRateLimitWindow(lr))
		}

		out = RuntimeMetricsResult{
			RuntimeID:  rt.ID,
			MachineID:  rt.MachineID,
			Days:       days,
			Daily:      daily,
			RateLimits: limits,
		}
		return nil
	})
	return out, err
}

func (s *RuntimeService) UpdateRateLimits(ctx context.Context, wsID, runtimeID, actorUserID uuid.UUID, actorRole string, in UpdateRuntimeRateLimitsInput) ([]RuntimeRateLimitWindow, error) {
	if in.Windows == nil {
		return nil, ErrValidation{Field: "windows", Message: "windows is required"}
	}
	if len(in.Windows) > 4 {
		return nil, ErrValidation{Field: "windows", Message: "at most 4 rate-limit windows are allowed"}
	}
	seen := make(map[string]bool, len(in.Windows))
	for _, w := range in.Windows {
		switch w.WindowKind {
		case "5h", "7d", "daily", "requests":
		default:
			return nil, ErrValidation{Field: "window_kind", Message: "window_kind must be 5h, 7d, daily, or requests"}
		}
		if seen[w.WindowKind] {
			return nil, ErrValidation{Field: "windows", Message: "duplicate window_kind"}
		}
		seen[w.WindowKind] = true
		if math.IsNaN(w.UtilizationPct) || math.IsInf(w.UtilizationPct, 0) || w.UtilizationPct < 0 || w.UtilizationPct > 100 {
			return nil, ErrValidation{Field: "utilization_pct", Message: "utilization_pct must be between 0 and 100"}
		}
		if !utf8.ValidString(w.Detail) || strings.ContainsRune(w.Detail, 0) || utf8.RuneCountInString(w.Detail) > 500 {
			return nil, ErrValidation{Field: "detail", Message: "detail must be at most 500 UTF-8 characters without null bytes"}
		}
	}

	var out []RuntimeRateLimitWindow
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		rt, err := q.LockRuntimeForClaim(ctx, db.LockRuntimeForClaimParams{WorkspaceID: wsID, ID: runtimeID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrRuntimeNotFound
		}
		if err != nil {
			return fmt.Errorf("lock runtime for rate limits: %w", err)
		}
		if !CanManageAgents(actorRole) && rt.OwnerUserID != actorUserID {
			return ErrRuntimeRateLimitForbidden
		}
		now := s.now()
		if len(in.Windows) == 0 {
			if err := q.DeleteRuntimeRateLimitsByRuntime(ctx, db.DeleteRuntimeRateLimitsByRuntimeParams{
				WorkspaceID: wsID,
				RuntimeID:   runtimeID,
			}); err != nil {
				return fmt.Errorf("clear runtime rate limits: %w", err)
			}
			out = []RuntimeRateLimitWindow{}
			return nil
		}
		for _, w := range in.Windows {
			if _, err := q.UpsertRuntimeRateLimit(ctx, db.UpsertRuntimeRateLimitParams{
				WorkspaceID:    wsID,
				RuntimeID:      runtimeID,
				WindowKind:     w.WindowKind,
				UtilizationPct: w.UtilizationPct,
				ResetsAt:       pgconv.TimestamptzPtr(w.ResetsAt),
				Detail:         strings.TrimSpace(w.Detail),
				UpdatedAt:      now,
			}); err != nil {
				return fmt.Errorf("upsert runtime rate limit: %w", err)
			}
		}
		rows, err := q.ListRuntimeRateLimitsByRuntimes(ctx, db.ListRuntimeRateLimitsByRuntimesParams{
			WorkspaceID: wsID,
			RuntimeIds:  []uuid.UUID{runtimeID},
		})
		if err != nil {
			return fmt.Errorf("reload runtime rate limits: %w", err)
		}
		out = make([]RuntimeRateLimitWindow, 0, len(rows))
		for _, r := range rows {
			out = append(out, toRuntimeRateLimitWindow(r))
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.publish(wsID, Actor{Type: ActorMember, ID: actorUserID}, EventRuntimeChanged, runtimeID)
	return out, nil
}
