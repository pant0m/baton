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

type DailyMetric = "tokens" | "runs";

const rangeOptions = [
  { value: "7d", label: t("usageRange7d") },
  { value: "30d", label: t("usageRange30d") },
  { value: "all", label: t("usageRangeAll") },
] as const satisfies readonly { value: UsageRange; label: string }[];
const scopeOptions = [
  { value: "issue", label: t("usageScopeIssue") },
  { value: "my_chats", label: t("usageScopeMyChats") },
] as const satisfies readonly { value: UsageScope; label: string }[];
const metricOptions = [
  { value: "tokens", label: t("usageDailyTokens") },
  { value: "runs", label: t("usageDailyRuns") },
] as const satisfies readonly { value: DailyMetric; label: string }[];
const rangeDays: Partial<Record<UsageRange, number>> = { "7d": 7, "30d": 30 };

const dayMs = 86_400_000;

export function formatUsageCost({ costUsd, costReportedRows, costTotalRows }: {
  costUsd: number | null; costReportedRows: number; costTotalRows: number;
}) {
  return formatReportedCost(costReportedRows === 0 ? null : costUsd, costReportedRows < costTotalRows);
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
    return byDate.get(date) ?? { date, runCount: 0, totalTokens: 0, costUsd: null };
  });
}

function chartItems(daily: readonly UsageDaily[], metric: DailyMetric): BarChartItem[] {
  return daily.map(day => {
    const time = new Date(`${day.date}T00:00:00Z`);
    const tokens = t("usageDailyTokensValue", { count: count(day.totalTokens) });
    const runs = t("usageDailyRunsValue", { count: count(day.runCount) });
    const cost = day.costUsd === null ? "" : ` · ${t("usageDailyCost", { cost: formatRunCost(day.costUsd) })}`;
    return {
      key: day.date,
      label: formatUtcMonthDay(time),
      shortLabel: formatUtcShortDate(time),
      value: metric === "tokens" ? day.totalTokens : day.runCount,
      formattedValue: metric === "tokens" ? tokens : runs,
      subtitle: `${metric === "tokens" ? runs : tokens}${cost}`,
    };
  });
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
          <ModelTable rows={data.byModel} />
          <AgentTable rows={data.byAgent} />
        </div>
      )}
    </section>
  );
}

function StatCard({ label, value, caption }: { label: string; value: string; caption?: string }) {
  return (
    <div className="grid content-start gap-1.5 rounded-panel border border-divider bg-surface p-4 shadow-(--shadow-card)">
      <dt className="text-caption font-medium text-muted">{label}</dt>
      <dd className="text-heading font-semibold tracking-tight text-ink tabular-nums">{value}</dd>
      {caption && <dd className="text-caption text-muted tabular-nums">{caption}</dd>}
    </div>
  );
}

function UsageStats({ summary: { totals, byAgent, byModel } }: { summary: UsageSummary }) {
  const partial = totals.costReportedRows > 0 && totals.costReportedRows < totals.costTotalRows;
  return (
    <dl className="grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
      <StatCard label={t("usageTotalRuns")} value={count(totals.runCount)} caption={t("usageRunBreakdown", {
        completed: count(totals.completedRuns), failed: count(totals.failedRuns), cancelled: count(totals.cancelledRuns),
      })} />
      <StatCard label={t("usageTotalTokens")} value={count(totals.totalTokens)} caption={t("usageTokenBreakdown", {
        input: count(totals.inputTokens), output: count(totals.outputTokens),
      })} />
      <StatCard label={t("usageReportedCost")} value={formatUsageCost(totals)}
        caption={partial ? t("usageCostPartialNote") : totals.costTotalRows > 0
          ? t("usageCostCoverage", { reported: count(totals.costReportedRows), total: count(totals.costTotalRows) })
          : undefined} />
      <StatCard label={t("usageActiveAgents")} value={count(byAgent.length)}
        caption={t("usageActiveModels", { count: count(byModel.length) })} />
    </dl>
  );
}

function Card({ title, actions, children }: { title: string; actions?: ReactNode; children: ReactNode }) {
  return (
    <section aria-label={title} className="grid min-w-0 gap-3.5 rounded-panel border border-divider bg-surface p-4 shadow-(--shadow-card)">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <h2 className="text-body font-semibold text-ink">{title}</h2>
        {actions}
      </div>
      {children}
    </section>
  );
}

