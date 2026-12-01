"use client";

import {
  activeIssueRunsQueryOptions,
  activitiesQueryOptions,
  applicableSteps,
  buildIssueHandoffSwimlane,
  issueRunsInfiniteQueryOptions,
  paths,
  workflowsQueryOptions,
  type Actor,
  type Agent,
  type HandoffStageVisit,
  type IssueDetail,
  type Member,
  type ProjectListItem,
  type Run,
  type Status,
} from "@baton/core";
import { Avatar, Badge, Button, Icon, type BadgeTone } from "@baton/ui";
import { useInfiniteQuery, useQuery, useQueryClient } from "@tanstack/react-query";
import { useId, useMemo, useState, useSyncExternalStore } from "react";
import { t, type MessageKey } from "../i18n";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { useWorkspace } from "../platform/workspace-guard";
import { findById, findMember } from "../shared/actor-directory";
import { statusKeyLabel, statusLabel } from "../shared/status-label";
import { actorLabel, IssueTime } from "./issue-display";
import { useWorkspaceIssueTypes } from "./use-issue-types";

const ROLE_COL_WIDTH = 156;
const COL_WIDTH = 164;
const COL_GAP = 22;
const HEADER_HEIGHT = 40;
const NODE_HEIGHT = 74;
const STACK_GAP = 10;
const LANE_PAD_Y = 12;
const CANVAS_PAD_X = 12;

const RUN_TONES: Record<Run["status"], BadgeTone> = {
  queued: "neutral",
  claimed: "info",
  running: "info",
  completed: "success",
  failed: "danger",
  cancelled: "neutral",
  unknown: "neutral",
};

const RUN_LABELS: Record<Run["status"], MessageKey> = {
  queued: "runQueued",
  claimed: "runClaimed",
  running: "runRunning",
  completed: "runCompleted",
  failed: "runFailed",
  cancelled: "runCancelled",
  unknown: "runUnknown",
};

interface CanvasRect {
  left: number;
  right: number;
  top: number;
  centerY: number;
}

function formatRoleName(
  actor: Actor | null,
  members: readonly Member[],
  membersTruncated: boolean | undefined,
  agents: readonly Agent[] | undefined,
): string {
  if (!actor || actor.type === "unknown") return t("handoffUnassignedActor");
  if (actor.type === "squad") return t("issueSquadAssignee");
  return actorLabel(actor, members, membersTruncated, agents);
}

function roleKindLabel(actor: Actor | null): string | null {
  if (!actor || actor.type === "unknown") return null;
  switch (actor.type) {
    case "member":
      return t("handoffRoleKindMember");
    case "agent":
      return t("handoffRoleKindAgent");
    case "squad":
      return t("handoffRoleKindSquad");
  }
}

