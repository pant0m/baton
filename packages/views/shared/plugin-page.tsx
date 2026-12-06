"use client";

import {
  ApiError, dashboardSummaryQueryOptions, issueTypesQueryOptions, issuesQueryOptions, labelsQueryOptions,
  mapSavedIssueFilters, membersQueryOptions, statusesQueryOptions,
  PluginBarValuesSchema, PluginNumberSchema, PluginRowsSchema, PluginTrendValuesSchema,
  publishedPluginPagesQueryOptions, validPluginLink, workKeys, type IssueAggregate, type PluginBlock, type PluginPage,
} from "@baton/core";
import {
  BarChart, Button, Callout, DataTable, Input, SortableTableHeaderCell, TableBody, TableCell,
  TableHead, TableRow, type TableSortDirection,
} from "@baton/ui";
import { useInfiniteQuery, useQuery } from "@tanstack/react-query";
import { useState, type ReactNode } from "react";
import ReactMarkdown from "react-markdown";
import { t, useLanguage } from "../i18n";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { useWorkspace } from "../platform/workspace-guard";
import { useWorkspaceAgents, useWorkspaceSquads } from "./actor-options";
import { LoadFeedback } from "./load-feedback";
import { issuePriorityLabel } from "./issue-priority";
import { statusKeyLabel, statusLabel } from "./status-label";
import { TrendChart } from "./trend-chart";

type DynamicBlock = Extract<PluginBlock, { source: unknown }>;
type Source = DynamicBlock["source"];
type BlockProps = { block: DynamicBlock; pluginId: string; projectId?: string };

function BlockError() {
  return <Callout tone="warning" role="alert">{t("pluginBlockLoadFailed")}</Callout>;
}
function NoData() {
  return <p className="text-control text-muted">{t("pluginPageNoData")}</p>;
}
function NumberValue({ value }: { value: number }) {
  const language = useLanguage();
  return <p className="text-title font-semibold tabular-nums">{value.toLocaleString(language)}</p>;
}
function Bars({ title, values }: { title: string; values: { label: string; value: number }[] }) {
  const language = useLanguage();
  return <BarChart ariaLabel={title} emptyLabel={t("pluginPageNoData")} items={values.map(({ label, value }, index) =>
    ({ key: String(index), label, value, formattedValue: value.toLocaleString(language) }))} />;
}

function IssueBars({ title, dimension, groups }: {
  title: string; dimension: string; groups: IssueAggregate["groups"];
}) {
  const api = useApi();
  const ws = useWorkspace();
  const statuses = useQuery({ ...statusesQueryOptions(api, ws.id), enabled: dimension === "status" });
  const types = useQuery({ ...issueTypesQueryOptions(api, ws.id), enabled: dimension === "type" });
  const labels = useQuery({ ...labelsQueryOptions(api, ws.id), enabled: dimension === "label" });
  const members = useQuery({ ...membersQueryOptions(api, ws.id), enabled: dimension === "assignee" });
  const agents = useWorkspaceAgents(dimension === "assignee");
  const squads = useWorkspaceSquads(dimension === "assignee");
  const names = new Map<string, string>();
  if (dimension === "status") {
    for (const item of statuses.data?.statuses ?? []) names.set(item.key, statusLabel(item));
  } else if (dimension === "type") {
    for (const item of types.data?.issueTypes ?? []) names.set(item.key, item.name);
  } else if (dimension === "label") {
    for (const item of labels.data?.labels ?? []) names.set(item.id, item.name);
  } else if (dimension === "assignee") {
    for (const member of members.data?.members ?? []) names.set(`member:${member.userId}`, member.name);
    for (const agent of agents.data?.agents ?? []) names.set(`agent:${agent.id}`, agent.name);
    for (const squad of squads.data?.squads ?? []) names.set(`squad:${squad.id}`, squad.name);
  }
  return <Bars title={title} values={groups.map(({ key, count }) => ({
    label: key ? names.get(key) ?? (dimension === "status" ? statusKeyLabel(key) : key) : t("pluginPageNoValue"),
    value: count,
  }))} />;
}

function StatsBlock({ block, projectId, source }: BlockProps & { source: Extract<Source, { kind: "issue_stats" }> }) {
  const api = useApi();
  const ws = useWorkspace();
  const input = { filters: source.filters, groupBy: source.group_by, projectId };
  const query = useQuery({
    queryKey: workKeys.issueAggregate(ws.id, input),
    queryFn: ({ signal }) => api.aggregateIssues(input, { workspaceId: ws.id, signal }),
    refetchInterval: 30_000, retry: false,
  });
  if (query.isError) return <BlockError />;
  if (!query.data) return <LoadFeedback queries={[]} pending />;
  if (block.type === "number") return <NumberValue value={query.data.total} />;
  return <IssueBars title={block.title} dimension={source.group_by ?? ""} groups={query.data.groups} />;
}