function DailyTrend({ daily }: { daily: readonly UsageDaily[] }) {
  const [metric, setMetric] = useState<DailyMetric>("tokens");
  const metricLabel = t(metric === "tokens" ? "usageDailyTokens" : "usageDailyRuns");
  return (
    <Card title={t("usageDailyTrend")} actions={
      <SegmentedControl size="sm" label={t("usageDailyMetric")} options={metricOptions} value={metric} onChange={setMetric} />
    }>
      <BarChart items={chartItems(daily, metric)} ariaLabel={t("usageDailyChart", { metric: metricLabel })}
        emptyLabel={t("usageDailyEmpty")} />
    </Card>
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

const modelColumns = [
  { key: "model", label: t("usageColumnModel") },
  { key: "runs", label: t("usageColumnRuns"), numeric: true },
  { key: "input", label: t("usageColumnInput"), numeric: true },
  { key: "output", label: t("usageColumnOutput"), numeric: true },
  { key: "cache", label: t("usageColumnCache"), numeric: true },
  { key: "total", label: t("usageColumnTotal"), numeric: true },
  { key: "cost", label: t("usageColumnCost"), numeric: true },
] as const;

function ModelTable({ rows }: { rows: readonly UsageByModel[] }) {
  return (
    <Card title={t("usageByModel")}>
      <UsageTable columns={modelColumns} empty={!rows.length}>
        {rows.map(row => (
          <TableRow key={JSON.stringify([row.provider, row.model])}>
            <TableHeaderCell scope="row">
              <span className="block wrap-anywhere">{row.model || t("runUnknown")}</span>
              <span className="block text-caption font-normal text-muted wrap-anywhere">{row.provider || t("runUnknown")}</span>
            </TableHeaderCell>
            <TableCell numeric>{count(row.runCount)}</TableCell>
            <TableCell numeric>{count(row.inputTokens)}</TableCell>
            <TableCell numeric>{count(row.outputTokens)}</TableCell>
            <TableCell numeric>{count(row.cacheReadTokens)} / {count(row.cacheWriteTokens)}</TableCell>
            <TableCell numeric className="font-medium">{count(row.totalTokens)}</TableCell>
            <TableCell numeric>{formatUsageCost(row)}</TableCell>
          </TableRow>
        ))}
      </UsageTable>
    </Card>
  );
}

const agentColumns = [
  { key: "agent", label: t("usageColumnAgent") },
  { key: "runs", label: t("usageColumnRuns"), numeric: true },
  { key: "total", label: t("usageColumnTotal"), numeric: true },
  { key: "cost", label: t("usageColumnCost"), numeric: true },
] as const;

function AgentTable({ rows }: { rows: readonly UsageByAgent[] }) {
  const { slug } = useWorkspace();
  const agents = useWorkspaceAgents();
  const byId = new Map<string, Agent>(agents.data?.agents.map(agent => [agent.id, agent]));
  return (
    <Card title={t("usageByAgent")}>
      <UsageTable columns={agentColumns} empty={!rows.length}>
        {rows.map(row => {
          const agent = byId.get(row.agentId);
          const name = agent?.name ?? t("usageUnknownAgent");
          return (
            <TableRow key={row.agentId}>
              <TableHeaderCell scope="row">
                <span className="flex min-w-0 items-center gap-2">
                  <Avatar kind="agent" size="xs" name={name} avatar={agent?.avatar} seed={row.agentId} isChiefOfStaff={agent?.isChiefOfStaff} />
                  {agent
                    ? <NavigationLink variant="title" href={paths.agent(slug, agent.id)} className="min-w-0 wrap-anywhere">{name}</NavigationLink>
                    : <span className="min-w-0 text-muted wrap-anywhere">{name}</span>}
                  {agent?.archivedAt && <Badge tone="neutral">{t("agentArchived")}</Badge>}
                </span>
              </TableHeaderCell>
              <TableCell numeric>
                <span className="block">{count(row.runCount)}</span>
                <span className="block text-caption text-muted">{t("usageAgentRunBreakdown", {
                  completed: count(row.completedRuns), failed: count(row.failedRuns),
                })}</span>
              </TableCell>
              <TableCell numeric className="font-medium">{count(row.totalTokens)}</TableCell>
              <TableCell numeric>{formatUsageCost(row)}</TableCell>
            </TableRow>
          );
        })}
      </UsageTable>
    </Card>
  );
}
