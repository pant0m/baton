"use client";

import {
  paths, usageSummaryQueryOptions,
  type Agent, type UsageByAgent, type UsageByModel, type UsageDaily, type UsageRange, type UsageScope, type UsageSummary,
} from "@baton/core";
import {
  Avatar, Badge, BarChart, BarChartIcon, DataTable, EmptyState, SegmentedControl, TableBody, TableCell, TableHead, TableHeaderCell,
  TableRow, type BarChartItem,
} from "@baton/ui";
import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { useState, type ReactNode } from "react";
import { useWorkspaceAgents } from "../shared/actor-options";
import { formatCount as count, formatUtcMonthDay, formatUtcShortDate, t } from "../i18n";
import { useWorkspace } from "../platform/workspace-guard";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { formatReportedCost, formatRunCost } from "../runs/run-display";
import { LoadFeedback } from "../shared/load-feedback";
import { UsageQuotaSection } from "./usage-quota-section";

type UsageMetric = "tokens" | "cost" | "duration" | "runs";

const rangeOptions = [
  { value: "7d", get label() { return t("usageRange7d"); } },
  { value: "30d", get label() { return t("usageRange30d"); } },
  { value: "all", get label() { return t("usageRangeAll"); } },
] as const satisfies readonly { value: UsageRange; label: string }[];
const scopeOptions = [
  { value: "issue", get label() { return t("usageScopeIssue"); } },
  { value: "my_chats", get label() { return t("usageScopeMyChats"); } },
] as const satisfies readonly { value: UsageScope; label: string }[];
const dailyMetricOptions = [
  { value: "tokens", get label() { return t("usageDailyTokens"); } },
  { value: "cost", get label() { return t("usageDailyMetricCost"); } },
  { value: "duration", get label() { return t("usageDailyMetricDuration"); } },
  { value: "runs", get label() { return t("usageDailyRuns"); } },
] as const satisfies readonly { value: UsageMetric; label: string }[];
const dailyMetricLabels: Record<UsageMetric, string> = {
  get tokens() { return t("usageDailyTokens"); },
  get cost() { return t("usageDailyMetricCost"); },
  get duration() { return t("usageDailyMetricDuration"); },
  get runs() { return t("usageDailyRuns"); },
};
const leaderboardSortOptions = [
  { value: "tokens", get label() { return t("usageSortTokens"); } },
  { value: "cost", get label() { return t("usageSortCost"); } },
  { value: "duration", get label() { return t("usageSortDuration"); } },
  { value: "runs", get label() { return t("usageSortRuns"); } },
] as const satisfies readonly { value: UsageMetric; label: string }[];
const rangeDays: Partial<Record<UsageRange, number>> = { "7d": 7, "30d": 30 };

const dayMs = 86_400_000;

export function formatUsageCost({ costUsd, costReportedRows, costTotalRows }: {
  costUsd: number | null; costReportedRows: number; costTotalRows: number;
}) {
  return formatReportedCost(costReportedRows === 0 ? null : costUsd, costReportedRows < costTotalRows);
}