export function IssueStatusHandoffSwimlane({
  issue,
  statuses,
  members,
  membersTruncated,
  agents,
  projects,
}: {
  issue: IssueDetail;
  statuses: readonly Status[];
  members: readonly Member[];
  membersTruncated?: boolean;
  agents?: readonly Agent[];
  projects: readonly ProjectListItem[];
}) {
  const api = useApi();
  const { id: wsId, slug } = useWorkspace();
  const client = useQueryClient();
  const cache = client.getQueryCache();
  const svgPrefix = useId();

  const activitiesQuery = useQuery(activitiesQueryOptions(api, wsId, issue.id));
  const workflowsQuery = useQuery(workflowsQueryOptions(api, wsId));
  const issueTypesQuery = useWorkspaceIssueTypes();
  const runHistory = useInfiniteQuery(issueRunsInfiniteQueryOptions(api, wsId, issue.id));

  // Mirror any active runs already loaded into React Query cache by Timeline without duplicating network queries.
  const subscribeCache = useMemo(
    () => (onStoreChange: () => void) =>
      cache.subscribe(event => {
        if (event.type === "updated" || event.type === "removed") {
          onStoreChange();
        }
      }),
    [cache],
  );

  const activeRunsKey = useSyncExternalStore(
    subscribeCache,
    () => {
      const chunks: string[] = [];
      for (const st of ["queued", "claimed", "running"] as const) {
        const list = client.getQueryData<readonly Run[]>(
          activeIssueRunsQueryOptions(api, wsId, issue.id, st).queryKey,
        );
        if (list?.length) {
          chunks.push(list.map(r => `${r.id}:${r.status}:${r.updatedAt}`).join(","));
        }
      }
      return chunks.join("|");
    },
    () => "",
  );

  const mergedRuns = useMemo(() => {
    void activeRunsKey;
    const byId = new Map<string, Run>();
    for (const page of runHistory.data?.pages ?? []) {
      for (const run of page.runs) byId.set(run.id, run);
    }
    for (const st of ["queued", "claimed", "running"] as const) {
      const list = client.getQueryData<readonly Run[]>(
        activeIssueRunsQueryOptions(api, wsId, issue.id, st).queryKey,
      );
      for (const run of list ?? []) {
        const existing = byId.get(run.id);
        if (!existing || Date.parse(run.updatedAt) >= Date.parse(existing.updatedAt)) {
          byId.set(run.id, run);
        }
      }
    }
    return [...byId.values()];
  }, [activeRunsKey, api, client, issue.id, runHistory.data?.pages, wsId]);

  const workflowSteps = useMemo(() => {
    const project = issue.projectId ? projects.find(p => p.id === issue.projectId) : undefined;
    return applicableSteps(
      { projectId: issue.projectId, issueTypeKey: issue.issueTypeKey, project },
      workflowsQuery.data?.workflows,
      issueTypesQuery.data?.issueTypes,
    );
  }, [issue.issueTypeKey, issue.projectId, issueTypesQuery.data?.issueTypes, projects, workflowsQuery.data?.workflows]);

  const graph = useMemo(
    () =>
      buildIssueHandoffSwimlane({
        issue,
        statuses,
        workflowSteps,
        activities: activitiesQuery.data?.activities ?? [],
        runs: mergedRuns,
      }),
    [activitiesQuery.data?.activities, issue, mergedRuns, statuses, workflowSteps],
  );

  const hasMultiStepActivity = graph.visits.length > 1 || graph.stats.runCount > 0;
  const [manualOpen, setManualOpen] = useState<boolean | null>(null);
  const expanded = manualOpen ?? hasMultiStepActivity;
  const [selectedVisitId, setSelectedVisitId] = useState<string | null>(null);

  const statusName = (key: string) => {
    const found = statuses.find(s => s.key === key);
    return found ? statusLabel(found) : statusKeyLabel(key);
  };
  const statusColor = (key: string) => statuses.find(s => s.key === key)?.color;

  // Compute 2D coordinates `(lane × column)` with vertical stacking when a `(role, status)` cell is visited multiple times.
  const layout = useMemo(() => {
    const laneIndexByKey = new Map<string, number>(graph.lanes.map((lane, idx) => [lane.key, idx]));
    const cellItems = new Map<string, { kind: "visit" | "planned"; id: string }[]>();

    const pushCell = (laneIdx: number, colIdx: number, item: { kind: "visit" | "planned"; id: string }) => {
      const key = `${laneIdx}:${colIdx}`;
      let list = cellItems.get(key);
      if (!list) {
        list = [];
        cellItems.set(key, list);
      }
      list.push(item);
    };

    for (const visit of graph.visits) {
      const laneIdx = laneIndexByKey.get(visit.laneKey) ?? 0;
      pushCell(laneIdx, visit.columnIndex, { kind: "visit", id: visit.id });
    }
    for (const planned of graph.plannedNodes) {
      const laneIdx = laneIndexByKey.get(planned.laneKey) ?? 0;
      pushCell(laneIdx, planned.columnIndex, { kind: "planned", id: planned.id });
    }

    const laneHeights: number[] = graph.lanes.map((_, laneIdx) => {
      let maxStack = 1;
      for (let colIdx = 0; colIdx < graph.columns.length; colIdx += 1) {
        const count = cellItems.get(`${laneIdx}:${colIdx}`)?.length ?? 0;
        if (count > maxStack) maxStack = count;
      }
      return LANE_PAD_Y * 2 + maxStack * NODE_HEIGHT + Math.max(0, maxStack - 1) * STACK_GAP;
    });

    const laneTops: number[] = [];
    let runningTop = HEADER_HEIGHT;
    for (const height of laneHeights) {
      laneTops.push(runningTop);
      runningTop += height;
    }

    const rects = new Map<string, CanvasRect>();
    for (let laneIdx = 0; laneIdx < graph.lanes.length; laneIdx += 1) {
      const laneTop = laneTops[laneIdx] ?? HEADER_HEIGHT;
      for (let colIdx = 0; colIdx < graph.columns.length; colIdx += 1) {
        const stack = cellItems.get(`${laneIdx}:${colIdx}`) ?? [];
        const left = ROLE_COL_WIDTH + CANVAS_PAD_X + colIdx * (COL_WIDTH + COL_GAP);
        const right = left + COL_WIDTH;
        stack.forEach((item, stackIdx) => {
          const top = laneTop + LANE_PAD_Y + stackIdx * (NODE_HEIGHT + STACK_GAP);
          rects.set(item.id, {
            left,
            right,
            top,
            centerY: top + NODE_HEIGHT / 2,
          });
        });
      }
    }

    const canvasWidth =
      ROLE_COL_WIDTH
      + CANVAS_PAD_X * 2
      + graph.columns.length * COL_WIDTH
      + Math.max(0, graph.columns.length - 1) * COL_GAP;
    const canvasHeight = runningTop;

    return { laneHeights, laneTops, rects, canvasWidth, canvasHeight };
  }, [graph.columns.length, graph.lanes, graph.plannedNodes, graph.visits]);

  const selectedVisit: HandoffStageVisit | null = useMemo(() => {
    if (!selectedVisitId) return null;
    return graph.visits.find(v => v.id === selectedVisitId) ?? null;
  }, [graph.visits, selectedVisitId]);

  const forwardMarkerId = `${svgPrefix}-handoff-forward`;
  const returnMarkerId = `${svgPrefix}-handoff-return`;
  const plannedMarkerId = `${svgPrefix}-handoff-planned`;

  return (
    <section
      aria-label={t("handoffSwimlaneHeading")}
      className="grid overflow-hidden rounded-control border border-divider bg-surface"
    >
      <div className="flex flex-wrap items-center justify-between gap-2 border-b border-divider bg-surface-subtle/45 px-3.5 py-2.5">
        <div className="flex flex-wrap items-center gap-2">
          <h3 className="text-control font-semibold text-ink">{t("handoffSwimlaneHeading")}</h3>
          <Badge tone="neutral">{t("handoffStatsVisits", { count: graph.stats.visitCount })}</Badge>
          <Badge tone="neutral">{t("handoffStatsLanes", { count: graph.stats.laneCount })}</Badge>
          {graph.stats.returnCount > 0 && (
            <Badge tone="warning">{t("handoffStatsReturns", { count: graph.stats.returnCount })}</Badge>
          )}
          {graph.stats.runCount > 0 && (
            <Badge tone="info">{t("handoffStatsRuns", { count: graph.stats.runCount })}</Badge>
          )}
        </div>
        <div className="flex flex-wrap items-center gap-3">
          {expanded && (
            <div className="hidden flex-wrap items-center gap-3 text-dense text-muted sm:flex">
              <span className="inline-flex items-center gap-1.5">
                <span aria-hidden="true" className="inline-block h-0.5 w-4 rounded bg-success-ink" />
                <span>{t("handoffEdgeForward")}</span>
              </span>
              <span className="inline-flex items-center gap-1.5">
                <span aria-hidden="true" className="inline-block h-0 w-4 border-t-2 border-dashed border-warning-ink" />
                <span>{t("handoffEdgeReturn")}</span>
              </span>
              <span className="inline-flex items-center gap-1.5">
                <span aria-hidden="true" className="inline-block h-0 w-4 border-t-2 border-dotted border-border-strong" />
                <span>{t("handoffEdgePlanned")}</span>
              </span>
            </div>
          )}
          <Button
            variant="ghost"
            size="sm"
            aria-expanded={expanded}
            onClick={() => setManualOpen(!expanded)}
          >
            <Icon className={`size-3.5 transition-transform ${expanded ? "rotate-180" : ""}`}>
              <path d="m6 9 6 6 6-6" />
            </Icon>
            <span>{t(expanded ? "handoffSwimlaneCollapse" : "handoffSwimlaneExpand")}</span>
          </Button>
        </div>
      </div>

      {expanded && (
        <>
          <div className="overflow-x-auto bg-canvas/45">
            <div
              className="relative"
              style={{ width: layout.canvasWidth, height: layout.canvasHeight }}
            >
              {/* Top Header Row: Sticky Role Column + Status Stage Columns */}
              <div
                className="sticky left-0 z-20 flex items-center border-r border-b border-divider/80 bg-surface-subtle px-3 text-dense font-semibold text-muted"
                style={{ width: ROLE_COL_WIDTH, height: HEADER_HEIGHT }}
              >
                {t("handoffRoleColHeader")}
              </div>
              {graph.columns.map((col, colIdx) => {
                const left = ROLE_COL_WIDTH + CANVAS_PAD_X + colIdx * (COL_WIDTH + COL_GAP);
                const color = statusColor(col.statusKey);
                return (
                  <div
                    key={col.statusKey}
                    data-handoff-status-col={col.statusKey}
                    className={`absolute top-0 flex items-center justify-between gap-1.5 border-b px-2.5 text-caption font-semibold ${
                      col.isCurrent
                        ? "border-action bg-info-surface/45 text-ink"
                        : "border-divider/80 bg-surface-subtle/55 text-muted"
                    }`}
                    style={{ left, width: COL_WIDTH, height: HEADER_HEIGHT }}
                  >
                    <span className="inline-flex min-w-0 items-center gap-1.5">
                      <span
                        aria-hidden="true"
                        className={`inline-block size-2 shrink-0 rounded-full ${color ? "" : "bg-control-border"}`}
                        style={color ? { backgroundColor: color } : undefined}
                      />
                      <span className="truncate">{statusName(col.statusKey)}</span>
                    </span>
                    {col.isCurrent && <Badge tone="info">{t("handoffCurrentStageBadge")}</Badge>}
                  </div>
                );
              })}

              {/* Horizontal Role Swimlane Backgrounds & Sticky Role Headers */}
              {graph.lanes.map((lane, laneIdx) => {
                const top = layout.laneTops[laneIdx] ?? HEADER_HEIGHT;
                const height = layout.laneHeights[laneIdx] ?? 100;
                const actor = lane.actor;
                const name = formatRoleName(actor, members, membersTruncated, agents);
                const kindText = roleKindLabel(actor);
                const agentObj = actor?.type === "agent" ? findById(agents, actor.id) : undefined;
                const memberObj = actor?.type === "member" ? findMember(members, actor.id) : undefined;

                return (
                  <div
                    key={lane.key}
                    data-handoff-lane={lane.key}
                    className={`border-b border-divider/65 ${
                      laneIdx % 2 === 0 ? "bg-surface/40" : "bg-surface-subtle/25"
                    }`}
                    style={{ width: layout.canvasWidth, height }}
                  >
                    <div
                      className="sticky left-0 z-10 flex h-full flex-col justify-center gap-1 border-r border-divider/80 bg-surface px-3"
                      style={{ width: ROLE_COL_WIDTH }}
                    >
                      <div className="flex min-w-0 items-center gap-2">
                        {actor && actor.type !== "unknown" && name !== t("issueMemberUnavailable") && (
                          <Avatar
                            name={name}
                            size="xs"
                            kind={actor.type === "agent" ? "agent" : actor.type === "squad" ? "squad" : "member"}
                            avatar={agentObj?.avatar ?? memberObj?.avatar}
                            seed={actor.id}
                            isChiefOfStaff={agentObj?.isChiefOfStaff}
                          />
                        )}
                        <span className="truncate text-caption font-medium text-ink" title={name}>
                          {name}
                        </span>
                      </div>
                      {kindText && (
                        <span className="text-[11px] leading-4 text-muted">{kindText}</span>
                      )}
                    </div>
                    <span className="sr-only" style={{ top }} />
                  </div>
                );
              })}

              {/* SVG Directional Curves Across Statuses & Role Swimlanes */}
              <svg
                aria-hidden="true"
                width={layout.canvasWidth}
                height={layout.canvasHeight}
                viewBox={`0 0 ${layout.canvasWidth} ${layout.canvasHeight}`}
                className="pointer-events-none absolute inset-0"
              >
                <defs>
                  <marker id={forwardMarkerId} viewBox="0 0 8 8" refX="7" refY="4" markerWidth="6" markerHeight="6" orient="auto">
                    <path d="M 0 1 L 7 4 L 0 7 z" className="fill-success-ink" />
                  </marker>
                  <marker id={returnMarkerId} viewBox="0 0 8 8" refX="7" refY="4" markerWidth="6" markerHeight="6" orient="auto">
                    <path d="M 0 1 L 7 4 L 0 7 z" className="fill-warning-ink" />
                  </marker>
                  <marker id={plannedMarkerId} viewBox="0 0 8 8" refX="7" refY="4" markerWidth="6" markerHeight="6" orient="auto">
                    <path d="M 0 1 L 7 4 L 0 7 z" className="fill-border-strong" />
                  </marker>
                </defs>

                {graph.edges.map(edge => {
                  const fromRect = layout.rects.get(edge.fromNodeId);
                  const toRect = layout.rects.get(edge.toNodeId);
                  if (!fromRect || !toRect) return null;

                  let d: string;
                  if (edge.kind === "return" || fromRect.left > toRect.left) {
                    // Return arc goes from left side of `from` back to right side of `to`.
                    const x1 = fromRect.left;
                    const y1 = fromRect.centerY;
                    const x2 = toRect.right;
                    const y2 = toRect.centerY;
                    const curveOffset = Math.max(28, Math.abs(x1 - x2) * 0.35);
                    const arcY = Math.max(y1, y2) + 22;
                    d = `M ${x1} ${y1} C ${x1 - curveOffset} ${arcY}, ${x2 + curveOffset} ${arcY}, ${x2} ${y2}`;
                  } else if (fromRect.left === toRect.left) {
                    // Same-column rework loop curves cleanly around the right side.
                    const x1 = fromRect.right;
                    const y1 = fromRect.centerY;
                    const x2 = toRect.right;
                    const y2 = toRect.centerY;
                    d = `M ${x1} ${y1} C ${x1 + 24} ${y1}, ${x2 + 24} ${y2}, ${x2} ${y2}`;
                  } else {
                    const x1 = fromRect.right;
                    const y1 = fromRect.centerY;
                    const x2 = toRect.left;
                    const y2 = toRect.centerY;
                    const dx = Math.max(24, (x2 - x1) * 0.45);
                    d = `M ${x1} ${y1} C ${x1 + dx} ${y1}, ${x2 - dx} ${y2}, ${x2} ${y2}`;
                  }

                  const isReturn = edge.kind === "return" || edge.kind === "rework";
                  const isPlanned = edge.kind === "planned";
                  const strokeClass = isReturn
                    ? "stroke-warning-ink"
                    : isPlanned
                      ? "stroke-border-strong"
                      : "stroke-success-ink";
                  const dashArray = isReturn ? "5 4" : isPlanned ? "2 4" : undefined;
                  const markerEnd = isReturn
                    ? `url(#${returnMarkerId})`
                    : isPlanned
                      ? `url(#${plannedMarkerId})`
                      : `url(#${forwardMarkerId})`;

                  return (
                    <path
                      key={edge.id}
                      d={d}
                      fill="none"
                      strokeWidth={1.75}
                      strokeDasharray={dashArray}
                      markerEnd={markerEnd}
                      className={strokeClass}
                    />
                  );
                })}
              </svg>

              {/* Historical Stage Visit Cards */}
              {graph.visits.map(visit => {
                const rect = layout.rects.get(visit.id);
                if (!rect) return null;
                const isSelected = selectedVisitId === visit.id;
                const lastReview = visit.reviews.at(-1);
                const reviewChip = lastReview && (
                  lastReview.action === "review_returned"
                    ? { text: t("handoffReviewReturnedChip", { round: lastReview.roundNo }), tone: "warning" as const }
                    : lastReview.action === "review_approved"
                      ? { text: t("handoffReviewApprovedChip", { round: lastReview.roundNo }), tone: "success" as const }
                      : lastReview.action === "review_submitted"
                        ? { text: t("handoffReviewSubmittedChip", { round: lastReview.roundNo }), tone: "info" as const }
                        : null
                );

                return (
                  <button
                    key={visit.id}
                    type="button"
                    data-handoff-visit={visit.stepNumber}
                    aria-pressed={isSelected}
                    onClick={() => setSelectedVisitId(prev => (prev === visit.id ? null : visit.id))}
                    style={{ left: rect.left, top: rect.top, width: COL_WIDTH, height: NODE_HEIGHT }}
                    className={`absolute grid cursor-pointer content-between rounded-control border p-2 text-start shadow-(--shadow-card) transition-[border-color,box-shadow] ${
                      isSelected
                        ? "border-action bg-surface ring-2 ring-action/25"
                        : visit.isCurrent
                          ? "border-info-ink/45 bg-surface"
                          : "border-divider bg-surface hover:border-border-strong"
                    }`}
                  >
                    <div className="flex min-w-0 items-center justify-between gap-1.5">
                      <span className="inline-flex min-w-0 items-center gap-1.5">
                        <span className={`shrink-0 rounded px-1.5 py-0.5 font-mono text-[11px] leading-4 font-semibold tabular-nums ${
                          visit.isCurrent ? "bg-info-surface text-info-ink" : "bg-surface-subtle text-muted"
                        }`}>
                          #{visit.stepNumber}
                        </span>
                        <span className="truncate text-caption font-semibold text-ink">
                          {statusName(visit.statusKey)}
                        </span>
                      </span>
                      {visit.isCurrent && (
                        <span className="inline-block size-2 shrink-0 animate-pulse rounded-full bg-info-ink" aria-hidden="true" />
                      )}
                    </div>

                    <div className="flex min-w-0 flex-wrap items-center gap-1">
                      {reviewChip && <Badge tone={reviewChip.tone}>{reviewChip.text}</Badge>}
                      {visit.runs.length === 1 && visit.runs[0] && (
                        <Badge tone={RUN_TONES[visit.runs[0].status]}>
                          {t(RUN_LABELS[visit.runs[0].status])}
                        </Badge>
                      )}
                      {visit.runs.length > 1 && (
                        <Badge tone="info">{t("handoffRunCountChip", { count: visit.runs.length })}</Badge>
                      )}
                      {!reviewChip && visit.runs.length === 0 && (
                        <span className="truncate text-[11px] text-muted">
                          <IssueTime value={visit.enteredAt} />
                        </span>
                      )}
                    </div>
                  </button>
                );
              })}

              {/* Planned Future Workflow Preview Nodes */}
              {graph.plannedNodes.map(planned => {
                const rect = layout.rects.get(planned.id);
                if (!rect) return null;
                return (
                  <div
                    key={planned.id}
                    data-handoff-planned={planned.statusKey}
                    style={{ left: rect.left, top: rect.top, width: COL_WIDTH, height: NODE_HEIGHT }}
                    className="absolute grid content-between rounded-control border border-dashed border-divider bg-surface/65 p-2 opacity-80"
                  >
                    <div className="flex min-w-0 items-center justify-between gap-1.5">
                      <span className="truncate text-caption font-medium text-muted">
                        {statusName(planned.statusKey)}
                      </span>
                      <Badge tone="neutral">{t("handoffPlannedBadge")}</Badge>
                    </div>
                    <span className="truncate text-[11px] text-muted">
                      {formatRoleName(planned.actor, members, membersTruncated, agents)}
                    </span>
                  </div>
                );
              })}
            </div>
          </div>

          {selectedVisit && (
            <div
              role="region"
              aria-label={t("handoffDetailLabel")}
              className="grid gap-2 border-t border-divider bg-surface-subtle/35 px-3.5 py-2.5 text-caption"
            >
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="font-mono font-semibold text-ink">#{selectedVisit.stepNumber}</span>
                  <span className="font-semibold text-ink">{statusName(selectedVisit.statusKey)}</span>
                  <span className="text-muted">·</span>
                  <span className="text-muted">
                    {formatRoleName(selectedVisit.actor, members, membersTruncated, agents)}
                  </span>
                </div>
                <div className="flex flex-wrap items-center gap-1.5 text-muted">
                  <span>{t("handoffDetailEnteredAt")}</span>
                  <IssueTime value={selectedVisit.enteredAt} />
                  {selectedVisit.isCurrent && (
                    <Badge tone="info">{t("handoffDetailStaying")}</Badge>
                  )}
                </div>
              </div>

              {selectedVisit.reviews.map(rev => (
                <p key={rev.id} className="text-muted wrap-anywhere">
                  {rev.action === "review_returned"
                    ? t("handoffReviewReturnedChip", { round: rev.roundNo })
                    : rev.action === "review_approved"
                      ? t("handoffReviewApprovedChip", { round: rev.roundNo })
                      : t("handoffReviewSubmittedChip", { round: rev.roundNo })}
                  {rev.reason ? ` · ${rev.reason}` : ""}
                </p>
              ))}

              {selectedVisit.runs.length > 0 && (
                <div className="flex flex-wrap items-center gap-2">
                  {selectedVisit.runs.map(run => (
                    <span
                      key={run.id}
                      className="inline-flex items-center gap-1.5 rounded-control border border-divider bg-surface px-2 py-1"
                    >
                      <Badge tone={RUN_TONES[run.status]}>{t(RUN_LABELS[run.status])}</Badge>
                      {run.effectiveModel && (
                        <span className="font-mono text-[11px] text-muted">{run.effectiveModel}</span>
                      )}
                      <NavigationLink
                        href={paths.run(slug, run.id)}
                        className="text-info-ink underline"
                      >
                        {t("handoffOpenRun")}
                      </NavigationLink>
                    </span>
                  ))}
                </div>
              )}
            </div>
          )}
        </>
      )}
    </section>
  );
}
