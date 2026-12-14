"use client";

import {
  dashboardSummaryQueryOptions, paths, projectsQueryOptions,
  type DashboardDaily, type DashboardErrorByAgent, type DashboardErrorByCategory,
  type DashboardLeaderboardEntry, type DashboardRange, type DashboardTotals,
} from "@baton/core";
import {
  Avatar, Badge, Button, DataTable, SegmentedControl, Select, TableBody, TableCell,
  TableHead, TableHeaderCell, TableRow,
} from "@baton/ui";
import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { useMemo, useRef, useState } from "react";
import {
  formatCalendarDate, formatCount, formatDateTimeShort, formatUsd, formatUtcShortDate, t, useLanguage,
} from "../i18n";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { useWorkspace } from "../platform/workspace-guard";
import { ModelPricingDialog } from "../runtimes/model-pricing-dialog";
import { canManageAgents } from "../shared/agent-display";
import { LoadFeedback } from "../shared/load-feedback";

type DashboardTab = "throughput" | "errors";
type TrendMetric = "runs" | "tokens" | "spend";

const DAY_MS = 86_400_000;
const RANGE_DAYS: Record<DashboardRange, number> = {
  "7d": 7,
  "30d": 30,
  "90d": 90,
};

export function formatDashboardDuration(durationMs: number): string {
  if (!Number.isFinite(durationMs) || durationMs <= 0) return "0s";
  if (durationMs < 1_000) return `${Math.round(durationMs)}ms`;
  const totalSeconds = Math.floor(durationMs / 1_000);
  const hours = Math.floor(totalSeconds / 3_600);
  const minutes = Math.floor((totalSeconds % 3_600) / 60);
  const seconds = totalSeconds % 60;
  if (hours > 0) return minutes > 0 ? `${hours}h ${minutes}m` : `${hours}h`;
  if (minutes > 0) return seconds > 0 ? `${minutes}m ${seconds}s` : `${minutes}m`;
  return `${seconds}s`;
}

function formatCompactAxisValue(metric: TrendMetric, value: number): string {
  if (metric === "spend") {
    if (value <= 0) return "$0";
    return value >= 1 ? `$${value.toFixed(2)}` : `$${value.toFixed(4)}`;
  }
  if (!Number.isFinite(value) || value <= 0) return "0";
  if (value >= 1_000_000) {
    const scaled = value / 1_000_000;
    return `${scaled >= 10 ? Math.round(scaled) : Number(scaled.toFixed(1))}M`;
  }
  if (value >= 1_000) {
    const scaled = value / 1_000;
    return `${scaled >= 10 ? Math.round(scaled) : Number(scaled.toFixed(1))}K`;
  }
  return value === Math.floor(value) ? formatCount(value) : value.toFixed(1);
}

export function errorCategoryLabel(category: string): string {
  switch (category) {
    case "quota_exceeded": return t("dashboardErrQuotaExceeded");
    case "auth_failed": return t("dashboardErrAuthFailed");
    case "verification_failed": return t("dashboardErrVerificationFailed");
    case "budget_exceeded": return t("dashboardErrBudgetExceeded");
    case "doom_loop": return t("dashboardErrDoomLoop");
    case "runtime_offline": return t("dashboardErrRuntimeOffline");
    case "timeout": return t("dashboardErrTimeout");
    case "worktree_error": return t("dashboardErrWorktreeError");
    case "other":
    default:
      return t("dashboardErrOther");
  }
}

function toIsoDate(ms: number): string {
  return new Date(ms).toISOString().slice(0, 10);
}

