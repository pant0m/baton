"use client";

import {
  boardColumnQueryOptions,
  paths,
  type Agent,
  type BoardColumnFilters,
  type Issue,
  type IssueProperty,
  type Member,
  type ProjectListItem,
  type Status,
} from "@baton/core";
import {
  Avatar, Badge, Button, Checkbox, DataTable, Icon, Input, Menu, TableBody, TableCell, TableHead, TableHeaderCell,
  TableRow,
} from "@baton/ui";
import { useInfiniteQuery, useQueryClient, type InfiniteData } from "@tanstack/react-query";
import { useMemo, useRef, useState, useSyncExternalStore } from "react";
import { formatCalendarDate, formatRelativeTime, t, type MessageKey } from "../i18n";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { useWorkspace } from "../platform/workspace-guard";
import { findById, findMember } from "../shared/actor-directory";
import { LoadFeedback } from "../shared/load-feedback";
import { actorLabel } from "./issue-display";
import { priorityTones } from "./issue-card";
import { useIssueMenuTrigger } from "./issue-context-menu-trigger";
import { useIssueBatchSelection } from "./issue-list";
import { useOptionalIssuePeek } from "./issue-peek-context";
import { issuePriorityLabel } from "../shared/issue-priority";
import { issuePropertyDisplay } from "./issue-property-values";

type TableColumnKey = "identifier" | "title" | "status" | "priority" | "assignee" | "project" | "dueDate" | "updatedAt";
type SortColumn = "number" | "title" | "status" | "priority" | "dueDate" | "updatedAt";

const ALL_COLUMNS: readonly { key: TableColumnKey; label: MessageKey; sortable?: SortColumn }[] = [
  { key: "identifier", label: "issueTableColIdentifier", sortable: "number" },
  { key: "title", label: "issueTableColTitle", sortable: "title" },
  { key: "status", label: "issueTableColStatus", sortable: "status" },
  { key: "priority", label: "issueTableColPriority", sortable: "priority" },
  { key: "assignee", label: "issueTableColAssignee" },
  { key: "project", label: "issueTableColProject" },
  { key: "dueDate", label: "issueTableColDueDate", sortable: "dueDate" },
  { key: "updatedAt", label: "issueTableColUpdatedAt", sortable: "updatedAt" },
];

const PRIORITY_RANK: Record<Issue["priority"], number> = {
  urgent: 0, high: 1, medium: 2, low: 3, none: 4, unknown: 5,
};

function TableColumnSubscriber({ statusKey, filters }: { statusKey: string; filters: BoardColumnFilters }) {
  const api = useApi();
  const { id: wsId } = useWorkspace();
  const query = useInfiniteQuery(boardColumnQueryOptions(api, wsId, statusKey, filters));
  return <LoadFeedback queries={[query]} />;
}

