"use client";

import type { RuntimeDailyMetric } from "@baton/core";
import { Badge } from "@baton/ui";
import { useMemo, useState } from "react";
import { formatCount, formatUsd, t } from "../i18n";

const DAY_MS = 86_400_000;
const WEEKS = 26;
const DAYS_PER_WEEK = 7;

interface HeatmapCell {
  date: string;
  weekIndex: number;
  dayIndex: number;
  runCount: number;
  totalTokens: number;
  costUsd: number;
  level: 0 | 1 | 2 | 3 | 4;
  isFuture: boolean;
}

const utcMonthFormatter = new Intl.DateTimeFormat("en-US", { month: "short", timeZone: "UTC" });

function toIsoDate(ms: number): string {
  return new Date(ms).toISOString().slice(0, 10);
}

function intensityLevel(runCount: number, maxRuns: number): 0 | 1 | 2 | 3 | 4 {
  if (runCount <= 0 || maxRuns <= 0) return 0;
  const ratio = runCount / maxRuns;
  if (ratio <= 0.25) return 1;
  if (ratio <= 0.5) return 2;
  if (ratio <= 0.75) return 3;
  return 4;
}

const levelClassNames: Record<0 | 1 | 2 | 3 | 4, string> = {
  0: "bg-surface-subtle border-divider/60",
  1: "bg-online/25 border-online/30",
  2: "bg-online/50 border-online/50",
  3: "bg-online/75 border-online/75",
  4: "bg-online border-online",
};

