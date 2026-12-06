"use client";

import {
  dashboardSummaryQueryOptions, issueTypesQueryOptions, issuesQueryOptions, labelsQueryOptions,
  mapSavedIssueFilters, membersQueryOptions, statusesQueryOptions,
  PluginBarValuesSchema, PluginNumberSchema, PluginRowsSchema, PluginTrendValuesSchema,
  pluginText, publishedPluginPagesQueryOptions, validPluginLink, workKeys,
  type IssueAggregate, type PluginBlock, type PluginPage,
} from "@baton/core";
import {
  BarChart, Button, Callout, DataTable, Input, SortableTableHeaderCell, TableBody, TableCell,
  TableHead, TableRow, type TableSortDirection,
} from "@baton/ui";
import { useInfiniteQuery, useQuery } from "@tanstack/react-query";
import { useState, type ReactNode } from "react";
import ReactMarkdown from "react-markdown";
import { t, useLanguage, type MessageKey } from "../i18n";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { useWorkspace } from "../platform/workspace-guard";
import { useWorkspaceAgents, useWorkspaceSquads } from "./actor-options";
import { LoadFeedback } from "./load-feedback";
import { issuePriorityLabel, issuePriorityRank } from "./issue-priority";
import { RankedCell, cellText, pluginTableColumns, sortPluginRows, type PluginRow, type PluginTableColumn } from "./plugin-table";
import { statusKeyLabel, statusLabel } from "./status-label";
import { TrendChart } from "./trend-chart";

type DynamicBlock = Extract<PluginBlock, { source: unknown }>;
type Source = DynamicBlock["source"];
type BlockProps = { block: DynamicBlock; pluginId: string; projectId?: string };

function BlockError({ message = "pluginBlockLoadFailed" }: { message?: MessageKey }) {
  return <Callout tone="warning" role="alert">{t(message)}</Callout>;
}
const shapeHints = {
  number: "pluginBlockShapeNumber", table: "pluginBlockShapeRows", bar: "pluginBlockShapeBars", trend: "pluginBlockShapeTrend",
} as const satisfies Record<DynamicBlock["type"], MessageKey>;
function NoData() {
  return <p className="text-control text-muted">{t("pluginPageNoData")}</p>;
}
function NumberValue({ value }: { value: number }) {
  const language = useLanguage();
  return <p className="text-title font-semibold tabular-nums">{value.toLocaleString(language)}</p>;
}
function Bars({ title, values }: { title: string; values: { label: string; value: number }[] }) {
  const language = useLanguage();
  const format = (value: number) => value.toLocaleString(language, { maximumFractionDigits: 2 });
  return <BarChart ariaLabel={title} emptyLabel={t("pluginPageNoData")} showValues formatTick={format}
    items={values.map(({ label, value }, index) => ({ key: String(index), label, value, formattedValue: format(value) }))} />;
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
  // Status and type bars follow their defined order; other dimensions keep the server's order.
  const order = new Map<string, number>();
  if (dimension === "status") {
    for (const item of statuses.data?.statuses ?? []) {
      names.set(item.key, statusLabel(item));
      order.set(item.key, order.size);
    }
  } else if (dimension === "type") {
    for (const item of types.data?.issueTypes ?? []) {
      names.set(item.key, item.name);
      order.set(item.key, order.size);
    }
  } else if (dimension === "label") {
    for (const item of labels.data?.labels ?? []) names.set(item.id, item.name);
  } else if (dimension === "assignee") {
    for (const member of members.data?.members ?? []) names.set(`member:${member.userId}`, member.name);
    for (const agent of agents.data?.agents ?? []) names.set(`agent:${agent.id}`, agent.name);
    for (const squad of squads.data?.squads ?? []) names.set(`squad:${squad.id}`, squad.name);
  }
  const ranked = order.size ? [...groups].sort((a, b) => (order.get(a.key) ?? order.size) - (order.get(b.key) ?? order.size)) : groups;
  return <Bars title={title} values={ranked.map(({ key, count }) => ({
    label: key ? names.get(key) ?? (dimension === "status" ? statusKeyLabel(key) : key) : t("pluginPageNoValue"),
    value: count,
  }))} />;
}