function buildContinuousDailySeries(daily: readonly DashboardDaily[], range: DashboardRange): DashboardDaily[] {
  const days = RANGE_DAYS[range];
  const byDate = new Map(daily.map(row => [row.date, row]));
  const anchorIso = daily.reduce((latest, row) => (row.date > latest ? row.date : latest), toIsoDate(Date.now()));
  const anchorMs = Date.parse(`${anchorIso}T00:00:00Z`);
  return Array.from({ length: days }, (_, idx) => {
    const date = toIsoDate(anchorMs - (days - 1 - idx) * DAY_MS);
    return byDate.get(date) ?? {
      date,
      runCount: 0,
      completedRuns: 0,
      failedRuns: 0,
      durationMs: 0,
      inputTokens: 0,
      outputTokens: 0,
      totalTokens: 0,
      costUsd: 0,
    };
  });
}

function metricValueOf(day: DashboardDaily, metric: TrendMetric): number {
  if (metric === "tokens") return day.totalTokens;
  if (metric === "spend") return day.costUsd;
  return day.runCount;
}

export function DashboardPage() {
  useLanguage();
  const api = useApi();
  const workspace = useWorkspace();
  const canManage = canManageAgents(workspace.role);

  const [range, setRange] = useState<DashboardRange>("30d");
  const [projectId, setProjectId] = useState<string>("");
  const [activeTab, setActiveTab] = useState<DashboardTab>("throughput");
  const [showPricing, setShowPricing] = useState(false);

  const projectsQuery = useQuery({
    ...projectsQueryOptions(api, workspace.id),
    retry: false,
  });

  const summaryQuery = useQuery({
    ...dashboardSummaryQueryOptions(api, workspace.id, {
      range,
      projectId: projectId || null,
    }),
    placeholderData: keepPreviousData,
  });

  const rangeOptions = [
    { value: "7d", label: t("dashboardRange7d") },
    { value: "30d", label: t("dashboardRange30d") },
    { value: "90d", label: t("dashboardRange90d") },
  ] as const satisfies readonly { value: DashboardRange; label: string }[];

  const summary = summaryQuery.data;
  const continuousDaily = useMemo(
    () => (summary ? buildContinuousDailySeries(summary.daily, summary.range) : []),
    [summary],
  );

  return (
    <section className="grid gap-5">
      <header className="flex flex-wrap items-center justify-between gap-3">
        <h1 className="text-title font-semibold tracking-tight text-ink">{t("dashboardTitle")}</h1>

        <div className="flex flex-wrap items-center gap-2">
          <SegmentedControl
            label={t("dashboardRangeLabel")}
            options={rangeOptions}
            value={range}
            onChange={setRange}
          />
          <div className="w-44 shrink-0">
            <Select
              aria-label={t("dashboardProjectFilter")}
              value={projectId}
              onChange={event => setProjectId(event.target.value)}
            >
              <option value="">{t("dashboardAllProjects")}</option>
              {(projectsQuery.data?.projects ?? []).map(project => (
                <option key={project.id} value={project.id}>
                  {project.name}
                </option>
              ))}
            </Select>
          </div>
          {canManage && (
            <Button variant="secondary" onClick={() => setShowPricing(true)}>
              {t("modelPricingButton")}
            </Button>
          )}
          <Button
            variant="secondary"
            loading={summaryQuery.isFetching && !summaryQuery.isPending}
            onClick={() => { void summaryQuery.refetch(); }}
          >
            {t("refresh")}
          </Button>
        </div>
      </header>

      <LoadFeedback queries={[summaryQuery]} />

      {summary && (
        <div
          className={`grid gap-5 transition-opacity ${summaryQuery.isPlaceholderData ? "opacity-60" : ""}`}
          aria-busy={summaryQuery.isPlaceholderData || undefined}
        >
          <DashboardKpiGrid totals={summary.totals} />

          <div
            role="tablist"
            aria-label={t("dashboardTabsLabel")}
            className="flex items-center gap-1 border-b border-divider"
          >
            <button
              type="button"
              role="tab"
              aria-selected={activeTab === "throughput"}
              onClick={() => setActiveTab("throughput")}
              className={`relative -mb-px inline-flex cursor-pointer items-center gap-2 border-b-2 px-3 py-2 text-[13.5px] transition-colors focus-visible:outline-2 focus-visible:outline-offset-[-2px] focus-visible:outline-action ${
                activeTab === "throughput"
                  ? "border-action font-medium text-ink"
                  : "border-transparent text-muted hover:border-border-strong hover:text-ink"
              }`}
            >
              <span>{t("dashboardTabThroughput")}</span>
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={activeTab === "errors"}
              onClick={() => setActiveTab("errors")}
              className={`relative -mb-px inline-flex cursor-pointer items-center gap-2 border-b-2 px-3 py-2 text-[13.5px] transition-colors focus-visible:outline-2 focus-visible:outline-offset-[-2px] focus-visible:outline-action ${
                activeTab === "errors"
                  ? "border-action font-medium text-ink"
                  : "border-transparent text-muted hover:border-border-strong hover:text-ink"
              }`}
            >
              <span>{t("dashboardTabErrors")}</span>
              {summary.totals.failedRuns > 0 && (
                <span className="rounded-full bg-danger-surface px-1.5 py-0.5 text-dense leading-none font-medium text-danger-ink tabular-nums">
                  {formatCount(summary.totals.failedRuns)}
                </span>
              )}
            </button>
          </div>

          {activeTab === "throughput" ? (
            <div className="grid gap-5">
              <DailyTrendSvgCard daily={continuousDaily} />
              <LeaderboardCard rows={summary.leaderboard} workspaceSlug={workspace.slug} />
            </div>
          ) : (
            <ErrorAttributionPanel
              categories={summary.errorsByCategory}
              agents={summary.errorsByAgent}
              daily={continuousDaily}
              workspaceSlug={workspace.slug}
            />
          )}
        </div>
      )}

      {canManage && showPricing && <ModelPricingDialog onClose={() => setShowPricing(false)} />}
    </section>
  );
}