export function ActivityHeatmap({
  daily,
  referenceDate,
}: {
  daily: readonly RuntimeDailyMetric[];
  /** Optional anchor YYYY-MM-DD for deterministic rendering. */
  referenceDate?: string;
}) {
  const [activeCell, setActiveCell] = useState<HeatmapCell | null>(null);

  const { weeks, monthLabels, totalRuns, totalSpend, busiestDay } = useMemo(() => {
    const byDate = new Map(daily.map(row => [row.date, row]));
    const todayIso = referenceDate ?? toIsoDate(Date.now());
    const anchorIso = daily.reduce((latest, row) => (row.date > latest ? row.date : latest), todayIso);
    const anchorMs = Date.parse(`${anchorIso}T00:00:00Z`);
    const anchorWeekdayMondayFirst = (new Date(anchorMs).getUTCDay() + 6) % 7;
    const currentWeekMondayMs = anchorMs - anchorWeekdayMondayFirst * DAY_MS;
    const firstMondayMs = currentWeekMondayMs - (WEEKS - 1) * DAYS_PER_WEEK * DAY_MS;

    let maxRuns = 0;
    let runsSum = 0;
    let spendSum = 0;
    let busiest: { date: string; runCount: number } | null = null;

    const rawWeeks: Array<Array<Omit<HeatmapCell, "level">>> = [];
    const headers: Array<{ weekIndex: number; label: string }> = [];
    let lastMonthKey = "";

    for (let w = 0; w < WEEKS; w++) {
      const col: Array<Omit<HeatmapCell, "level">> = [];
      const mondayMs = firstMondayMs + w * DAYS_PER_WEEK * DAY_MS;
      const mondayDate = new Date(mondayMs);
      const monthKey = `${mondayDate.getUTCFullYear()}-${mondayDate.getUTCMonth()}`;
      if (monthKey !== lastMonthKey) {
        lastMonthKey = monthKey;
        headers.push({ weekIndex: w, label: utcMonthFormatter.format(mondayDate) });
      }

      for (let d = 0; d < DAYS_PER_WEEK; d++) {
        const cellMs = mondayMs + d * DAY_MS;
        const iso = toIsoDate(cellMs);
        const isFuture = cellMs > anchorMs;
        const metric = byDate.get(iso);
        const runCount = isFuture ? 0 : (metric?.runCount ?? 0);
        const totalTokens = isFuture ? 0 : (metric?.totalTokens ?? 0);
        const costUsd = isFuture ? 0 : (metric?.costUsd ?? 0);

        if (!isFuture) {
          runsSum += runCount;
          spendSum += costUsd;
          if (runCount > maxRuns) maxRuns = runCount;
          if (runCount > 0 && (!busiest || runCount > busiest.runCount || (runCount === busiest.runCount && iso > busiest.date))) {
            busiest = { date: iso, runCount };
          }
        }

        col.push({
          date: iso,
          weekIndex: w,
          dayIndex: d,
          runCount,
          totalTokens,
          costUsd,
          isFuture,
        });
      }
      rawWeeks.push(col);
    }

    const hydratedWeeks: HeatmapCell[][] = rawWeeks.map(col =>
      col.map(cell => ({
        ...cell,
        level: cell.isFuture ? 0 : intensityLevel(cell.runCount, maxRuns),
      })),
    );

    return {
      weeks: hydratedWeeks,
      monthLabels: headers,
      totalRuns: runsSum,
      totalSpend: spendSum,
      busiestDay: busiest,
    };
  }, [daily, referenceDate]);

  const monthByWeek = useMemo(() => new Map(monthLabels.map(item => [item.weekIndex, item.label])), [monthLabels]);

  const busiestLabel = busiestDay
    ? `${busiestDay.date} (${formatCount(busiestDay.runCount)})`
    : t("runtimeHeatmapNone");

  function tooltipText(cell: HeatmapCell): string {
    return t("runtimeHeatmapTooltip", {
      date: cell.date,
      runs: formatCount(cell.runCount),
      tokens: formatCount(cell.totalTokens),
      cost: formatUsd(cell.costUsd),
    });
  }

  return (
    <section
      aria-label={t("runtimeHeatmapTitle")}
      className="grid gap-3 rounded-control border border-divider bg-surface p-3.5"
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h3 className="text-caption font-semibold text-ink">{t("runtimeHeatmapTitle")}</h3>
        <div className="flex flex-wrap items-center gap-1.5">
          <Badge tone="neutral">{t("runtimeHeatmapBusiestDay", { value: busiestLabel })}</Badge>
          <Badge tone="info">{t("runtimeHeatmapTotalRuns", { count: formatCount(totalRuns) })}</Badge>
          <Badge tone="accent">{t("runtimeHeatmapTotalSpend", { cost: formatUsd(totalSpend) })}</Badge>
        </div>
      </div>

      <div className="overflow-x-auto pb-1">
        <div className="inline-grid gap-1">
          <div className="flex items-center gap-1 pl-6 text-[10px] leading-none text-muted select-none">
            {weeks.map((_, weekIdx) => (
              <span key={weekIdx} className="w-3 shrink-0 overflow-visible whitespace-nowrap">
                {monthByWeek.get(weekIdx) ?? ""}
              </span>
            ))}
          </div>

          <div className="flex items-start gap-1.5">
            <div
              aria-hidden="true"
              className="grid w-4 shrink-0 grid-rows-7 gap-1 text-right text-[10px] leading-3 text-muted select-none"
            >
              <span>{t("runtimeHeatmapDayMon")}</span>
              <span />
              <span>{t("runtimeHeatmapDayWed")}</span>
              <span />
              <span>{t("runtimeHeatmapDayFri")}</span>
              <span />
              <span />
            </div>

            <div className="flex gap-1" role="grid" aria-label={t("runtimeHeatmapTitle")}>
              {weeks.map((col, weekIdx) => (
                <div key={weekIdx} role="row" className="grid grid-rows-7 gap-1">
                  {col.map(cell => {
                    const label = tooltipText(cell);
                    return (
                      <button
                        key={cell.date}
                        type="button"
                        role="gridcell"
                        disabled={cell.isFuture}
                        data-date={cell.date}
                        data-level={cell.level}
                        aria-label={label}
                        title={label}
                        onMouseEnter={() => setActiveCell(cell)}
                        onMouseLeave={() => setActiveCell(prev => (prev?.date === cell.date ? null : prev))}
                        onFocus={() => setActiveCell(cell)}
                        onBlur={() => setActiveCell(prev => (prev?.date === cell.date ? null : prev))}
                        className={`size-3 rounded-[3px] border transition-transform hover:scale-125 focus-visible:outline-2 focus-visible:outline-offset-1 focus-visible:outline-action disabled:pointer-events-none disabled:opacity-25 ${levelClassNames[cell.level]}`}
                      />
                    );
                  })}
                </div>
              ))}
            </div>
          </div>
        </div>
      </div>

      <div className="flex flex-wrap items-center justify-between gap-2 text-dense text-muted">
        <span role="status" className="min-h-4 tabular-nums">
          {activeCell ? tooltipText(activeCell) : ""}
        </span>
        <div className="inline-flex items-center gap-1 select-none" aria-hidden="true">
          <span>{t("runtimeHeatmapLess")}</span>
          {([0, 1, 2, 3, 4] as const).map(level => (
            <span key={level} className={`size-2.5 rounded-[2px] border ${levelClassNames[level]}`} />
          ))}
          <span>{t("runtimeHeatmapMore")}</span>
        </div>
      </div>
    </section>
  );
}