type MarkdownNode = { type: string; value?: string; children?: MarkdownNode[] };
const openingTag = /^<(script|style)\b[^>]*>$/iu;
const closingTag = /^<\/(script|style)\s*>$/iu;

// skipHtml removes tags but keeps the text between them; inline script and style bodies are not page content.
function dropScriptAndStyleText() {
  const visit = (node: MarkdownNode) => {
    if (!node.children) return;
    const kept: MarkdownNode[] = [];
    let open: string | undefined;
    for (const child of node.children) {
      const html = child.type === "html" ? child.value?.trim() ?? "" : "";
      if (open) {
        if (closingTag.exec(html)?.[1]?.toLowerCase() === open) open = undefined;
        continue;
      }
      const tag = openingTag.exec(html)?.[1]?.toLowerCase();
      if (tag) {
        open = tag;
        continue;
      }
      visit(child);
      kept.push(child);
    }
    node.children = kept;
  };
  return visit;
}

function StatsBlock({ block, projectId, source }: BlockProps & { source: Extract<Source, { kind: "issue_stats" }> }) {
  const api = useApi();
  const ws = useWorkspace();
  const language = useLanguage();
  const input = { filters: source.filters, groupBy: source.group_by, projectId };
  const query = useQuery({
    queryKey: workKeys.issueAggregate(ws.id, input),
    queryFn: ({ signal }) => api.aggregateIssues(input, { workspaceId: ws.id, signal }),
    refetchInterval: 30_000, retry: false,
  });
  if (query.isError) return <BlockError />;
  if (!query.data) return <LoadFeedback queries={[]} pending />;
  if (block.type === "number") return <NumberValue value={query.data.total} />;
  return <IssueBars title={pluginText(block.title, language)} dimension={source.group_by ?? ""} groups={query.data.groups} />;
}

const metrics = { run_count: "runCount", total_tokens: "totalTokens", cost_usd: "costUsd", duration_ms: "durationMs" } as const;
function UsageBlock({ block, projectId, source }: BlockProps & { source: Extract<Source, { kind: "usage" }> }) {
  const api = useApi();
  const ws = useWorkspace();
  const language = useLanguage();
  const query = useQuery({ ...dashboardSummaryQueryOptions(api, ws.id, { range: source.range, projectId }), retry: false });
  if (query.isError) return <BlockError />;
  if (!query.data) return <LoadFeedback queries={[]} pending />;
  const metric = metrics[source.metric];
  if (block.type === "number") return <NumberValue value={query.data.totals[metric]} />;
  if (!query.data.daily.length) return <NoData />;
  return <TrendChart label={pluginText(block.title, language)} points={query.data.daily.map(day => ({ date: day.date, value: day[metric] }))} />;
}

