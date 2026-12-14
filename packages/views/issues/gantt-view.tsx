"use client";

import {
  boardColumnQueryOptions,
  issueDependenciesAmongQueryOptions,
  issueDependenciesQueryOptions,
  paths,
  useUpdateIssueMutation,
  type Agent,
  type BoardColumnFilters,
  type Issue,
  type Member,
  type Status,
} from "@baton/core";
import { Avatar, Badge, Button, SegmentedControl } from "@baton/ui";
import { useInfiniteQuery, useQueries, useQuery, useQueryClient, type InfiniteData } from "@tanstack/react-query";
import { useContext, useMemo, useState, useSyncExternalStore } from "react";
import { formatUtcShortDate, t } from "../i18n";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { useWorkspace } from "../platform/workspace-guard";
import { findById, findMember } from "../shared/actor-directory";
import { actorLabel } from "./issue-display";
import { IssueMenuContext, useIssueMenuTrigger } from "./issue-context-menu-trigger";
import { useOptionalIssuePeek } from "./issue-peek-context";
import { useIsIssueKeyboardFocused } from "./use-issue-keyboard-triage";

export type GanttScale = "day" | "week";

const DAY_MS = 24 * 60 * 60 * 1000;
const ROW_HEIGHT = 40;
const HEADER_HEIGHT = 36;

export function parseIsoDateUtc(iso: string): number {
  const [yRaw, mRaw, dRaw] = iso.split("-");
  const y = Number(yRaw);
  const m = Number(mRaw);
  const d = Number(dRaw);
  if (!Number.isFinite(y) || !Number.isFinite(m) || !Number.isFinite(d)) return NaN;
  return Date.UTC(y, m - 1, d);
}

export function formatIsoDateUtc(ms: number): string {
  const dt = new Date(ms);
  const y = dt.getUTCFullYear();
  const m = String(dt.getUTCMonth() + 1).padStart(2, "0");
  const d = String(dt.getUTCDate()).padStart(2, "0");
  return `${y}-${m}-${d}`;
}

export function getTodayIsoDate(): string {
  const now = new Date();
  const y = now.getFullYear();
  const m = String(now.getMonth() + 1).padStart(2, "0");
  const d = String(now.getDate()).padStart(2, "0");
  return `${y}-${m}-${d}`;
}

function barToneClasses(issue: Issue, statuses: readonly Status[]): string {
  if (issue.statusKey === "review" || issue.statusKey.includes("review")) {
    return "border-warning-ink/45 bg-warning-surface text-warning-ink";
  }
  const status = statuses.find(item => item.key === issue.statusKey);
  const category = status?.category;
  if (category === "done" || issue.statusKey === "done") {
    return "border-success-ink/45 bg-success-surface text-success-ink";
  }
  if (category === "started" || issue.statusKey === "in_progress") {
    return "border-action/55 bg-info-surface text-info-ink";
  }
  return "border-border-strong bg-surface-subtle text-ink";
}

type IssuePageSlice = { issues: readonly Issue[] };

function GanttColumnSubscriber({
  statusKey,
  filters,
}: {
  statusKey: string;
  filters: BoardColumnFilters;
}) {
  const api = useApi();
  const { id: wsId } = useWorkspace();
  useInfiniteQuery(boardColumnQueryOptions(api, wsId, statusKey, filters));
  return null;
}