const metrics = { run_count: "runCount", total_tokens: "totalTokens", cost_usd: "costUsd", duration_ms: "durationMs" } as const;
function UsageBlock({ block, projectId, source }: BlockProps & { source: Extract<Source, { kind: "usage" }> }) {
  const api = useApi();
  const ws = useWorkspace();
  const query = useQuery({ ...dashboardSummaryQueryOptions(api, ws.id, { range: source.range, projectId }), retry: false });
  if (query.isError) return <BlockError />;
  if (!query.data) return <LoadFeedback queries={[]} pending />;
  const metric = metrics[source.metric];
  if (block.type === "number") return <NumberValue value={query.data.totals[metric]} />;
  if (!query.data.daily.length) return <NoData />;
  return <TrendChart label={block.title} points={query.data.daily.map(day => ({ date: day.date, value: day[metric] }))} />;
}

type Row = Record<string, unknown>;
const cellText = (value: unknown) => value == null ? "" : typeof value === "object" ? JSON.stringify(value) : String(value);

function RowsTable({ title, rows, hasMore, onMore, loading }: {
  title: string; rows: Row[]; hasMore?: boolean; onMore?: () => void; loading?: boolean;
}) {
  const [filter, setFilter] = useState("");
  const [limit, setLimit] = useState(50);
  const [sort, setSort] = useState<{ column: string; direction: TableSortDirection }>();
  const language = useLanguage();
  const columns = [...new Set(rows.flatMap(Object.keys))].slice(0, 12);
  const term = filter.trim().toLocaleLowerCase(language);
  const filtered = rows.filter(row => !term || columns.some(col => cellText(row[col]).toLocaleLowerCase(language).includes(term)));
  if (sort) {
    filtered.sort((a, b) => cellText(a[sort.column]).localeCompare(cellText(b[sort.column]), language, { numeric: true }) *
      (sort.direction === "ascending" ? 1 : -1));
  }
  return <div className="grid min-w-0 gap-2">
    <Input type="search" aria-label={t("pluginPageFilter")} placeholder={t("pluginPageFilter")} value={filter}
      onChange={event => { setFilter(event.currentTarget.value); setLimit(50); }} />
    {filtered.length > 0 ? <DataTable density="compact" aria-label={title}>
      <TableHead>{columns.map(column => <SortableTableHeaderCell key={column}
        direction={sort?.column === column ? sort.direction : undefined}
        onSort={() => setSort({ column, direction: sort?.column === column && sort.direction === "ascending" ? "descending" : "ascending" })}>
        {column}
      </SortableTableHeaderCell>)}</TableHead>
      <TableBody>{filtered.slice(0, limit).map((row, index) => <TableRow key={index}>{columns.map(col =>
        <TableCell key={col} numeric={typeof row[col] === "number"}>{cellText(row[col])}</TableCell>)}</TableRow>)}</TableBody>
    </DataTable> : <NoData />}
    {(hasMore || filtered.length > limit) && <Button size="sm" variant="secondary" loading={loading} onClick={() => {
      if (filtered.length <= limit && hasMore) onMore?.();
      setLimit(current => current + 50);
    }}>{t("pluginPageMore")}</Button>}
  </div>;
}

function IssuesTable({ title, source, projectId }: { title: string; source: Extract<Source, { kind: "issues" }>; projectId?: string }) {
  const api = useApi();
  const ws = useWorkspace();
  const saved = source.filters;
  const filters = saved ? mapSavedIssueFilters(saved) : {};
  const sort = saved?.sort_by ?? "updated";
  const query = useInfiniteQuery({
    ...issuesQueryOptions(api, ws.id, {
      ...filters, ...(projectId ? { projectId, projectIds: undefined } : {}),
      includeSubtasks: saved?.include_subtasks, limit: 50,
      ...(sort === "position" ? { sort } : { sort, order: saved?.sort_dir }),
    }), retry: false
  });
  if (query.isError) return <BlockError />;
  if (!query.data) return <LoadFeedback queries={[]} pending />;
  const rows = query.data.pages.flatMap(page => page.issues.map(issue => ({
    [t("pluginColumnId")]: issue.identifier, [t("issueTitle")]: issue.title,
    [t("pluginColumnStatus")]: statusKeyLabel(issue.statusKey), [t("pluginColumnPriority")]: issuePriorityLabel(issue.priority),
  })));
  return <RowsTable title={title} rows={rows} hasMore={query.hasNextPage} loading={query.isFetchingNextPage}
    onMore={() => { void query.fetchNextPage(); }} />;
}