function RowsTable({ title, rows, columns, hasMore, onMore, loading }: {
  title: string; rows: PluginRow[]; columns: PluginTableColumn[]; hasMore?: boolean; onMore?: () => void; loading?: boolean;
}) {
  const [filter, setFilter] = useState("");
  const [limit, setLimit] = useState(50);
  const [sort, setSort] = useState<{ column: string; direction: TableSortDirection }>();
  const language = useLanguage();
  const term = filter.trim().toLocaleLowerCase(language);
  const matching = rows.filter(row => !term || columns.some(col => cellText(row[col.key]).toLocaleLowerCase(language).includes(term)));
  const filtered = sort ? sortPluginRows(matching, sort.column, sort.direction, language) : matching;
  return <div className="grid min-w-0 gap-2">
    <Input type="search" aria-label={t("pluginPageFilter")} placeholder={t("pluginPageFilter")} value={filter}
      onChange={event => { setFilter(event.currentTarget.value); setLimit(50); }} />
    {filtered.length > 0 ? <div data-plugin-table-scroll="" className="min-w-0 max-w-full overflow-x-auto">
      <DataTable density="compact" aria-label={title}>
        <TableHead>{columns.map(({ key, label }) => <SortableTableHeaderCell key={key}
          direction={sort?.column === key ? sort.direction : undefined}
          onSort={() => setSort({ column: key, direction: sort?.column === key && sort.direction === "ascending" ? "descending" : "ascending" })}>
          {label}
        </SortableTableHeaderCell>)}</TableHead>
        <TableBody>{filtered.slice(0, limit).map((row, index) => <TableRow key={index}>{columns.map(({ key }) =>
          <TableCell key={key} numeric={typeof row[key] === "number"}>{cellText(row[key])}</TableCell>)}</TableRow>)}</TableBody>
      </DataTable>
    </div> : <NoData />}
    {(hasMore || filtered.length > limit) && <Button size="sm" variant="secondary" loading={loading} onClick={() => {
      if (filtered.length <= limit && hasMore) onMore?.();
      setLimit(current => current + 50);
    }}>{t("pluginPageMore")}</Button>}
  </div>;
}

function IssuesTable({ title, source, projectId }: { title: string; source: Extract<Source, { kind: "issues" }>; projectId?: string }) {
  const api = useApi();
  const ws = useWorkspace();
  const statuses = useQuery(statusesQueryOptions(api, ws.id));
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
  const statusList = statuses.data?.statuses ?? [];
  const columns = [
    { key: "id", label: t("pluginColumnId") }, { key: "title", label: t("issueTitle") },
    { key: "status", label: t("pluginColumnStatus") }, { key: "priority", label: t("pluginColumnPriority") },
  ];
  const rows = query.data.pages.flatMap(page => page.issues.map(issue => {
    const status = statusList.findIndex(item => item.key === issue.statusKey);
    return {
      id: issue.identifier, title: issue.title,
      status: new RankedCell(status < 0 ? statusKeyLabel(issue.statusKey) : statusLabel(statusList[status]!), status < 0 ? statusList.length : status),
      priority: new RankedCell(issuePriorityLabel(issue.priority), issuePriorityRank[issue.priority]),
    };
  }));
  return <RowsTable title={title} rows={rows} columns={columns} hasMore={query.hasNextPage} loading={query.isFetchingNextPage}
    onMore={() => { void query.fetchNextPage(); }} />;
}