function GanttLeftRow({
  issue,
  statuses,
  statusName,
  members,
  membersTruncated,
  agents,
  scheduleTodayPending,
  onScheduleToday,
}: {
  issue: Issue;
  statuses: readonly Status[];
  statusName: (key: string) => string;
  members?: readonly Member[];
  membersTruncated?: boolean;
  agents?: readonly Agent[];
  scheduleTodayPending?: boolean;
  onScheduleToday?: () => void;
}) {
  const { slug } = useWorkspace();
  const keyboardFocused = useIsIssueKeyboardFocused(issue.id);
  const peek = useOptionalIssuePeek();
  const menu = useIssueMenuTrigger(issue);
  const status = statuses.find(item => item.key === issue.statusKey);
  const assignee = issue.assignee;
  const assigneeText = assignee ? actorLabel(assignee, members, membersTruncated, agents) : undefined;
  const assigneeAgent = assignee?.type === "agent" ? findById(agents, assignee.id) : undefined;
  const assigneeMember = assignee?.type === "member" ? findMember(members, assignee.id) : undefined;

  const dateBadge = [issue.startDate, issue.dueDate].flatMap(date => date ? [formatUtcShortDate(date)] : []).join(" → ");

  return (
    <div
      data-issue-id={issue.id}
      data-keyboard-focused={keyboardFocused ? "true" : undefined}
      style={{ height: `${ROW_HEIGHT}px` }}
      {...menu.events}
      className={`group flex min-w-0 items-center gap-2 border-b border-divider/70 px-3 text-caption transition-colors hover:bg-surface-subtle/50 ${
        keyboardFocused ? "bg-info-surface/30 ring-2 ring-inset ring-action" : ""
      }`}
    >
      {issue.unread && (
        <span
          data-unread-dot={issue.identifier}
          aria-label={t("issueUnreadBadge")}
          title={t("issueUnreadBadge")}
          className="inline-block size-2 shrink-0 rounded-full bg-action ring-2 ring-info-surface"
        />
      )}
      <span
        aria-hidden="true"
        title={statusName(issue.statusKey)}
        className={`inline-block size-2 shrink-0 rounded-full ${status?.color ? "" : "bg-control-border"}`}
        style={status?.color ? { backgroundColor: status.color } : undefined}
      />
      <span className="shrink-0 font-mono text-dense tabular-nums text-muted">{issue.identifier}</span>
      <NavigationLink
        variant="title"
        href={paths.issue(slug, issue.identifier)}
        title={issue.title}
        className="min-w-0 flex-1 truncate text-control text-ink"
      >
        {issue.title}
      </NavigationLink>
      {peek && (
        <button
          type="button"
          aria-label={t("issuePeekAction", { identifier: issue.identifier })}
          title={t("issuePeekShort")}
          onClick={() => peek.openPeek(issue.id)}
          className="inline-flex h-6 cursor-pointer items-center rounded-control px-1.5 text-dense text-muted opacity-0 transition-opacity group-hover:opacity-100 focus-visible:opacity-100 hover:bg-surface-subtle hover:text-ink"
        >
          {t("issuePeekShort")}
        </button>
      )}
      {dateBadge && (
        <span className="shrink-0 rounded bg-surface-subtle px-1.5 py-0.5 font-mono text-[11px] tabular-nums text-muted">
          {dateBadge}
        </span>
      )}
      {onScheduleToday && (
        <Button
          variant="secondary"
          size="sm"
          loading={scheduleTodayPending}
          className="min-h-6 shrink-0 px-2 py-0.5 text-dense"
          onClick={onScheduleToday}
        >
          {t("ganttScheduleToday")}
        </Button>
      )}
      {assignee && assigneeText && assigneeText !== t("issueMemberUnavailable") && (
        <Avatar
          name={assigneeText}
          size="xs"
          kind={assignee.type === "agent" ? "agent" : assignee.type === "squad" ? "squad" : "member"}
          avatar={assigneeAgent?.avatar ?? assigneeMember?.avatar}
          seed={assignee.id}
          isChiefOfStaff={assigneeAgent?.isChiefOfStaff}
        />
      )}
      {menu.button}
    </div>
  );
}