function StoredBlock({ block, pluginId, projectId, dataKey }: BlockProps & { dataKey: string }) {
  const api = useApi();
  const ws = useWorkspace();
  const query = useQuery({
    queryKey: workKeys.pluginData(ws.id, pluginId, dataKey, projectId),
    queryFn: ({ signal }) => api.getPluginData(pluginId, dataKey, projectId, { workspaceId: ws.id, signal }),
    retry: false, refetchInterval: 30_000,
  });
  // A key the plugin has not written yet is empty, not broken.
  if (query.error instanceof ApiError && query.error.status === 404) return <NoData />;
  if (query.isError) return <BlockError />;
  if (!query.data) return <LoadFeedback queries={[]} pending />;
  const value = query.data.value;
  switch (block.type) {
    case "number": {
      const result = PluginNumberSchema.safeParse(value);
      return result.success ? <NumberValue value={result.data.value} /> : <BlockError />;
    }
    case "table": {
      const result = PluginRowsSchema.safeParse(value);
      return result.success ? <RowsTable title={block.title} rows={result.data} /> : <BlockError />;
    }
    case "bar": {
      const result = PluginBarValuesSchema.safeParse(value);
      return result.success ? <Bars title={block.title} values={result.data} /> : <BlockError />;
    }
    case "trend": {
      const result = PluginTrendValuesSchema.safeParse(value);
      if (!result.success) return <BlockError />;
      if (!result.data.length) return <NoData />;
      return <TrendChart label={block.title} points={result.data.sort((a, b) => a.date.localeCompare(b.date))} />;
    }
  }
}

function PageLink({ href, slug, children }: { href: string; slug: string; children: ReactNode }) {
  if (!validPluginLink(href)) return <>{children}</>;
  return href.startsWith("/")
    ? <NavigationLink href={`/${encodeURIComponent(slug)}${href}`}>{children}</NavigationLink>
    : <a href={href} className="text-action underline" rel="noopener noreferrer" target="_blank">{children}</a>;
}

function BlockContent({ block, pluginId, projectId }: { block: PluginBlock; pluginId: string; projectId?: string }) {
  const { slug } = useWorkspace();
  if (block.type === "unknown") return <p className="text-control text-muted">{t("pluginBlockUnsupported")}</p>;
  if (block.type === "link") return <PageLink href={block.href} slug={slug}>{block.title}</PageLink>;
  if (block.type === "text") return <div className="prose-baton text-body">
    <ReactMarkdown skipHtml allowedElements={["p", "strong", "em", "a", "ul", "ol", "li", "code", "pre", "blockquote", "h1", "h2", "h3", "h4", "br", "hr"]}
      components={{ a: ({ href, children }) => <PageLink href={href ?? ""} slug={slug}>{children}</PageLink> }}>
      {block.markdown}
    </ReactMarkdown>
  </div>;
  const props = { block, pluginId, projectId };
  switch (block.source.kind) {
    case "issue_stats": return <StatsBlock {...props} source={block.source} />;
    case "issues": return <IssuesTable title={block.title} source={block.source} projectId={projectId} />;
    case "usage": return <UsageBlock {...props} source={block.source} />;
    case "plugin_data": return <StoredBlock {...props} dataKey={block.source.key} />;
  }
}

const rowColumns = ["", "", "md:grid-cols-2", "md:grid-cols-3"];
export function PluginPageContent({ page, pluginId, projectId }: { page: PluginPage; pluginId: string; projectId?: string }) {
  useLanguage();
  return <div className="grid min-w-0 gap-6">
    {page.rows.map((blocks, row) => <div key={row} className={`grid min-w-0 gap-5 ${rowColumns[blocks.length]}`}>
      {blocks.map((block, col) => <section key={col} className="grid min-w-0 content-start gap-2">
        {"title" in block && block.type !== "link" && block.title && <h2 className="text-heading font-medium">{block.title}</h2>}
        <BlockContent block={block} pluginId={pluginId} projectId={projectId} />
      </section>)}
    </div>)}
  </div>;
}

export function PluginPageRoute({ pluginId, pageId, projectId }: { pluginId: string; pageId: string; projectId?: string }) {
  useLanguage();
  const api = useApi();
  const ws = useWorkspace();
  const guest = ws.role === "guest";
  const query = useQuery({ ...publishedPluginPagesQueryOptions(api, ws.id), enabled: !guest, retry: false });
  if (!guest && query.isPending) return <LoadFeedback queries={[]} pending />;
  if (!guest && query.isError) return <LoadFeedback queries={[query]} />;
  const page = query.data?.plugins.find(plugin => plugin.id === pluginId)?.ui.pages.find(p =>
    p.id === pageId && p.mount === (projectId ? "project" : "workspace"));
  if (guest || !page) return <Callout tone="info">{t("pluginPageUnavailable")}</Callout>;
  return <section className="grid min-w-0 gap-5">
    {!projectId && <h1 className="text-title font-semibold">{page.title}</h1>}
    <PluginPageContent key={`${pluginId}/${pageId}/${projectId ?? ""}`} page={page} pluginId={pluginId} projectId={projectId} />
  </section>;
}
