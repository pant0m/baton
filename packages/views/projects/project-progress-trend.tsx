"use client";

import { projectProgressQueryOptions, type ProjectProgressPoint } from "@baton/core";
import { Badge } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useMemo } from "react";
import { formatCalendarDate, t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";

const CHART_WIDTH = 280;
const CHART_HEIGHT = 96;
const PAD_LEFT = 24;
const PAD_RIGHT = 12;
const PAD_TOP = 8;
const PAD_BOTTOM = 18;
const PLOT_WIDTH = CHART_WIDTH - PAD_LEFT - PAD_RIGHT;
const PLOT_HEIGHT = CHART_HEIGHT - PAD_TOP - PAD_BOTTOM;

export function trimProgressSeries(points: readonly ProjectProgressPoint[]): ProjectProgressPoint[] {
  const firstActive = points.findIndex(point => point.scope > 0 || point.completed > 0);
  if (firstActive === -1) return [];
  const start = Math.max(0, firstActive - 1);
  return points.slice(start);
}

export function forecastIntervals(historyIntervals: number, lastWeek: string, completionDate: string): number {
  const weeks = Math.max(1 / 7, (Date.parse(completionDate) - Date.parse(lastWeek)) / (7 * 86_400_000));
  if (!Number.isFinite(weeks)) return 0;
  if (weeks <= historyIntervals) return weeks;
  // A saturating taper distinguishes long forecasts while reserving 35% of the plot for history.
  const excess = Math.log1p(weeks - historyIntervals) / Math.log1p(156);
  return historyIntervals * (1 + (0.65 / 0.35 - 1) * excess / (1 + excess));
}

function formatShortWeek(isoDate: string): string {
  return isoDate.length >= 10 ? isoDate.slice(5, 10) : isoDate;
}

function formatWeeklyRate(rate: number): string {
  const rounded = Math.round(rate * 10) / 10;
  return Number.isInteger(rounded) ? String(rounded) : rounded.toFixed(1);
}

export function ProjectProgressTrend({
  projectId,
  targetDate,
  enabled = true,
}: {
  projectId: string;
  targetDate?: string | null;
  enabled?: boolean;
}) {
  const api = useApi();
  const workspace = useWorkspace();
  const query = useQuery({
    ...projectProgressQueryOptions(api, workspace.id, projectId),
    enabled,
    retry: false,
  });

  const series = useMemo(
    () => trimProgressSeries(query.data?.points ?? []),
    [query.data?.points],
  );

  if (query.isPending) {
    return <div className="h-24 animate-pulse rounded-control bg-surface-subtle/60" aria-hidden="true" />;
  }
  if (query.isError || !query.data || series.length === 0) return null;

  const last = series[series.length - 1]!;
  const remaining = Math.max(0, last.scope - last.completed);
  const { forecastCompletionDate, weeklyCompletionRate } = query.data;
  const hasForecast = Boolean(forecastCompletionDate && weeklyCompletionRate && remaining > 0);
  const maxY = Math.max(1, ...series.map(point => Math.max(point.scope, point.completed)));

  const historyIntervals = Math.max(1, series.length - 1);
  const forecastSlots = hasForecast && forecastCompletionDate ? forecastIntervals(historyIntervals, last.weekStart, forecastCompletionDate) : 0;
  const totalSlots = historyIntervals + forecastSlots;
  const xForIndex = (idx: number) => PAD_LEFT + (idx / totalSlots) * PLOT_WIDTH;
  const yForValue = (value: number) => PAD_TOP + PLOT_HEIGHT - (value / maxY) * PLOT_HEIGHT;

  const scopePolyline = series.map((point, idx) => `${xForIndex(idx).toFixed(1)},${yForValue(point.scope).toFixed(1)}`).join(" ");
  const completedPolyline = series.map((point, idx) => `${xForIndex(idx).toFixed(1)},${yForValue(point.completed).toFixed(1)}`).join(" ");
  const lastX = xForIndex(series.length - 1);
  const firstX = xForIndex(0);
  const baselineY = PAD_TOP + PLOT_HEIGHT;
  const completedArea = `${firstX.toFixed(1)},${baselineY.toFixed(1)} ${completedPolyline} ${lastX.toFixed(1)},${baselineY.toFixed(1)}`;
  const forecastX = xForIndex(totalSlots);
  const forecastY = yForValue(last.scope);
  const isBehindTarget = Boolean(targetDate && forecastCompletionDate && forecastCompletionDate > targetDate);

  return (
    <div className="grid gap-2">
      <div className="flex flex-wrap items-center justify-between gap-2 text-dense text-muted">
        <div className="flex items-center gap-3">
          <span className="inline-flex items-center gap-1.5">
            <span aria-hidden="true" className="h-0.5 w-3 rounded-full bg-muted/65" />
            <span>{t("projectProgressTrendScope")}</span>
          </span>
          <span className="inline-flex items-center gap-1.5 text-ink">
            <span aria-hidden="true" className="h-0.5 w-3 rounded-full bg-action" />
            <span>{t("projectProgressTrendCompleted")}</span>
          </span>
        </div>
        <span className="tabular-nums">{last.completed}/{last.scope}</span>
      </div>

      <svg
        role="img"
        aria-label={t("projectProgressTrendAria")}
        viewBox={`0 0 ${CHART_WIDTH} ${CHART_HEIGHT}`}
        className="h-24 w-full overflow-visible"
      >
        <title>{t("projectProgressTrendAria")}</title>
        <line
          x1={PAD_LEFT}
          y1={PAD_TOP}
          x2={CHART_WIDTH - PAD_RIGHT}
          y2={PAD_TOP}
          className="stroke-divider/70"
          strokeDasharray="2 3"
          strokeWidth={1}
        />
        <line
          x1={PAD_LEFT}
          y1={baselineY}
          x2={CHART_WIDTH - PAD_RIGHT}
          y2={baselineY}
          className="stroke-divider"
          strokeWidth={1}
        />

        <text x={PAD_LEFT - 4} y={PAD_TOP + 4} textAnchor="end" className="fill-muted text-[9px] tabular-nums">
          {maxY}
        </text>
        <text x={PAD_LEFT - 4} y={baselineY + 3} textAnchor="end" className="fill-muted text-[9px] tabular-nums">
          0
        </text>

        <polygon points={completedArea} className="fill-action/12" />
        {series.length > 1 && (
          <>
            <polyline
              fill="none"
              points={scopePolyline}
              className="stroke-muted/70"
              strokeWidth={1.5}
              strokeLinecap="round"
              strokeLinejoin="round"
            />
            <polyline
              fill="none"
              points={completedPolyline}
              className="stroke-action"
              strokeWidth={2}
              strokeLinecap="round"
              strokeLinejoin="round"
            />
          </>
        )}

        <circle cx={lastX} cy={yForValue(last.scope)} r={2.2} className="fill-muted/80" />
        <circle cx={lastX} cy={yForValue(last.completed)} r={2.8} className="fill-action" />

        {hasForecast && (
          <>
            <line
              x1={lastX}
              y1={yForValue(last.completed)}
              x2={forecastX}
              y2={forecastY}
              className="stroke-action/75"
              strokeWidth={1.5}
              strokeDasharray="3 3"
            />
            <circle cx={forecastX} cy={forecastY} r={2.5} className="fill-surface stroke-action" strokeWidth={1.5} />
          </>
        )}

        <text x={firstX} y={CHART_HEIGHT - 3} textAnchor="start" className="fill-muted text-[9px] tabular-nums">
          {formatShortWeek(series[0]!.weekStart)}
        </text>
        <text
          x={hasForecast ? forecastX : lastX}
          y={CHART_HEIGHT - 3}
          textAnchor="end"
          className="fill-muted text-[9px] tabular-nums"
        >
          {hasForecast && forecastCompletionDate
            ? formatShortWeek(forecastCompletionDate)
            : formatShortWeek(last.weekStart)}
        </text>
      </svg>

      {hasForecast && forecastCompletionDate && weeklyCompletionRate !== null && (
        <div className="flex flex-wrap items-center gap-2 text-caption">
          <span className="tabular-nums text-muted">
            {t("projectProgressForecast", {
              date: formatCalendarDate(forecastCompletionDate),
              rate: formatWeeklyRate(weeklyCompletionRate),
            })}
          </span>
          {isBehindTarget && <Badge tone="warning">{t("projectProgressForecastBehind")}</Badge>}
        </div>
      )}

      {!hasForecast && remaining > 0 && (
        <p className="text-caption text-muted">{t("projectProgressForecastUnavailable")}</p>
      )}
    </div>
  );
}