function StoredBlock({ block, pluginId, projectId, dataKey }: BlockProps & { dataKey: string }) {
  const api = useApi();
  const ws = useWorkspace();
  const language = useLanguage();
  const query = useQuery({
    queryKey: workKeys.pluginData(ws.id, pluginId, dataKey, projectId),
    queryFn: ({ signal }) => api.getPluginData(pluginId, dataKey, projectId, { workspaceId: ws.id, signal }),
    retry: false, refetchInterval: 30_000,
  });
  if (query.isError) return <BlockError />;
  if (!query.data) return <LoadFeedback queries={[]} pending />;
  const value = query.data.value;
  if (value === null) return <NoData />;
  const title = pluginText(block.title, language);
  const shapeError = <BlockError message={shapeHints[block.type]} />;
  switch (block.type) {
    case "number": {
      const result = PluginNumberSchema.safeParse(value);
      return result.success ? <NumberValue value={result.data.value} /> : shapeError;
    }
    case "table": {
      const result = PluginRowsSchema.safeParse(value);
      return result.success
        ? <RowsTable title={title} rows={result.data} columns={pluginTableColumns(result.data, block.columns, language)} />
        : shapeError;
    }
    case "bar": {
      const result = PluginBarValuesSchema.safeParse(value);
      return result.success ? <Bars title={title} values={result.data} /> : shapeError;
    }
    case "trend": {
      const result = PluginTrendValuesSchema.safeParse(value);
      if (!result.success) return shapeError;
      if (!result.data.length) return <NoData />;
      return <TrendChart label={title} points={result.data.sort((a, b) => a.date.localeCompare(b.date))} />;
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
  const language = useLanguage();
  if (block.type === "unknown") return <p className="text-control text-muted">{t("pluginBlockUnsupported")}</p>;
  if (block.type === "link") return <PageLink href={block.href} slug={slug}>{pluginText(block.title, language)}</PageLink>;
  if (block.type === "text") return <div className="prose-baton min-w-0 text-body wrap-anywhere">
    <ReactMarkdown skipHtml remarkPlugins={[dropScriptAndStyleText]}
      allowedElements={["p", "strong", "em", "a", "ul", "ol", "li", "code", "pre", "blockquote", "h1", "h2", "h3", "h4", "br", "hr"]}
      components={{ a: ({ href, children }) => <PageLink href={href ?? ""} slug={slug}>{children}</PageLink> }}>
      {pluginText(block.markdown, language)}
    </ReactMarkdown>
  </div>;
  const props = { block, pluginId, projectId };
  switch (block.source.kind) {
    case "issue_stats": return <StatsBlock {...props} source={block.source} />;
    case "issues": return <IssuesTable title={pluginText(block.title, language)} source={block.source} projectId={projectId} />;
    case "usage": return <UsageBlock {...props} source={block.source} />;
    case "plugin_data": return <StoredBlock {...props} dataKey={block.source.key} />;
  }
}

const rowColumns = ["", "", "md:grid-cols-2", "md:grid-cols-3"];
export function PluginPageContent({ page, pluginId, projectId }: { page: PluginPage; pluginId: string; projectId?: string }) {
  const language = useLanguage();
  return <div className="grid min-w-0 gap-6">
    {page.rows.map((blocks, row) => <div key={row} className={`grid min-w-0 gap-5 ${rowColumns[blocks.length]}`}>
      {blocks.map((block, col) => <section key={col} className="grid min-w-0 content-start gap-2">
        {"title" in block && block.type !== "link" && block.title && <h2 className="text-heading font-medium">{pluginText(block.title, language)}</h2>}
        <BlockContent block={block} pluginId={pluginId} projectId={projectId} />
      </section>)}
    </div>)}
  </div>;
}

export function PluginPageRoute({ pluginId, pageId, projectId }: { pluginId: string; pageId: string; projectId?: string }) {
  const language = useLanguage();
  const api = useApi();
  const ws = useWorkspace();
  const guest = ws.role === "guest";
  const query = useQuery({ ...publishedPluginPagesQueryOptions(api, ws.id), enabled: !guest, retry: false });
  const page = query.data?.plugins.find(plugin => plugin.id === pluginId)?.ui.pages.find(p =>
    p.id === pageId && p.mount === (projectId ? "project" : "workspace"));
  const title = page ? pluginText(page.title, language) : undefined;
  // Project tabs keep the project's document title.
  const documentTitle = !projectId && <title>{`${title ?? t("pluginExtensions")} | ${t("appName")}`}</title>;
  if (!guest && query.isPending) return <>{documentTitle}<LoadFeedback queries={[]} pending /></>;
  if (!guest && query.isError) return <>{documentTitle}<LoadFeedback queries={[query]} /></>;
  if (guest || !page) return <>{documentTitle}<Callout tone="info">{t("pluginPageUnavailable")}</Callout></>;
  return <section className="grid min-w-0 gap-5">
    {documentTitle}
    {!projectId && <h1 className="text-title font-semibold">{title}</h1>}
    <PluginPageContent key={`${pluginId}/${pageId}/${projectId ?? ""}`} page={page} pluginId={pluginId} projectId={projectId} />
  </section>;
}