function IssueTableRow({
  issue,
  depth,
  hasLoadedChildren,
  hierarchyMode,
  isCollapsed,
  onToggleCollapse,
  activeColumns,
  propertyColumns,
  slug,
  statusColor,
  statusName,
  members,
  membersTruncated,
  agents,
  projectMap,
  todayStr,
}: {
  issue: Issue;
  depth: number;
  hasLoadedChildren: boolean;
  hierarchyMode: boolean;
  isCollapsed: boolean;
  onToggleCollapse: () => void;
  activeColumns: readonly { key: TableColumnKey; label: MessageKey; sortable?: SortColumn }[];
  propertyColumns: readonly IssueProperty[];
  slug: string;
  statusColor: ReadonlyMap<string, string>;
  statusName: (key: string) => string;
  members?: readonly Member[];
  membersTruncated?: boolean;
  agents?: readonly Agent[];
  projectMap: ReadonlyMap<string, ProjectListItem>;
  todayStr: string;
}) {
  const batch = useIssueBatchSelection();
  const peek = useOptionalIssuePeek();
  const shiftClickRef = useRef(false);
  const menu = useIssueMenuTrigger(issue);

  const assignee = issue.assignee;
  const assigneeName = assignee && (assignee.type === "squad" ? t("issueSquadAssignee") :
    assignee.type === "unknown" ? t("issueUnknownAssignee") : actorLabel(assignee, members, membersTruncated, agents));
  const assigneeAgent = assignee?.type === "agent" ? findById(agents, assignee.id) : undefined;
  const assigneeMember = assignee?.type === "member" ? findMember(members, assignee.id) : undefined;
  const proj = issue.projectId ? projectMap.get(issue.projectId) : undefined;
  const isOverdue = Boolean(issue.dueDate && issue.dueDate < todayStr);
  const isSelected = batch?.isSelected(issue.id) ?? false;

  return (
    <TableRow
      data-issue-id={issue.id}
      {...menu.events}
      className={`group ${isSelected ? "bg-info-surface/25" : ""}`}
    >
      {batch && (
        <TableCell className="w-10">
          <Checkbox
            aria-label={t("batchSelectIssue", { identifier: issue.identifier })}
            checked={isSelected}
            onClick={event => { shiftClickRef.current = event.shiftKey; }}
            onChange={() => {
              const shift = shiftClickRef.current;
              shiftClickRef.current = false;
              batch.toggleIssue(issue.id, shift);
            }}
          />
        </TableCell>
      )}
      {activeColumns.map(col => {
        switch (col.key) {
          case "identifier":
            return (
              <TableCell key={col.key} className="whitespace-nowrap font-mono text-caption tabular-nums text-muted">
                {issue.identifier}
              </TableCell>
            );
          case "title":
            return (
              <TableHeaderCell key={col.key} scope="row" className="min-w-52 max-w-md">
                <div
                  className="flex min-w-0 items-center gap-1.5"
                  style={depth > 0 ? { paddingInlineStart: `${depth * 1.25}rem` } : undefined}
                >
                  {hierarchyMode && hasLoadedChildren && (
                    <button
                      type="button"
                      aria-expanded={!isCollapsed}
                      onClick={onToggleCollapse}
                      className="inline-flex size-5 shrink-0 cursor-pointer items-center justify-center rounded text-muted hover:bg-surface-subtle hover:text-ink"
                    >
                      <Icon className={`size-3 transition-transform ${isCollapsed ? "-rotate-90" : ""}`}>
                        <path d="m6 9 6 6 6-6" />
                      </Icon>
                    </button>
                  )}
                  {depth > 0 && <span aria-hidden="true" className="shrink-0 font-mono text-caption text-muted">↳</span>}
                  <NavigationLink variant="title" href={paths.issue(slug, issue.identifier)} className="truncate font-medium">
                    {issue.title}
                  </NavigationLink>
                  {issue.activeRunStatus && (
                    <Badge tone="info">
                      {issue.activeRunStatus === "running"
                        ? t("issueCardRunningBadge", { agent: issue.activeAgentName ?? "" })
                        : t("issueCardQueuedBadge", { agent: issue.activeAgentName ?? "" })}
                    </Badge>
                  )}
                  {issue.prCount ? (
                    <Badge tone={issue.prState === "merged" ? "success" : "neutral"}>
                      {t("issueCardPrBadge", { count: issue.prCount })}
                    </Badge>
                  ) : null}
                </div>
              </TableHeaderCell>
            );
          case "status":
            return (
              <TableCell key={col.key} className="whitespace-nowrap">
                <span className="inline-flex items-center gap-1.5 text-caption">
                  <span
                    aria-hidden="true"
                    className="inline-block size-2 rounded-full"
                    style={{ backgroundColor: statusColor.get(issue.statusKey) ?? "var(--color-muted)" }}
                  />
                  <span>{statusName(issue.statusKey)}</span>
                </span>
              </TableCell>
            );
          case "priority":
            return (
              <TableCell key={col.key} className="whitespace-nowrap">
                {issue.priority === "none" ? (
                  <span className="text-caption text-muted/65">{issuePriorityLabel(issue.priority)}</span>
                ) : (
                  <Badge tone={priorityTones[issue.priority]}>{issuePriorityLabel(issue.priority)}</Badge>
                )}
              </TableCell>
            );
          case "assignee":
            return (
              <TableCell key={col.key} className="whitespace-nowrap">
                {assignee && assigneeName ? (
                  <span className="inline-flex items-center gap-1.5 text-caption text-muted">
                    <Avatar
                      name={assigneeName}
                      size="xs"
                      kind={assignee.type === "agent" ? "agent" : assignee.type === "squad" ? "squad" : "member"}
                      avatar={assigneeAgent?.avatar ?? assigneeMember?.avatar}
                      seed={assignee.id}
                      isChiefOfStaff={assigneeAgent?.isChiefOfStaff}
                    />
                    <span className="max-w-32 truncate">{assigneeName}</span>
                  </span>
                ) : (
                  <span className="text-caption text-muted/60">—</span>
                )}
              </TableCell>
            );
          case "project":
            return (
              <TableCell key={col.key} className="whitespace-nowrap text-caption text-muted">
                {proj ? proj.name : "—"}
              </TableCell>
            );
          case "dueDate":
            return (
              <TableCell key={col.key} className="whitespace-nowrap font-mono text-caption tabular-nums">
                {issue.dueDate ? (
                  <time dateTime={issue.dueDate} className={isOverdue ? "font-medium text-danger-ink" : "text-muted"}>
                    {formatCalendarDate(issue.dueDate)}
                  </time>
                ) : (
                  <span className="text-muted/60">—</span>
                )}
              </TableCell>
            );
          case "updatedAt":
            return (
              <TableCell key={col.key} className="whitespace-nowrap text-caption text-muted">
                {formatRelativeTime(issue.updatedAt)}
              </TableCell>
            );
        }
      })}
      {propertyColumns.map(property => {
        const display = issuePropertyDisplay(property, issue.propertyValues[property.id], { members, membersTruncated, agents });
        return (
          <TableCell key={property.id} data-property-id={property.id}
            className={`max-w-48 truncate text-caption ${property.kind === "number" ? "tabular-nums" : ""} ${display === undefined ? "text-muted/60" : "text-muted"}`}
            title={display}>
            {display ?? "—"}
          </TableCell>
        );
      })}
      <TableCell className="w-16">
        <div className="flex items-center justify-end gap-0.5">
          {peek && (
            <Button
              variant="ghost"
              size="sm"
              className="h-6! min-h-0! w-6 px-0!"
              aria-label={t("issuePeekAction", { identifier: issue.identifier })}
              onClick={() => peek.openPeek(issue.id)}
            >
              <Icon className="size-3.5"><rect x="3" y="4" width="18" height="16" rx="2" /><path d="M14 4v16" /></Icon>
            </Button>
          )}
          {menu.button}
        </div>
      </TableCell>
    </TableRow>
  );
}