function DashboardKpiCard({
  label,
  value,
  subtitle,
}: {
  label: string;
  value: string;
  subtitle: string;
}) {
  return (
    <div className="grid content-start gap-1.5 rounded-panel border border-divider bg-surface p-5 shadow-(--shadow-card)">
      <dt className="text-caption font-medium text-muted">{label}</dt>
      <dd className="text-2xl leading-tight font-semibold tracking-tight text-ink tabular-nums">{value}</dd>
      <dd className="text-caption text-muted tabular-nums">{subtitle}</dd>
    </div>
  );
}

function DashboardKpiGrid({ totals }: { totals: DashboardTotals }) {
  const pctFormatted = totals.runCount === 0 ? "—" : `${totals.successRatePct.toFixed(1)}%`;
  return (
    <dl className="grid gap-3.5 sm:grid-cols-2 xl:grid-cols-4">
      <DashboardKpiCard
        label={t("dashboardKpiTotalRuns")}
        value={formatCount(totals.runCount)}
        subtitle={t("dashboardKpiRunsSubtitle", {
          completed: formatCount(totals.completedRuns),
          failed: formatCount(totals.failedRuns),
          cancelled: formatCount(totals.cancelledRuns),
        })}
      />
      <DashboardKpiCard
        label={t("dashboardKpiSuccessRate")}
        value={pctFormatted}
        subtitle={t("dashboardKpiSuccessSubtitle", {
          completed: formatCount(totals.completedRuns),
          total: formatCount(totals.runCount),
        })}
      />
      <DashboardKpiCard
        label={t("dashboardKpiTotalTokens")}
        value={formatCount(totals.totalTokens)}
        subtitle={t("dashboardKpiDurationSubtitle", {
          duration: formatDashboardDuration(totals.durationMs),
        })}
      />
      <DashboardKpiCard
        label={t("dashboardKpiSpend")}
        value={formatUsd(totals.costUsd)}
        subtitle={t("dashboardKpiSpendSubtitle")}
      />
    </dl>
  );
}