/** Compact wall-clock duration for analytics cards and tables, e.g. `44m 54s`, `1h 12m`, `0s`. */
export function formatUsageDuration(durationMs: number): string {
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

function formatCompactNumber(value: number): string {
  if (!Number.isFinite(value) || value <= 0) return "0";
  if (value >= 1_000_000) {
    const scaled = value / 1_000_000;
    return `${scaled >= 10 ? Math.round(scaled) : Number(scaled.toFixed(1))}M`;
  }
  if (value >= 1_000) {
    const scaled = value / 1_000;
    return `${scaled >= 10 ? Math.round(scaled) : Number(scaled.toFixed(1))}K`;
  }
  return count(Math.round(value));
}

function formatAxisTick(metric: UsageMetric, value: number): string {
  if (metric === "tokens") return formatCompactNumber(value);
  if (metric === "cost") {
    if (value <= 0) return "$0";
    return value >= 1 ? `$${value.toFixed(2)}` : `$${value.toFixed(4)}`;
  }
  if (metric === "duration") return formatUsageDuration(Math.round(value));
  return value === Math.floor(value) ? count(value) : value.toFixed(1);
}

const isoDay = (time: number) => new Date(time).toISOString().slice(0, 10);

// Fixed windows show every day, including quiet ones, so the bars read as a continuous timeline.
function dailySeries(daily: readonly UsageDaily[], range: UsageRange): UsageDaily[] {
  const days = rangeDays[range];
  if (days === undefined) return [...daily].sort((a, b) => a.date.localeCompare(b.date));
  const byDate = new Map(daily.map(day => [day.date, day]));
  const latest = daily.reduce((end, day) => (day.date > end ? day.date : end), isoDay(Date.now()));
  const end = Date.parse(`${latest}T00:00:00Z`);
  return Array.from({ length: days }, (_, index) => {
    const date = isoDay(end - (days - 1 - index) * dayMs);
    return byDate.get(date) ?? {
      date,
      runCount: 0,
      totalTokens: 0,
      inputTokens: 0,
      outputTokens: 0,
      cacheReadTokens: 0,
      cacheWriteTokens: 0,
      durationMs: 0,
      costUsd: null,
    };
  });
}

function chartItems(daily: readonly UsageDaily[], metric: UsageMetric): BarChartItem[] {
  return daily.map(day => {
    const time = new Date(`${day.date}T00:00:00Z`);
    const label = formatUtcMonthDay(time);
    const shortLabel = formatUtcShortDate(time);
    const tokens = t("usageDailyTokensValue", { count: count(day.totalTokens) });
    const runs = t("usageDailyRunsValue", { count: count(day.runCount) });
    const duration = formatUsageDuration(day.durationMs);
    const costValue = day.costUsd === null ? t("runUnknown") : formatRunCost(day.costUsd);
    const costSuffix = day.costUsd === null ? "" : ` · ${t("usageDailyCost", { cost: formatRunCost(day.costUsd) })}`;

    if (metric === "tokens") {
      return {
        key: day.date,
        label,
        shortLabel,
        value: day.totalTokens,
        formattedValue: tokens,
        subtitle: `${runs}${costSuffix}`,
        tooltipLines: [
          t("usageTooltipInput", { count: count(day.inputTokens) }),
          t("usageTooltipOutput", { count: count(day.outputTokens) }),
          t("usageTooltipCacheRead", { count: count(day.cacheReadTokens) }),
          t("usageTooltipCacheWrite", { count: count(day.cacheWriteTokens) }),
          t("usageTooltipTotal", { value: tokens }),
          `${runs}${costSuffix}`,
        ],
      };
    }

    if (metric === "cost") {
      return {
        key: day.date,
        label,
        shortLabel,
        value: day.costUsd ?? 0,
        formattedValue: costValue,
        subtitle: `${runs} · ${tokens}`,
        tooltipLines: [
          t("usageTooltipRuns", { value: runs }),
          t("usageTooltipTokens", { value: tokens }),
          t("usageTooltipCost", { cost: costValue }),
        ],
      };
    }

    if (metric === "duration") {
      return {
        key: day.date,
        label,
        shortLabel,
        value: day.durationMs,
        formattedValue: duration,
        subtitle: runs,
        tooltipLines: [
          t("usageTooltipRuns", { value: runs }),
          t("usageTooltipDuration", { duration }),
        ],
      };
    }

    return {
      key: day.date,
      label,
      shortLabel,
      value: day.runCount,
      formattedValue: runs,
      subtitle: `${tokens}${costSuffix}`,
      tooltipLines: [
        t("usageTooltipTokens", { value: tokens }),
        ...(day.costUsd === null ? [] : [t("usageTooltipCost", { cost: formatRunCost(day.costUsd) })]),
        t("usageTooltipRuns", { value: runs }),
      ],
    };
  });
}

function agentMetricValue(row: UsageByAgent, metric: UsageMetric): number {
  if (metric === "tokens") return row.totalTokens;
  if (metric === "cost") return row.costReportedRows === 0 ? 0 : (row.costUsd ?? 0);
  if (metric === "duration") return row.durationMs;
  return row.runCount;
}

export function UsagePage() {
  const api = useApi();
  const workspace = useWorkspace();
  const [range, setRange] = useState<UsageRange>("30d");
  const [scope, setScope] = useState<UsageScope>("issue");
  const summary = useQuery({
    ...usageSummaryQueryOptions(api, workspace.id, { range, scope }),
    placeholderData: keepPreviousData,
  });
  const data = summary.data;

  return (
    <section className="grid gap-5">
      <header className="flex flex-wrap items-end justify-between gap-3">
        <div className="grid max-w-prose gap-1">
          <h1 className="text-title font-semibold tracking-tight">{t("usage")}</h1>
          <p className="text-[13.5px] text-muted">{t("usageIntro")}</p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <SegmentedControl label={t("usageRange")} options={rangeOptions} value={range} onChange={setRange} />
          <SegmentedControl label={t("usageScope")} options={scopeOptions} value={scope} onChange={setScope} />
        </div>
      </header>
      <UsageQuotaSection />
      {scope === "my_chats" && (
        <p className="rounded-control border border-divider bg-surface-subtle/60 px-4 py-2.5 text-caption text-muted">
          {t("usageScopeMyChatsHint")}
        </p>
      )}
      <LoadFeedback queries={[summary]} />
      {data && data.totals.runCount === 0 && (
        <EmptyState icon={<BarChartIcon />} title={t("usageEmpty")} description={t("usageEmptyHint")} />
      )}
      {data && data.totals.runCount > 0 && (
        <div className={`grid gap-5 transition-opacity ${summary.isPlaceholderData ? "opacity-60" : ""}`}
          aria-busy={summary.isPlaceholderData || undefined}>
          <UsageStats summary={data} />
          <DailyTrend daily={dailySeries(data.daily, data.range)} />
          <AgentLeaderboard rows={data.byAgent} modelCount={data.byModel.length} />
          <ModelTable rows={data.byModel} />
        </div>
      )}
    </section>
  );
}

function StatCard({ label, value, caption, note }: {
  label: string;
  value: string;
  caption?: string;
  note?: string;
}) {
  return (
    <div className="grid content-start gap-1.5 rounded-panel border border-divider bg-surface p-5 shadow-(--shadow-card)">
      <dt className="text-caption font-medium text-muted">{label}</dt>
      <dd className="text-2xl leading-tight font-semibold tracking-tight text-ink tabular-nums">{value}</dd>
      {caption && <dd className="text-caption text-muted tabular-nums">{caption}</dd>}
      {note && <dd className="text-dense text-muted tabular-nums">{note}</dd>}
    </div>
  );
}

function UsageStats({ summary: { totals } }: { summary: UsageSummary }) {
  const partial = totals.costReportedRows > 0 && totals.costReportedRows < totals.costTotalRows;
  return (
    <dl className="grid gap-3.5 sm:grid-cols-2 xl:grid-cols-4">
      <StatCard
        label={t("usageReportedCost")}
        value={formatUsageCost(totals)}
        caption={partial
          ? t("usageCostPartialNote")
          : totals.costTotalRows > 0
            ? t("usageCostCoverage", { reported: count(totals.costReportedRows), total: count(totals.costTotalRows) })
            : undefined}
      />
      <StatCard
        label={t("usageTotalTokens")}
        value={count(totals.totalTokens)}
        caption={t("usageTokenBreakdown", {
          input: count(totals.inputTokens),
          output: count(totals.outputTokens),
        })}
        note={totals.cacheReadTokens > 0
          ? t("usageCacheReadHint", { count: count(totals.cacheReadTokens) })
          : undefined}
      />
      <StatCard
        label={t("usageTotalDuration")}
        value={formatUsageDuration(totals.durationMs)}
        caption={t("usageDurationRunsCaption", { count: count(totals.runCount) })}
      />
      <StatCard
        label={t("usageTotalRuns")}
        value={count(totals.runCount)}
        caption={t("usageRunBreakdown", {
          completed: count(totals.completedRuns),
          failed: count(totals.failedRuns),
          cancelled: count(totals.cancelledRuns),
        })}
      />
    </dl>
  );
}

function Card({ title, badge, meta, actions, children }: {
  title: string;
  badge?: string;
  meta?: ReactNode;
  actions?: ReactNode;
  children: ReactNode;
}) {
  return (
    <section aria-label={title} className="grid min-w-0 gap-3.5 rounded-panel border border-divider bg-surface p-4 shadow-(--shadow-card)">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex min-w-0 flex-wrap items-center gap-2">
          <h2 className="text-body font-semibold text-ink">{title}</h2>
          {badge && <Badge tone="neutral">{badge}</Badge>}
          {meta && <span className="text-caption text-muted tabular-nums">{meta}</span>}
        </div>
        {actions}
      </div>
      {children}
    </section>
  );
}

function DailyTrend({ daily }: { daily: readonly UsageDaily[] }) {
  const [metric, setMetric] = useState<UsageMetric>("tokens");
  return (
    <Card title={t("usageDailyTrend")} actions={
      <SegmentedControl size="sm" label={t("usageDailyMetric")} options={dailyMetricOptions} value={metric} onChange={setMetric} />
    }>
      <BarChart
        items={chartItems(daily, metric)}
        ariaLabel={t("usageDailyChart", { metric: dailyMetricLabels[metric] })}
        emptyLabel={t("usageDailyEmpty")}
        formatTick={value => formatAxisTick(metric, value)}
      />
    </Card>
  );
}

function ShareBar({ share }: { share: number }) {
  const clamped = Math.max(0, Math.min(1, share));
  return (
    <div aria-hidden="true" data-share-percent={Math.round(clamped * 100)}
      className="h-1.5 w-full overflow-hidden rounded-full bg-surface-subtle">
      <div className="h-full w-full origin-left rounded-full bg-chart/80 transition-transform duration-(--duration-sheet) ease-(--ease-out-quart) motion-reduce:transition-none"
        style={{ transform: `scaleX(${clamped > 0 ? Math.max(0.025, clamped) : 0})` }} />
    </div>
  );
}

function UsageTable({ columns, children, empty }: {
  columns: readonly { key: string; label: string; numeric?: boolean }[];
  children: ReactNode;
  empty: boolean;
}) {
  if (empty) return <p className="text-control text-muted">{t("usageNoRows")}</p>;
  return (
    <DataTable variant="flush" className="-mx-4 -mb-4">
      <TableHead>
        {columns.map(column => (
          <TableHeaderCell key={column.key} align={column.numeric ? "end" : "start"}>{column.label}</TableHeaderCell>
        ))}
      </TableHead>
      <TableBody>{children}</TableBody>
    </DataTable>
  );
}

const agentColumns = [
  { key: "agent", get label() { return t("usageColumnAgent"); } },
  { key: "total", get label() { return t("usageColumnTotal"); }, numeric: true },
  { key: "cost", get label() { return t("usageColumnCost"); }, numeric: true },
  { key: "duration", get label() { return t("usageColumnDuration"); }, numeric: true },
  { key: "runs", get label() { return t("usageColumnRuns"); }, numeric: true },
] as const;

function AgentLeaderboard({ rows, modelCount }: { rows: readonly UsageByAgent[]; modelCount: number }) {
  const { slug } = useWorkspace();
  const agents = useWorkspaceAgents();
  const [sortBy, setSortBy] = useState<UsageMetric>("tokens");
  const byId = new Map<string, Agent>(agents.data?.agents.map(agent => [agent.id, agent]));

  const sorted = [...rows].sort((a, b) => {
    const diff = agentMetricValue(b, sortBy) - agentMetricValue(a, sortBy);
    if (diff !== 0) return diff;
    return b.totalTokens - a.totalTokens || b.runCount - a.runCount;
  });
  const topValue = sorted.reduce((largest, row) => Math.max(largest, agentMetricValue(row, sortBy)), 0);

  return (
    <Card
      title={t("usageByAgent")}
      badge={t("usageLeaderboardBadge")}
      meta={`${t("usageActiveAgents")} ${count(rows.length)} · ${t("usageActiveModels", { count: count(modelCount) })}`}
      actions={
        <SegmentedControl size="sm" label={t("usageLeaderboardSort")} options={leaderboardSortOptions} value={sortBy} onChange={setSortBy} />
      }
    >
      <UsageTable columns={agentColumns} empty={!sorted.length}>
        {sorted.map(row => {
          const agent = byId.get(row.agentId);
          const name = agent?.name ?? t("usageUnknownAgent");
          const share = topValue > 0 ? agentMetricValue(row, sortBy) / topValue : 0;
          return (
            <TableRow key={row.agentId}>
              <TableHeaderCell scope="row" className="min-w-56">
                <div className="grid gap-1.5">
                  <div className="flex min-w-0 items-center gap-2.5">
                    <Avatar kind="agent" size="sm" name={name} avatar={agent?.avatar} seed={row.agentId} isChiefOfStaff={agent?.isChiefOfStaff} />
                    <div className="grid min-w-0 gap-0.5">
                      <span className="flex min-w-0 flex-wrap items-center gap-1.5">
                        {agent
                          ? <NavigationLink variant="title" href={paths.agent(slug, agent.id)} className="min-w-0 wrap-anywhere">{name}</NavigationLink>
                          : <span className="min-w-0 text-muted wrap-anywhere">{name}</span>}
                        {agent?.archivedAt && <Badge tone="neutral">{t("archived")}</Badge>}
                      </span>
                      {row.costMissingRuns > 0 && (
                        <span className="text-dense font-normal text-muted tabular-nums">
                          {t("usageMissingCostRuns", { count: count(row.costMissingRuns) })}
                        </span>
                      )}
                    </div>
                  </div>
                  <ShareBar share={share} />
                </div>
              </TableHeaderCell>
              <TableCell numeric className="font-medium">{count(row.totalTokens)}</TableCell>
              <TableCell numeric>{formatUsageCost(row)}</TableCell>
              <TableCell numeric>{formatUsageDuration(row.durationMs)}</TableCell>
              <TableCell numeric>
                <span className="block">{count(row.runCount)}</span>
                <span className="block text-caption text-muted">{t("usageAgentRunBreakdown", {
                  completed: count(row.completedRuns), failed: count(row.failedRuns),
                })}</span>
              </TableCell>
            </TableRow>
          );
        })}
      </UsageTable>
    </Card>
  );
}

const modelColumns = [
  { key: "model", get label() { return t("usageColumnModel"); } },
  { key: "runs", get label() { return t("usageColumnRuns"); }, numeric: true },
  { key: "input", get label() { return t("usageColumnInput"); }, numeric: true },
  { key: "output", get label() { return t("usageColumnOutput"); }, numeric: true },
  { key: "cache", get label() { return t("usageColumnCache"); }, numeric: true },
  { key: "total", get label() { return t("usageColumnTotal"); }, numeric: true },
  { key: "duration", get label() { return t("usageColumnDuration"); }, numeric: true },
  { key: "cost", get label() { return t("usageColumnCost"); }, numeric: true },
] as const;

function ModelTable({ rows }: { rows: readonly UsageByModel[] }) {
  const topTokens = rows.reduce((largest, row) => Math.max(largest, row.totalTokens), 0);
  return (
    <Card title={t("usageByModel")}>
      <UsageTable columns={modelColumns} empty={!rows.length}>
        {rows.map(row => {
          const share = topTokens > 0 ? row.totalTokens / topTokens : 0;
          return (
            <TableRow key={JSON.stringify([row.provider, row.model])}>
              <TableHeaderCell scope="row" className="min-w-44">
                <div className="grid gap-1.5">
                  <div>
                    <span className="block wrap-anywhere">{row.model || t("runUnknown")}</span>
                    <span className="block text-caption font-normal text-muted wrap-anywhere">{row.provider || t("runUnknown")}</span>
                  </div>
                  <ShareBar share={share} />
                </div>
              </TableHeaderCell>
              <TableCell numeric>{count(row.runCount)}</TableCell>
              <TableCell numeric>{count(row.inputTokens)}</TableCell>
              <TableCell numeric>{count(row.outputTokens)}</TableCell>
              <TableCell numeric>{count(row.cacheReadTokens)} / {count(row.cacheWriteTokens)}</TableCell>
              <TableCell numeric className="font-medium">{count(row.totalTokens)}</TableCell>
              <TableCell numeric>{formatUsageDuration(row.durationMs)}</TableCell>
              <TableCell numeric>{formatUsageCost(row)}</TableCell>
            </TableRow>
          );
        })}
      </UsageTable>
    </Card>
  );
}