export function IssueTableView({
  statusKeys,
  propertyColumns = [],
  filters,
  statuses,
  statusName,
  members,
  membersTruncated,
  agents,
  projects,
}: {
  statusKeys: readonly string[];
  /** Workspace issue properties to show after the built-in columns. */
  propertyColumns?: readonly IssueProperty[];
  filters: BoardColumnFilters;
  statuses: readonly Status[];
  statusName: (key: string) => string;
  members?: readonly Member[];
  membersTruncated?: boolean;
  agents?: readonly Agent[];
  projects: readonly ProjectListItem[];
}) {
  const api = useApi();
  const { id: wsId, slug } = useWorkspace();
  const client = useQueryClient();
  const cache = client.getQueryCache();
  const batch = useIssueBatchSelection();

  const [tableSearch, setTableSearch] = useState("");
  const [hierarchyMode, setHierarchyMode] = useState(false);
  const [collapsedParents, setCollapsedParents] = useState<ReadonlySet<string>>(() => new Set());
  const [visibleCols, setVisibleCols] = useState<readonly TableColumnKey[]>(() => ALL_COLUMNS.map(c => c.key));
  const [sortCol, setSortCol] = useState<SortColumn>("number");
  const [sortDir, setSortDir] = useState<"asc" | "desc">("desc");

  const snapshot = useSyncExternalStore(
    onChange => cache.subscribe(event => {
      if (event.type === "updated" || event.type === "removed") onChange();
    }),
    () => statusKeys.map(k => {
      const qk = boardColumnQueryOptions(api, wsId, k, filters).queryKey;
      const updatedAt = cache.find({ queryKey: qk, exact: true })?.state.dataUpdatedAt ?? 0;
      const data = client.getQueryData<InfiniteData<{ issues: Issue[] }>>(qk);
      const ids = data?.pages.flatMap(p => p.issues.map(i => `${i.id}:${i.revision}`)).join(",") ?? "";
      return `${k}@${updatedAt}:${ids}`;
    }).join("|"),
    () => "",
  );

  const allIssues = useMemo(() => {
    void snapshot;
    const seen = new Set<string>();
    const list: Issue[] = [];
    for (const statusKey of statusKeys) {
      const qk = boardColumnQueryOptions(api, wsId, statusKey, filters).queryKey;
      const data = client.getQueryData<InfiniteData<{ issues: Issue[] }>>(qk);
      for (const item of data?.pages.flatMap(p => p.issues) ?? []) {
        if (!seen.has(item.id)) {
          seen.add(item.id);
          list.push(item);
        }
      }
    }
    return list;
  }, [api, client, filters, snapshot, statusKeys, wsId]);

  const statusOrder = useMemo(() => new Map(statuses.map((s, idx) => [s.key, idx])), [statuses]);
  const statusColor = useMemo(() => new Map(statuses.map(s => [s.key, s.color])), [statuses]);
  const projectMap = useMemo(() => new Map(projects.map(p => [p.id, p])), [projects]);

  const filteredIssues = useMemo(() => {
    const needle = tableSearch.trim().toLowerCase();
    const matched = needle
      ? allIssues.filter(i => i.title.toLowerCase().includes(needle) || i.identifier.toLowerCase().includes(needle))
      : allIssues;
    const dir = sortDir === "asc" ? 1 : -1;
    return [...matched].sort((a, b) => {
      switch (sortCol) {
        case "number": return (a.number - b.number) * dir;
        case "title": return a.title.localeCompare(b.title) * dir;
        case "status": return ((statusOrder.get(a.statusKey) ?? 999) - (statusOrder.get(b.statusKey) ?? 999)) * dir;
        case "priority": return (PRIORITY_RANK[a.priority] - PRIORITY_RANK[b.priority]) * dir;
        case "dueDate": return (a.dueDate ?? "9999-99-99").localeCompare(b.dueDate ?? "9999-99-99") * dir;
        case "updatedAt": return (Date.parse(a.updatedAt) - Date.parse(b.updatedAt)) * dir;
      }
    });
  }, [allIssues, sortCol, sortDir, statusOrder, tableSearch]);

  const displayedRows = useMemo(() => {
    if (!hierarchyMode) {
      return filteredIssues.map(issue => ({ issue, depth: 0, hasLoadedChildren: false }));
    }
    const byId = new Map(filteredIssues.map(i => [i.id, i]));
    const childrenByParent = new Map<string, Issue[]>();
    const roots: Issue[] = [];
    for (const issue of filteredIssues) {
      if (issue.parentId && byId.has(issue.parentId)) {
        const list = childrenByParent.get(issue.parentId) ?? [];
        list.push(issue);
        childrenByParent.set(issue.parentId, list);
      } else {
        roots.push(issue);
      }
    }
    const rows: { issue: Issue; depth: number; hasLoadedChildren: boolean }[] = [];
    const visited = new Set<string>();
    const walk = (item: Issue, depth: number) => {
      if (visited.has(item.id)) return;
      visited.add(item.id);
      const children = childrenByParent.get(item.id) ?? [];
      rows.push({ issue: item, depth, hasLoadedChildren: children.length > 0 });
      if (children.length > 0 && !collapsedParents.has(item.id)) {
        for (const child of children) walk(child, depth + 1);
      }
    };
    for (const root of roots) walk(root, 0);
    return rows;
  }, [collapsedParents, filteredIssues, hierarchyMode]);

  function toggleSort(col: SortColumn) {
    if (sortCol === col) {
      setSortDir(prev => (prev === "asc" ? "desc" : "asc"));
    } else {
      setSortCol(col);
      setSortDir(col === "updatedAt" || col === "number" ? "desc" : "asc");
    }
  }

  function toggleColumn(key: TableColumnKey) {
    setVisibleCols(prev => {
      if (prev.includes(key)) {
        return prev.length > 1 ? prev.filter(item => item !== key) : prev;
      }
      return ALL_COLUMNS.map(c => c.key).filter(item => item === key || prev.includes(item));
    });
  }

  const activeColumns = ALL_COLUMNS.filter(c => visibleCols.includes(c.key));
  const todayStr = new Date().toISOString().slice(0, 10);

  return (
    <div data-issue-table="" className="grid min-w-0 gap-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="w-64 max-w-full">
          <Input
            type="search"
            className="h-8!"
            aria-label={t("issueTableSearchPlaceholder")}
            placeholder={t("issueTableSearchPlaceholder")}
            value={tableSearch}
            onChange={event => setTableSearch(event.currentTarget.value)}
          />
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <Button
            variant={hierarchyMode ? "primary" : "secondary"}
            size="sm"
            aria-pressed={hierarchyMode}
            onClick={() => setHierarchyMode(prev => !prev)}
          >
            {t("issueTableHierarchyToggle")}
          </Button>
          <Menu
            label={t("issueTableColumnsButton")}
            panelClassName="end-0 w-44"
            items={ALL_COLUMNS.map(col => ({
              id: col.key,
              label: t(col.label),
              checked: visibleCols.includes(col.key),
              onSelect: () => toggleColumn(col.key),
            }))}
          />
        </div>
      </div>

      <div className="empty:hidden">
        {statusKeys.map(key => <TableColumnSubscriber key={key} statusKey={key} filters={filters} />)}
      </div>

      {displayedRows.length === 0 ? (
        <p className="rounded-panel border border-dashed border-divider px-4 py-8 text-center text-control text-muted">
          {t("issueTableEmpty")}
        </p>
      ) : (
        <DataTable>
          <TableHead>
            {batch && <TableHeaderCell className="w-10" />}
            {activeColumns.map(col => (
              <TableHeaderCell key={col.key}>
                {col.sortable ? (
                  <button
                    type="button"
                    onClick={() => toggleSort(col.sortable!)}
                    className="inline-flex cursor-pointer items-center gap-1 font-medium text-inherit hover:text-ink"
                  >
                    <span>{t(col.label)}</span>
                    {sortCol === col.sortable && (
                      <span aria-hidden="true" className="text-[10px]">
                        {sortDir === "asc" ? "▲" : "▼"}
                      </span>
                    )}
                  </button>
                ) : (
                  t(col.label)
                )}
              </TableHeaderCell>
            ))}
            {propertyColumns.map(property => (
              <TableHeaderCell key={property.id} className="max-w-48 truncate" title={property.name}>{property.name}</TableHeaderCell>
            ))}
            <TableHeaderCell className="w-16" />
          </TableHead>
          <TableBody>
            {displayedRows.map(({ issue, depth, hasLoadedChildren }) => (
              <IssueTableRow
                key={issue.id}
                issue={issue}
                depth={depth}
                hasLoadedChildren={hasLoadedChildren}
                hierarchyMode={hierarchyMode}
                isCollapsed={collapsedParents.has(issue.id)}
                onToggleCollapse={() => setCollapsedParents(prev => {
                  const next = new Set(prev);
                  if (next.has(issue.id)) next.delete(issue.id);
                  else next.add(issue.id);
                  return next;
                })}
                activeColumns={activeColumns}
                propertyColumns={propertyColumns}
                slug={slug}
                statusColor={statusColor}
                statusName={statusName}
                members={members}
                membersTruncated={membersTruncated}
                agents={agents}
                projectMap={projectMap}
                todayStr={todayStr}
              />
            ))}
          </TableBody>
        </DataTable>
      )}
    </div>
  );
}