function DailyTrendSvgCard({ daily }: { daily: readonly DashboardDaily[] }) {
  const [metric, setMetric] = useState<TrendMetric>("runs");
  const [hoveredIndex, setHoveredIndex] = useState<number | null>(null);
  const barRefs = useRef<(SVGRectElement | null)[]>([]);

  const metricOptions = [
    { value: "runs", label: t("dashboardMetricRuns") },
    { value: "tokens", label: t("dashboardMetricTokens") },
    { value: "spend", label: t("dashboardMetricSpend") },
  ] as const satisfies readonly { value: TrendMetric; label: string }[];

  const maxVal = useMemo(
    () => daily.reduce((largest, day) => Math.max(largest, metricValueOf(day, metric)), 0),
    [daily, metric],
  );

  const activeDay = hoveredIndex !== null ? (daily[hoveredIndex] ?? null) : null;

  const svgWidth = 760;
  const svgHeight = 190;
  const padLeft = 52;
  const padRight = 12;
  const padTop = 12;
  const padBottom = 26;
  const plotWidth = svgWidth - padLeft - padRight;
  const plotHeight = svgHeight - padTop - padBottom;

  const tickStep = Math.max(1, Math.ceil(daily.length / 8));

  return (
    <section
      aria-label={t("dashboardDailyTrendTitle")}
      className="grid min-w-0 gap-3.5 rounded-panel border border-divider bg-surface p-4 shadow-(--shadow-card)"
    >
      <div className="flex flex-wrap items-center justify-between gap-3">
        <h2 className="text-body font-semibold text-ink">{t("dashboardDailyTrendTitle")}</h2>
        <SegmentedControl
          size="sm"
          label={t("dashboardMetricSelector")}
          options={metricOptions}
          value={metric}
          onChange={next => {
            setMetric(next);
            setHoveredIndex(null);
          }}
        />
      </div>

      {daily.length === 0 || maxVal <= 0 ? (
        <div
          role="img"
          aria-label={t("dashboardChartAria")}
          className="flex h-44 items-center justify-center rounded-control border border-dashed border-divider text-caption text-muted"
        >
          {t("dashboardChartEmpty")}
        </div>
      ) : (
        <div className="relative grid gap-2">
          <svg
            role="group"
            aria-label={t("dashboardChartAria")}
            viewBox={`0 0 ${svgWidth} ${svgHeight}`}
            className="h-52 w-full overflow-visible select-none"
          >
            {[0, 0.5, 1].map(fraction => {
              const y = padTop + plotHeight * (1 - fraction);
              return (
                <g key={fraction}>
                  <line
                    x1={padLeft}
                    x2={svgWidth - padRight}
                    y1={y}
                    y2={y}
                    stroke="currentColor"
                    strokeDasharray={fraction === 0 ? undefined : "3 3"}
                    className="text-divider"
                  />
                  <text
                    x={padLeft - 8}
                    y={y + 3.5}
                    textAnchor="end"
                    className="fill-muted text-[10px] tabular-nums"
                  >
                    {formatCompactAxisValue(metric, maxVal * fraction)}
                  </text>
                </g>
              );
            })}

            {daily.map((day, idx) => {
              const slotWidth = plotWidth / daily.length;
              const barWidth = Math.max(3, Math.min(28, slotWidth * 0.68));
              const xCenter = padLeft + slotWidth * idx + slotWidth / 2;
              const val = metricValueOf(day, metric);
              const barHeight = val > 0 ? Math.max(3, (val / maxVal) * plotHeight) : 0;
              const y = padTop + plotHeight - barHeight;
              const isActive = hoveredIndex === idx;
              const showXAxis = (daily.length - 1 - idx) % tickStep === 0;
              const rovingIndex = hoveredIndex ?? (daily.length - 1);
              const formattedMetric = metric === "tokens"
                ? formatCount(day.totalTokens)
                : metric === "spend"
                  ? formatUsd(day.costUsd)
                  : formatCount(day.runCount);

              return (
                <g key={day.date}>
                  <rect
                    x={xCenter - barWidth / 2}
                    y={y}
                    width={barWidth}
                    height={barHeight}
                    rx={2.5}
                    className={`transition-colors duration-(--duration-micro) ${isActive ? "fill-chart" : "fill-chart/80"}`}
                  />
                  {showXAxis && (
                    <text
                      x={xCenter}
                      y={svgHeight - 6}
                      textAnchor="middle"
                      className="fill-muted text-[10px] tabular-nums"
                    >
                      {formatUtcShortDate(`${day.date}T00:00:00Z`)}
                    </text>
                  )}
                  <rect
                    ref={node => { barRefs.current[idx] = node; }}
                    x={padLeft + slotWidth * idx}
                    y={padTop}
                    width={slotWidth}
                    height={plotHeight}
                    fill="transparent"
                    tabIndex={idx === rovingIndex ? 0 : -1}
                    role="graphics-symbol"
                    data-trend-date={day.date}
                    aria-label={`${formatCalendarDate(day.date)}: ${formattedMetric}`}
                    onMouseEnter={() => setHoveredIndex(idx)}
                    onMouseLeave={() => setHoveredIndex(prev => (prev === idx ? null : prev))}
                    onFocus={() => setHoveredIndex(idx)}
                    onBlur={() => setHoveredIndex(prev => (prev === idx ? null : prev))}
                    onKeyDown={event => {
                      const next = event.key === "ArrowLeft"
                        ? Math.max(0, idx - 1)
                        : event.key === "ArrowRight"
                          ? Math.min(daily.length - 1, idx + 1)
                          : event.key === "Home"
                            ? 0
                            : event.key === "End"
                              ? daily.length - 1
                              : undefined;
                      if (next === undefined) return;
                      event.preventDefault();
                      setHoveredIndex(next);
                      barRefs.current[next]?.focus();
                    }}
                    className="cursor-pointer focus-visible:outline-2 focus-visible:outline-action"
                  />
                </g>
              );
            })}
          </svg>

          {activeDay && (
            <div
              role="status"
              data-testid="dashboard-trend-tooltip"
              className="flex flex-wrap items-center justify-between gap-3 rounded-control border border-divider bg-surface-subtle/60 px-3 py-2 text-caption text-ink tabular-nums"
            >
              <span className="font-semibold">{formatCalendarDate(activeDay.date)}</span>
              <div className="flex flex-wrap items-center gap-3 text-muted">
                <span>
                  {t("dashboardTooltipRuns", {
                    runs: formatCount(activeDay.runCount),
                    completed: formatCount(activeDay.completedRuns),
                    failed: formatCount(activeDay.failedRuns),
                  })}
                </span>
                <span>{t("dashboardTooltipTokens", { tokens: formatCount(activeDay.totalTokens) })}</span>
                <span>{t("dashboardTooltipSpend", { spend: formatUsd(activeDay.costUsd) })}</span>
              </div>
            </div>
          )}
        </div>
      )}
    </section>
  );
}

