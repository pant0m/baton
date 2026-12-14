"use client";

import { projectProgressQueryOptions, type ProjectProgressPoint } from "@baton/core";
import { TrendChart } from "../shared/trend-chart";
import { Badge } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useMemo } from "react";
import { formatCalendarDate, t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";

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
    return <div className="h-24 animate-pulse rounded-control bg-surface-subtle/60 motion-reduce:animate-none" aria-hidden="true" />;
  }
  if (query.isError || !query.data || series.length === 0) return null;

  const last = series[series.length - 1]!;
  const remaining = Math.max(0, last.scope - last.completed);
  const { forecastCompletionDate, weeklyCompletionRate } = query.data;
  const hasForecast = Boolean(forecastCompletionDate && weeklyCompletionRate && remaining > 0);

  const historyIntervals = Math.max(1, series.length - 1);
  const forecastSlots = hasForecast && forecastCompletionDate ? forecastIntervals(historyIntervals, last.weekStart, forecastCompletionDate) : 0;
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

      <TrendChart
        label={t("projectProgressTrendAria")}
        points={series.map(point => ({ date: point.weekStart, value: point.completed, reference: point.scope }))}
        forecast={hasForecast && forecastCompletionDate ? { date: forecastCompletionDate, value: last.scope, slots: forecastSlots } : undefined}
      />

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