export function GanttView({
  statusKeys,
  filters,
  statuses,
  statusName,
  members,
  membersTruncated,
  agents,
}: {
  statusKeys: readonly string[];
  filters: BoardColumnFilters;
  statuses: readonly Status[];
  statusName: (key: string) => string;
  members?: readonly Member[];
  membersTruncated?: boolean;
  agents?: readonly Agent[];
}) {
  const api = useApi();
  const { id: wsId } = useWorkspace();
  const client = useQueryClient();
  const cache = client.getQueryCache();
  const peek = useOptionalIssuePeek();
  const issueMenu = useContext(IssueMenuContext);
  const updateIssue = useUpdateIssueMutation(api, wsId);
  const [scale, setScale] = useState<GanttScale>("day");
  const [unscheduledOpen, setUnscheduledOpen] = useState(true);

  const cacheVersion = useSyncExternalStore(
    onChange => cache.subscribe(event => {
      if (event.type === "updated" || event.type === "removed") onChange();
    }),
    () => {
      const parts: string[] = [];
      for (const statusKey of statusKeys) {
        const key = boardColumnQueryOptions(api, wsId, statusKey, filters).queryKey;
        const state = client.getQueryState(key);
        const data = client.getQueryData<InfiniteData<IssuePageSlice>>(key);
        const ids = data?.pages.flatMap(p => p.issues.map(i => `${i.id}:${i.revision}:${i.statusKey}:${i.startDate ?? ""}:${i.dueDate ?? ""}:${i.unread ? 1 : 0}`)) ?? [];
        parts.push(`${statusKey}:${state?.status ?? "pending"}:${ids.join(",")}`);
      }
      return parts.join("|");
    },
    () => "",
  );

  const { allIssues, allLoaded } = useMemo(() => {
    void cacheVersion;
    const seen = new Set<string>();
    const list: Issue[] = [];
    let settled = true;
    for (const statusKey of statusKeys) {
      const key = boardColumnQueryOptions(api, wsId, statusKey, filters).queryKey;
      const state = client.getQueryState(key);
      if (state?.status !== "success" && state?.status !== "error") {
        settled = false;
      }
      const data = client.getQueryData<InfiniteData<IssuePageSlice>>(key);
      for (const page of data?.pages ?? []) {
        for (const item of page.issues) {
          if (!seen.has(item.id)) {
            seen.add(item.id);
            list.push(item);
          }
        }
      }
    }
    return { allIssues: list, allLoaded: settled };
  }, [api, cacheVersion, client, filters, statusKeys, wsId]);

  const { scheduled, unscheduled } = useMemo(() => {
    const withDates: Issue[] = [];
    const withoutDates: Issue[] = [];
    for (const item of allIssues) {
      if (item.startDate || item.dueDate) withDates.push(item);
      else withoutDates.push(item);
    }
    withDates.sort((a, b) => {
      const aStart = parseIsoDateUtc(a.startDate ?? a.dueDate ?? "");
      const bStart = parseIsoDateUtc(b.startDate ?? b.dueDate ?? "");
      if (aStart !== bStart) return aStart - bStart;
      return a.number - b.number;
    });
    return { scheduled: withDates, unscheduled: withoutDates };
  }, [allIssues]);

  const depTargets = useMemo(
    () => scheduled.filter(item => item.waitingCount > 0).slice(0, 40),
    [scheduled],
  );
  const scheduledIds = useMemo(
    () => (depTargets.length > 0 ? scheduled.slice(0, 200).map(item => item.id) : []),
    [depTargets.length, scheduled],
  );
  const hasBatchDepsApi = typeof (api as { listIssueDependenciesAmong?: unknown }).listIssueDependenciesAmong === "function";
  const batchDepsQuery = useQuery({
    ...issueDependenciesAmongQueryOptions(api, wsId, scheduledIds),
    enabled: hasBatchDepsApi && scheduledIds.length > 0,
    retry: false,
  });
  const useFallbackPerIssueDeps = !hasBatchDepsApi || batchDepsQuery.isError;
  const depQueries = useQueries({
    queries: depTargets.map(item => ({
      ...issueDependenciesQueryOptions(api, wsId, item.id),
      enabled: useFallbackPerIssueDeps && typeof (api as { listIssueDependencies?: unknown }).listIssueDependencies === "function",
    })),
  });

  const todayIso = getTodayIsoDate();
  const todayMs = parseIsoDateUtc(todayIso);
  const dayWidth = scale === "day" ? 40 : 18;

  const { startMs, totalDays, columns } = useMemo(() => {
    let minMs = todayMs - 3 * DAY_MS;
    let maxMs = todayMs + 10 * DAY_MS;
    for (const item of scheduled) {
      const s = item.startDate ? parseIsoDateUtc(item.startDate) : NaN;
      const e = item.dueDate ? parseIsoDateUtc(item.dueDate) : NaN;
      if (Number.isFinite(s)) minMs = Math.min(minMs, s - 2 * DAY_MS);
      if (Number.isFinite(e)) maxMs = Math.max(maxMs, e + 3 * DAY_MS);
      if (Number.isFinite(s) && !Number.isFinite(e)) maxMs = Math.max(maxMs, s + 3 * DAY_MS);
      if (!Number.isFinite(s) && Number.isFinite(e)) minMs = Math.min(minMs, e - 2 * DAY_MS);
    }
    const days = Math.max(14, Math.min(180, Math.round((maxMs - minMs) / DAY_MS) + 1));
    const cols: { key: string; widthPx: number; isToday?: boolean }[] = [];
    if (scale === "day") {
      for (let i = 0; i < days; i += 1) {
        const ms = minMs + i * DAY_MS;
        cols.push({
          key: formatIsoDateUtc(ms),
          widthPx: dayWidth,
          isToday: ms === todayMs,
        });
      }
    } else {
      for (let i = 0; i < days; i += 7) {
        const span = Math.min(7, days - i);
        const ms = minMs + i * DAY_MS;
        cols.push({
          key: formatIsoDateUtc(ms),
          widthPx: span * dayWidth,
        });
      }
    }
    return { startMs: minMs, totalDays: days, columns: cols };
  }, [dayWidth, scale, scheduled, todayMs]);

  const timelineWidth = totalDays * dayWidth;
  const todayOffsetDays = Math.round((todayMs - startMs) / DAY_MS);
  const todayX = todayOffsetDays >= 0 && todayOffsetDays < totalDays
    ? todayOffsetDays * dayWidth + dayWidth / 2
    : null;

  const barGeometryById = useMemo(() => {
    const map = new Map<string, { rowIndex: number; left: number; width: number; right: number; centerY: number }>();
    scheduled.forEach((item, index) => {
      const rawStart = parseIsoDateUtc(item.startDate ?? item.dueDate ?? todayIso);
      const rawEnd = parseIsoDateUtc(item.dueDate ?? item.startDate ?? todayIso);
      const barStart = Math.min(rawStart, rawEnd);
      const barEnd = Math.max(rawStart, rawEnd);
      const offsetDays = Math.max(0, Math.round((barStart - startMs) / DAY_MS));
      const spanDays = Math.max(1, Math.round((barEnd - barStart) / DAY_MS) + 1);
      const left = offsetDays * dayWidth + 2;
      const width = Math.max(14, spanDays * dayWidth - 4);
      const centerY = index * ROW_HEIGHT + ROW_HEIGHT / 2;
      map.set(item.id, { rowIndex: index, left, width, right: left + width, centerY });
    });
    return map;
  }, [dayWidth, scheduled, startMs, todayIso]);

  const dependencyEdges = useMemo(() => {
    const edges: { key: string; fromX: number; fromY: number; toX: number; toY: number }[] = [];
    if (!useFallbackPerIssueDeps && batchDepsQuery.data) {
      for (const edge of batchDepsQuery.data.edges) {
        const sourceBar = barGeometryById.get(edge.blockerId);
        const targetBar = barGeometryById.get(edge.issueId);
        if (!sourceBar || !targetBar) continue;
        edges.push({
          key: `${edge.blockerId}->${edge.issueId}`,
          fromX: sourceBar.right,
          fromY: sourceBar.centerY,
          toX: targetBar.left,
          toY: targetBar.centerY,
        });
      }
      return edges;
    }
    depTargets.forEach((dependent, idx) => {
      const targetBar = barGeometryById.get(dependent.id);
      const blockers = depQueries[idx]?.data?.waitingOn ?? [];
      if (!targetBar) return;
      for (const blocker of blockers) {
        const sourceBar = barGeometryById.get(blocker.id);
        if (!sourceBar) continue;
        edges.push({
          key: `${blocker.id}->${dependent.id}`,
          fromX: sourceBar.right,
          fromY: sourceBar.centerY,
          toX: targetBar.left,
          toY: targetBar.centerY,
        });
      }
    });
    return edges;
  }, [barGeometryById, batchDepsQuery.data, depQueries, depTargets, useFallbackPerIssueDeps]);

  function scheduleIssueToday(issueId: string) {
    const today = getTodayIsoDate();
    updateIssue.mutate({
      id: issueId,
      input: { startDate: today, dueDate: today },
    });
  }

  return (
    <section
      role="region"
      aria-label={t("ganttViewLabel")}
      data-gantt-view=""
      className="grid min-w-0 gap-3 rounded-panel border border-divider/80 bg-surface shadow-(--shadow-card)"
    >
      {statusKeys.map(statusKey => (
        <GanttColumnSubscriber key={statusKey} statusKey={statusKey} filters={filters} />
      ))}
      <div className="flex flex-wrap items-center justify-between gap-2 border-b border-divider px-3.5 py-2.5">
        <div className="flex items-center gap-2">
          <h3 className="text-control font-semibold text-ink">{t("ganttTaskHeader")}</h3>
          <Badge tone="neutral">{scheduled.length}</Badge>
        </div>
        <SegmentedControl
          label={t("ganttScaleChoice")}
          value={scale}
          onChange={setScale}
          options={[
            { value: "day", label: t("ganttScaleDay") },
            { value: "week", label: t("ganttScaleWeek") },
          ]}
        />
      </div>

      {allLoaded && allIssues.length === 0 ? (
        <p className="px-4 py-6 text-center text-control text-muted">{t("ganttNoIssues")}</p>
      ) : scheduled.length === 0 ? (
        <p className="px-4 py-5 text-center text-caption text-muted">{t("ganttEmptyScheduled")}</p>
      ) : (
        <div className="grid min-w-0 lg:grid-cols-[22rem_minmax(0,1fr)]">
          <div className="min-w-0 border-e border-divider">
            <div
              style={{ height: `${HEADER_HEIGHT}px` }}
              className="flex items-center border-b border-divider bg-surface-subtle/60 px-3 text-caption font-semibold text-muted"
            >
              {t("ganttTaskHeader")}
            </div>
            {scheduled.map(item => (
              <GanttLeftRow
                key={item.id}
                issue={item}
                statuses={statuses}
                statusName={statusName}
                members={members}
                membersTruncated={membersTruncated}
                agents={agents}
              />
            ))}
          </div>

          <div className="min-w-0 overflow-x-auto">
            <div style={{ width: `${timelineWidth}px` }} className="relative">
              <div
                style={{ height: `${HEADER_HEIGHT}px` }}
                className="flex border-b border-divider bg-surface-subtle/60 text-[11px] font-medium tabular-nums text-muted"
              >
                {columns.map(col => (
                  <div
                    key={col.key}
                    style={{ width: `${col.widthPx}px` }}
                    className={`flex shrink-0 items-center justify-center border-e border-divider/60 ${
                      col.isToday ? "bg-info-surface/70 font-semibold text-info-ink" : ""
                    }`}
                  >
                    {formatUtcShortDate(col.key)}
                  </div>
                ))}
              </div>

              <div
                style={{ height: `${scheduled.length * ROW_HEIGHT}px` }}
                className="relative"
              >
                {/* Vertical grid lines */}
                <div aria-hidden="true" className="pointer-events-none absolute inset-0 flex">
                  {columns.map(col => (
                    <div
                      key={col.key}
                      style={{ width: `${col.widthPx}px` }}
                      className="h-full shrink-0 border-e border-divider/40"
                    />
                  ))}
                </div>

                {/* Today vertical accent line */}
                {todayX !== null && (
                  <div
                    data-gantt-today={todayIso}
                    style={{ left: `${todayX}px` }}
                    className="pointer-events-none absolute inset-y-0 z-30 w-0.5 bg-info-ink/75"
                  >
                    <span className="absolute -top-3.5 -translate-x-1/2 rounded-full border border-info-ink/25 bg-info-surface px-1.5 py-0.5 text-[9.5px] leading-none font-semibold whitespace-nowrap text-info-ink shadow-2xs">
                      {t("ganttTodayBadge")}
                    </span>
                  </div>
                )}

                {/* Dependency SVG connectors */}
                {dependencyEdges.length > 0 && (
                  <svg
                    data-gantt-dependencies=""
                    width={timelineWidth}
                    height={scheduled.length * ROW_HEIGHT}
                    className="pointer-events-none absolute inset-0 z-10"
                  >
                    {dependencyEdges.map(edge => {
                      const midX = (edge.fromX + edge.toX) / 2;
                      const d = `M ${edge.fromX} ${edge.fromY} C ${midX} ${edge.fromY}, ${midX} ${edge.toY}, ${edge.toX} ${edge.toY}`;
                      return (
                        <path
                          key={edge.key}
                          data-gantt-edge={edge.key}
                          d={d}
                          fill="none"
                          stroke="currentColor"
                          strokeWidth={1.75}
                          className="text-action/70"
                        />
                      );
                    })}
                  </svg>
                )}

                {/* Horizontal task bars */}
                {scheduled.map(item => {
                  const geom = barGeometryById.get(item.id);
                  if (!geom) return null;
                  return (
                    <div
                      key={item.id}
                      style={{ height: `${ROW_HEIGHT}px` }}
                      className="relative border-b border-divider/50"
                    >
                      <button
                        type="button"
                        data-gantt-bar={item.identifier}
                        style={{ left: `${geom.left}px`, width: `${geom.width}px` }}
                        title={`${item.identifier} · ${item.title} (${statusName(item.statusKey)})`}
                        onClick={() => peek?.openPeek(item.id)}
                        onContextMenu={event => {
                          if (!issueMenu || event.defaultPrevented) return;
                          event.preventDefault();
                          const { clientX: x, clientY: y } = event;
                          issueMenu.open({
                            issueId: item.id,
                            anchor: {
                              trigger: event.currentTarget,
                              menuId: `gantt-bar-${item.id}`,
                              point: x || y ? { x, y } : undefined,
                            },
                            initialFocus: "first",
                          });
                        }}
                        className={`absolute top-1.5 z-20 flex h-7 cursor-pointer items-center gap-1.5 truncate rounded-control border px-2 text-dense font-medium shadow-xs transition-[filter,box-shadow] duration-(--duration-micro) hover:brightness-95 ${barToneClasses(item, statuses)}`}
                      >
                        <span className="font-mono text-[10.5px] opacity-80">{item.identifier}</span>
                        <span className="truncate">{item.title}</span>
                      </button>
                    </div>
                  );
                })}
              </div>
            </div>
          </div>
        </div>
      )}

      {unscheduled.length > 0 && (
        <div className="border-t border-divider">
          <button
            type="button"
            aria-expanded={unscheduledOpen}
            onClick={() => setUnscheduledOpen(open => !open)}
            className="flex w-full cursor-pointer items-center justify-between gap-2 bg-surface-subtle/50 px-3.5 py-2 text-left text-caption font-semibold text-muted hover:bg-surface-subtle"
          >
            <span className="inline-flex items-center gap-2">
              <span>{t("ganttUnscheduledHeading")}</span>
              <Badge tone="neutral">{unscheduled.length}</Badge>
            </span>
            <span aria-hidden="true">{unscheduledOpen ? "▾" : "▸"}</span>
          </button>
          {unscheduledOpen && (
            <div>
              {unscheduled.map(item => (
                <GanttLeftRow
                  key={item.id}
                  issue={item}
                  statuses={statuses}
                  statusName={statusName}
                  members={members}
                  membersTruncated={membersTruncated}
                  agents={agents}
                  scheduleTodayPending={updateIssue.isPending && updateIssue.variables?.id === item.id}
                  onScheduleToday={() => scheduleIssueToday(item.id)}
                />
              ))}
            </div>
          )}
        </div>
      )}
    </section>
  );
}