function LeaderboardCard({
  rows,
  workspaceSlug,
}: {
  rows: readonly DashboardLeaderboardEntry[];
  workspaceSlug: string;
}) {
  return (
    <section
      aria-label={t("dashboardLeaderboardTitle")}
      className="grid min-w-0 gap-3.5 rounded-panel border border-divider bg-surface p-4 shadow-(--shadow-card)"
    >
      <h2 className="text-body font-semibold text-ink">{t("dashboardLeaderboardTitle")}</h2>

      {rows.length === 0 ? (
        <p className="text-control text-muted">{t("dashboardLeaderboardEmpty")}</p>
      ) : (
        <DataTable variant="flush" className="-mx-4 -mb-4">
          <TableHead>
            <TableHeaderCell>{t("dashboardColRank")}</TableHeaderCell>
            <TableHeaderCell>{t("dashboardColAgent")}</TableHeaderCell>
            <TableHeaderCell align="end">{t("dashboardColRuns")}</TableHeaderCell>
            <TableHeaderCell>{t("dashboardColSuccessRate")}</TableHeaderCell>
            <TableHeaderCell align="end">{t("dashboardColAvgDuration")}</TableHeaderCell>
            <TableHeaderCell align="end">{t("dashboardColTokens")}</TableHeaderCell>
            <TableHeaderCell align="end">{t("dashboardColSpend")}</TableHeaderCell>
          </TableHead>
          <TableBody>
            {rows.map((entry, idx) => {
              const clampedPct = Math.max(0, Math.min(100, entry.successRatePct));
              const rateBarClass = clampedPct >= 90
                ? "bg-online"
                : clampedPct >= 70
                  ? "bg-warning-ink"
                  : "bg-danger-ink";
              const displayName = entry.agentName || t("usageUnknownAgent");

              return (
                <TableRow key={entry.agentId}>
                  <TableCell className="w-14 font-mono text-caption text-muted tabular-nums">
                    #{idx + 1}
                  </TableCell>
                  <TableHeaderCell scope="row" className="min-w-48">
                    <div className="flex min-w-0 items-center gap-2.5">
                      <Avatar
                        kind="agent"
                        size="sm"
                        name={displayName}
                        avatar={entry.agentAvatar || undefined}
                        seed={entry.agentId}
                      />
                      <NavigationLink
                        variant="title"
                        href={paths.agent(workspaceSlug, entry.agentId)}
                        className="min-w-0 truncate"
                      >
                        {displayName}
                      </NavigationLink>
                    </div>
                  </TableHeaderCell>
                  <TableCell numeric className="font-medium">{formatCount(entry.runCount)}</TableCell>
                  <TableCell className="min-w-36">
                    <div className="flex items-center gap-2">
                      <div className="h-1.5 flex-1 overflow-hidden rounded-full bg-surface-subtle">
                        <div
                          className={`h-full rounded-full ${rateBarClass}`}
                          style={{ width: `${clampedPct}%`, minWidth: clampedPct > 0 ? 3 : 0 }}
                        />
                      </div>
                      <span className="w-12 text-right text-caption font-medium text-ink tabular-nums">
                        {entry.successRatePct.toFixed(1)}%
                      </span>
                    </div>
                  </TableCell>
                  <TableCell numeric>{formatDashboardDuration(entry.avgDurationMs)}</TableCell>
                  <TableCell numeric>{formatCount(entry.totalTokens)}</TableCell>
                  <TableCell numeric>{formatUsd(entry.costUsd)}</TableCell>
                </TableRow>
              );
            })}
          </TableBody>
        </DataTable>
      )}
    </section>
  );
}

function ErrorAttributionPanel({
  categories,
  agents,
  daily,
  workspaceSlug,
}: {
  categories: readonly DashboardErrorByCategory[];
  agents: readonly DashboardErrorByAgent[];
  daily: readonly DashboardDaily[];
  workspaceSlug: string;
}) {
  const maxDailyFailures = daily.reduce((largest, day) => Math.max(largest, day.failedRuns), 0);

  return (
    <div className="grid gap-5 lg:grid-cols-2">
      <section
        aria-label={t("dashboardErrorsByCategoryTitle")}
        className="grid content-start gap-3.5 rounded-panel border border-divider bg-surface p-4 shadow-(--shadow-card)"
      >
        <h2 className="text-body font-semibold text-ink">{t("dashboardErrorsByCategoryTitle")}</h2>

        {categories.length === 0 ? (
          <p className="text-control text-muted">{t("dashboardErrorsEmpty")}</p>
        ) : (
          <ul className="grid gap-3">
            {categories.map(item => {
              const clampedShare = Math.max(0, Math.min(100, item.sharePct));
              return (
                <li key={item.category} className="grid gap-1.5">
                  <div className="flex flex-wrap items-baseline justify-between gap-2 text-control">
                    <span className="font-medium text-ink">{errorCategoryLabel(item.category)}</span>
                    <span className="text-caption text-muted tabular-nums">
                      {t("dashboardErrorShareCount", {
                        count: formatCount(item.count),
                        pct: item.sharePct.toFixed(1),
                      })}
                    </span>
                  </div>
                  <div className="h-2 w-full overflow-hidden rounded-full bg-surface-subtle">
                    <div
                      className="h-full w-full origin-left rounded-full bg-danger-ink/85 transition-transform duration-(--duration-sheet) ease-(--ease-out-quart) motion-reduce:transition-none"
                      style={{ transform: `scaleX(${item.count > 0 ? Math.max(0.02, clampedShare / 100) : 0})` }}
                    />
                  </div>
                  {item.latestAt && (
                    <span className="text-dense text-muted tabular-nums">
                      {t("dashboardErrorLatestAt", { time: formatDateTimeShort(item.latestAt) })}
                    </span>
                  )}
                </li>
              );
            })}
          </ul>
        )}
      </section>

      <div className="grid content-start gap-5">
        <section
          aria-label={t("dashboardDailyFailuresTitle")}
          className="grid gap-3 rounded-panel border border-divider bg-surface p-4 shadow-(--shadow-card)"
        >
          <h2 className="text-body font-semibold text-ink">{t("dashboardDailyFailuresTitle")}</h2>
          {maxDailyFailures <= 0 ? (
            <p className="text-caption text-muted">{t("dashboardErrorsEmpty")}</p>
          ) : (
            <div className="flex h-24 items-end gap-1 pt-2">
              {daily.map(day => {
                const heightPct = (day.failedRuns / maxDailyFailures) * 100;
                const tip = t("dashboardDailyFailureTooltip", {
                  date: formatCalendarDate(day.date),
                  count: formatCount(day.failedRuns),
                });
                return (
                  <div
                    key={day.date}
                    title={tip}
                    aria-label={tip}
                    className="flex h-full min-w-0 flex-1 items-end"
                  >
                    <span
                      className={`block w-full rounded-t-[2px] ${
                        day.failedRuns > 0 ? "bg-danger-ink/80" : "bg-surface-subtle"
                      }`}
                      style={{ height: day.failedRuns > 0 ? `${Math.max(8, heightPct)}%` : "3px" }}
                    />
                  </div>
                );
              })}
            </div>
          )}
        </section>

        <section
          aria-label={t("dashboardErrorsByAgentTitle")}
          className="grid gap-3.5 rounded-panel border border-divider bg-surface p-4 shadow-(--shadow-card)"
        >
          <h2 className="text-body font-semibold text-ink">{t("dashboardErrorsByAgentTitle")}</h2>
          {agents.length === 0 ? (
            <p className="text-control text-muted">{t("dashboardErrorsEmpty")}</p>
          ) : (
            <DataTable variant="flush" className="-mx-4 -mb-4">
              <TableHead>
                <TableHeaderCell>{t("dashboardColAgent")}</TableHeaderCell>
                <TableHeaderCell align="end">{t("dashboardColFailedRuns")}</TableHeaderCell>
                <TableHeaderCell>{t("dashboardColTopCategory")}</TableHeaderCell>
              </TableHead>
              <TableBody>
                {agents.map(agent => {
                  const displayName = agent.agentName || t("usageUnknownAgent");
                  return (
                    <TableRow key={agent.agentId}>
                      <TableHeaderCell scope="row">
                        <NavigationLink
                          variant="title"
                          href={paths.agent(workspaceSlug, agent.agentId)}
                          className="truncate"
                        >
                          {displayName}
                        </NavigationLink>
                      </TableHeaderCell>
                      <TableCell numeric className="font-medium text-danger-ink">
                        {formatCount(agent.failedRuns)}
                      </TableCell>
                      <TableCell>
                        <Badge tone="danger">{errorCategoryLabel(agent.topCategory)}</Badge>
                      </TableCell>
                    </TableRow>
                  );
                })}
              </TableBody>
            </DataTable>
          )}
        </section>
      </div>
    </div>
  );
}
