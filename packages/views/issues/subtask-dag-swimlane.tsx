"use client";

import {
  computeDagLayers,
  paths,
  type Agent,
  type Member,
  type RunStatus,
  type Status,
  type StatusCategory,
  type SubtaskGraph,
  type SubtaskGraphEdge,
  type SubtaskGraphNode,
} from "@baton/core";
import { Avatar, Badge, EmptyState, type BadgeTone } from "@baton/ui";
import { useId, useMemo, useState } from "react";
import { t, type MessageKey } from "../i18n";
import { NavigationLink } from "../platform/navigation";
import { findById, findMember } from "../shared/actor-directory";
import { statusKeyLabel, statusLabel } from "../shared/status-label";
import { actorLabel } from "./issue-display";

export interface SubtaskDagSwimlaneProps {
  graph: SubtaskGraph;
  statuses: readonly Status[];
  members: readonly Member[];
  membersTruncated?: boolean;
  agents?: readonly Agent[];
  slug: string;
}

const COL_WIDTH = 248;
const COL_GAP = 56;
const CARD_HEIGHT = 128;
const ROW_GAP = 14;
const STAGE_HEADER_HEIGHT = 36;
const CANVAS_PAD = 16;

const CATEGORY_TONES: Record<StatusCategory, BadgeTone> = {
  unstarted: "neutral",
  started: "info",
  done: "success",
  closed: "neutral",
  unknown: "neutral",
};

const RUN_STATUS_LABELS: Record<RunStatus, MessageKey> = {
  queued: "runQueued",
  claimed: "runClaimed",
  running: "runRunning",
  completed: "runCompleted",
  failed: "runFailed",
  cancelled: "runCancelled",
  unknown: "runUnknown",
};

const RUN_STATUS_TONES: Record<RunStatus, BadgeTone> = {
  queued: "neutral",
  claimed: "info",
  running: "info",
  completed: "success",
  failed: "danger",
  cancelled: "neutral",
  unknown: "neutral",
};

const EDGE_STATE_LABELS: Record<SubtaskGraphEdge["state"], MessageKey> = {
  satisfied: "dagEdgeSatisfied",
  waiting: "dagEdgeWaiting",
  cancelled: "dagEdgeCancelled",
  unknown: "dagEdgeCancelled",
};

const EDGE_STATE_TONES: Record<SubtaskGraphEdge["state"], BadgeTone> = {
  satisfied: "success",
  waiting: "warning",
  cancelled: "neutral",
  unknown: "neutral",
};

function resolveNodeStatus(statuses: readonly Status[], node: SubtaskGraphNode): { label: string; tone: BadgeTone } {
  const found = statuses.find(status => status.key === node.statusKey);
  const category: StatusCategory = found?.category ?? node.statusCategory;
  return {
    label: found ? statusLabel(found) : statusKeyLabel(node.statusKey),
    tone: CATEGORY_TONES[category],
  };
}

function isNodeRunning(node: SubtaskGraphNode): boolean {
  const runStatus = node.latestRun?.status;
  return runStatus === "running" || runStatus === "claimed" || node.statusKey === "in_progress";
}

interface NodePosition {
  stageIndex: number;
  rowIndex: number;
  left: number;
  right: number;
  top: number;
  centerY: number;
}

export function SubtaskDagSwimlane({
  graph,
  statuses,
  members,
  membersTruncated,
  agents,
  slug,
}: SubtaskDagSwimlaneProps) {
  const svgIdPrefix = useId();
  const [selectedId, setSelectedId] = useState<string | null>(null);

  const layout = useMemo(
    () => computeDagLayers(graph.nodes, graph.edges),
    [graph.nodes, graph.edges],
  );

  const nodeById = useMemo(
    () => new Map(graph.nodes.map(node => [node.id, node])),
    [graph.nodes],
  );

  const positions = useMemo(() => {
    const map = new Map<string, NodePosition>();
    layout.stages.forEach((stage, stageIndex) => {
      const left = CANVAS_PAD + stageIndex * (COL_WIDTH + COL_GAP);
      const right = left + COL_WIDTH;
      stage.nodes.forEach((node, rowIndex) => {
        const top = CANVAS_PAD + STAGE_HEADER_HEIGHT + rowIndex * (CARD_HEIGHT + ROW_GAP);
        map.set(node.id, {
          stageIndex,
          rowIndex,
          left,
          right,
          top,
          centerY: top + CARD_HEIGHT / 2,
        });
      });
    });
    return map;
  }, [layout.stages]);

  if (graph.nodes.length === 0) {
    return (
      <div className="rounded-control border border-divider bg-canvas/50 p-4">
        <EmptyState title={t("dagEmptyTitle")} description={t("dagEmptyHint")} />
      </div>
    );
  }

  const maxRows = Math.max(1, ...layout.stages.map(stage => stage.nodes.length));
  const canvasWidth = CANVAS_PAD * 2
    + layout.stages.length * COL_WIDTH
    + Math.max(0, layout.stages.length - 1) * COL_GAP;
  const canvasHeight = CANVAS_PAD * 2
    + STAGE_HEADER_HEIGHT
    + maxRows * CARD_HEIGHT
    + Math.max(0, maxRows - 1) * ROW_GAP;

  const selectedNode = selectedId ? (nodeById.get(selectedId) ?? null) : null;
  const upstreamEdges = selectedNode ? graph.edges.filter(edge => edge.toId === selectedNode.id) : [];
  const downstreamEdges = selectedNode ? graph.edges.filter(edge => edge.fromId === selectedNode.id) : [];

  const satisfiedMarkerId = `${svgIdPrefix}-arrow-satisfied`;
  const waitingMarkerId = `${svgIdPrefix}-arrow-waiting`;
  const cancelledMarkerId = `${svgIdPrefix}-arrow-cancelled`;

  return (
    <div
      role="region"
      aria-label={t("dagSwimlaneLabel")}
      className="grid overflow-hidden rounded-control border border-divider bg-surface"
    >
      {/* Summary & legend bar */}
      <div className="flex flex-wrap items-center justify-between gap-2 border-b border-divider bg-surface-subtle/40 px-3.5 py-2.5">
        <div className="flex flex-wrap items-center gap-1.5">
          <Badge tone="neutral">{t("dagStatsTotal", { count: layout.stats.total })}</Badge>
          <Badge tone="success">{t("dagStatsDone", { count: layout.stats.done })}</Badge>
          {layout.stats.running > 0 && (
            <Badge tone="info">{t("dagStatsRunning", { count: layout.stats.running })}</Badge>
          )}
          {layout.stats.waiting > 0 && (
            <Badge tone="warning">{t("dagStatsWaiting", { count: layout.stats.waiting })}</Badge>
          )}
          {layout.hasCycle && (
            <Badge tone="warning">{t("dagCycleWarning")}</Badge>
          )}
        </div>
        <div className="flex flex-wrap items-center gap-3 text-dense text-muted">
          <span className="inline-flex items-center gap-1.5">
            <span aria-hidden="true" className="inline-block h-0.5 w-4 rounded bg-success-ink" />
            <span>{t("dagEdgeSatisfied")}</span>
          </span>
          <span className="inline-flex items-center gap-1.5">
            <span aria-hidden="true" className="inline-block h-0 w-4 border-t-2 border-dashed border-warning-ink" />
            <span>{t("dagEdgeWaiting")}</span>
          </span>
          <span className="inline-flex items-center gap-1.5">
            <span aria-hidden="true" className="inline-block h-0 w-4 border-t-2 border-dotted border-border-strong" />
            <span>{t("dagEdgeCancelled")}</span>
          </span>
        </div>
      </div>

      {/* Scrollable swimlane canvas + SVG Bezier connectors */}
      <div className="overflow-x-auto bg-canvas/50">
        <div
          className="relative"
          style={{ width: canvasWidth, height: canvasHeight }}
        >
          <svg
            aria-hidden="true"
            width={canvasWidth}
            height={canvasHeight}
            viewBox={`0 0 ${canvasWidth} ${canvasHeight}`}
            className="pointer-events-none absolute inset-0"
          >
            <defs>
              <marker
                id={satisfiedMarkerId}
                viewBox="0 0 8 8"
                refX="7"
                refY="4"
                markerWidth="6"
                markerHeight="6"
                orient="auto"
              >
                <path d="M 0 1 L 7 4 L 0 7 z" className="fill-success-ink" />
              </marker>
              <marker
                id={waitingMarkerId}
                viewBox="0 0 8 8"
                refX="7"
                refY="4"
                markerWidth="6"
                markerHeight="6"
                orient="auto"
              >
                <path d="M 0 1 L 7 4 L 0 7 z" className="fill-warning-ink" />
              </marker>
              <marker
                id={cancelledMarkerId}
                viewBox="0 0 8 8"
                refX="7"
                refY="4"
                markerWidth="6"
                markerHeight="6"
                orient="auto"
              >
                <path d="M 0 1 L 7 4 L 0 7 z" className="fill-border-strong" />
              </marker>
            </defs>

            {graph.edges.map((edge, edgeIndex) => {
              const fromPos = positions.get(edge.fromId);
              const toPos = positions.get(edge.toId);
              if (!fromPos || !toPos) return null;

              const x1 = fromPos.right;
              const y1 = fromPos.centerY;
              const x2 = toPos.left;
              const y2 = toPos.centerY;

              const pathD = toPos.stageIndex > fromPos.stageIndex
                ? (() => {
                    const dx = Math.max(28, (x2 - x1) * 0.45);
                    return `M ${x1} ${y1} C ${x1 + dx} ${y1}, ${x2 - dx} ${y2}, ${x2} ${y2}`;
                  })()
                : (() => {
                    const liftY = Math.max(8, Math.min(y1, y2) - 48);
                    return `M ${x1} ${y1} C ${x1 + 36} ${liftY}, ${x2 - 36} ${liftY}, ${x2} ${y2}`;
                  })();

              const isHighlighted = selectedNode
                ? edge.fromId === selectedNode.id || edge.toId === selectedNode.id
                : true;

              const strokeClass = edge.state === "satisfied"
                ? "stroke-success-ink"
                : edge.state === "waiting"
                  ? "stroke-warning-ink"
                  : "stroke-border-strong";
              const dashArray = edge.state === "waiting"
                ? "6 4"
                : edge.state === "satisfied"
                  ? undefined
                  : "2 3";
              const markerId = edge.state === "satisfied"
                ? satisfiedMarkerId
                : edge.state === "waiting"
                  ? waitingMarkerId
                  : cancelledMarkerId;

              return (
                <path
                  key={`${edge.fromId}->${edge.toId}-${edgeIndex}`}
                  d={pathD}
                  fill="none"
                  strokeDasharray={dashArray}
                  strokeWidth={isHighlighted && selectedNode ? 2.5 : 2}
                  markerEnd={`url(#${markerId})`}
                  data-dag-edge={`${edge.fromId}->${edge.toId}`}
                  data-edge-state={edge.state}
                  className={`${strokeClass} transition-opacity ${isHighlighted ? "opacity-100" : "opacity-30"}`}
                />
              );
            })}
          </svg>

          {/* Stage columns */}
          {layout.stages.map((stage, stageIndex) => {
            const left = CANVAS_PAD + stageIndex * (COL_WIDTH + COL_GAP);
            const stageNumber = stage.stage + 1;
            return (
              <div
                key={stage.stage}
                data-dag-stage={stageNumber}
                style={{ left, top: CANVAS_PAD, width: COL_WIDTH }}
                className="absolute grid content-start"
              >
                <div
                  style={{ height: STAGE_HEADER_HEIGHT }}
                  className="flex items-center justify-between px-1 pb-2"
                >
                  <span className="text-caption font-semibold tracking-tight text-muted">
                    {t("dagStageLabel", { stage: stageNumber })}
                  </span>
                  <span className="rounded-full bg-surface-subtle px-2 py-0.5 text-dense font-medium text-muted tabular-nums ring-1 ring-inset ring-divider">
                    {stage.nodes.length}
                  </span>
                </div>

                <div className="grid" style={{ gap: ROW_GAP }}>
                  {stage.nodes.map(node => {
                    const isSelected = selectedNode?.id === node.id;
                    const running = isNodeRunning(node);
                    const { label: statusText, tone: statusTone } = resolveNodeStatus(statuses, node);
                    const assignee = node.assignee;
                    const assigneeText = actorLabel(assignee, members, membersTruncated, agents);
                    const assigneeAgent = assignee?.type === "agent" ? findById(agents, assignee.id) : undefined;
                    const assigneeMember = assignee?.type === "member" ? findMember(members, assignee.id) : undefined;
                    const run = node.latestRun;
                    const hasVerification = Boolean(run && run.verificationTotal > 0);
                    const verificationAllPassed = Boolean(
                      run && run.verificationTotal > 0 && run.verificationPassed >= run.verificationTotal,
                    );
                    const hasFailover = Boolean(run && run.routeIndex > 0);

                    return (
                      <button
                        key={node.id}
                        type="button"
                        aria-pressed={isSelected}
                        data-dag-node-id={node.id}
                        onClick={() => setSelectedId(node.id)}
                        style={{ height: CARD_HEIGHT }}
                        className={`flex w-full cursor-pointer flex-col justify-between overflow-hidden rounded-panel border bg-surface p-3 text-left transition-[border-color,box-shadow] duration-(--duration-micro) focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action ${
                          isSelected
                            ? "border-action ring-2 ring-action/25 shadow-sm"
                            : "border-divider shadow-2xs hover:border-border-strong hover:shadow-xs"
                        }`}
                      >
                        <div className="flex min-w-0 items-center justify-between gap-1.5">
                          <div className="flex min-w-0 items-center gap-1.5">
                            {running && (
                              <span
                                data-dag-running="true"
                                title={t("issueSubIssueRunning")}
                                aria-label={t("issueSubIssueRunning")}
                                className="relative inline-flex size-2 shrink-0"
                              >
                                <span aria-hidden="true" className="absolute inline-flex h-full w-full animate-ping rounded-full bg-info-ink opacity-75 motion-reduce:animate-none" />
                                <span aria-hidden="true" className="relative inline-flex size-2 rounded-full bg-info-ink" />
                              </span>
                            )}
                            <span className="truncate font-mono text-dense font-medium text-muted tabular-nums">
                              {node.identifier || node.id}
                            </span>
                          </div>
                          <Badge tone={statusTone}>{statusText}</Badge>
                        </div>

                        <p className="line-clamp-2 text-control font-medium text-ink wrap-anywhere">
                          {node.title}
                        </p>

                        <div className="flex min-w-0 flex-wrap items-center justify-between gap-1.5">
                          <span className="inline-flex min-w-0 items-center gap-1.5 text-dense text-muted">
                            {assignee && assigneeText !== t("issueMemberUnavailable") && (
                              <Avatar
                                name={assigneeText}
                                size="xs"
                                kind={assignee.type === "agent" ? "agent" : assignee.type === "squad" ? "squad" : "member"}
                                avatar={assigneeAgent?.avatar ?? assigneeMember?.avatar}
                                seed={assignee.id}
                                isChiefOfStaff={assigneeAgent?.isChiefOfStaff}
                              />
                            )}
                            <span className="truncate">{assigneeText}</span>
                          </span>

                          {(hasVerification || hasFailover) && (
                            <span className="inline-flex shrink-0 flex-wrap items-center gap-1">
                              {hasVerification && run && (
                                <Badge tone={verificationAllPassed ? "success" : "warning"}>
                                  {t("dagVerificationBadge", {
                                    passed: run.verificationPassed,
                                    total: run.verificationTotal,
                                  })}
                                </Badge>
                              )}
                              {hasFailover && run && (
                                <Badge tone="warning">
                                  {t("dagFailoverBadge", { index: run.routeIndex })}
                                </Badge>
                              )}
                            </span>
                          )}
                        </div>
                      </button>
                    );
                  })}
                </div>
              </div>
            );
          })}
        </div>
      </div>

      {/* Bottom interactive detail bar */}
      {selectedNode ? (
        <div
          role="region"
          aria-label={t("dagDetailBarLabel")}
          className="grid gap-3 border-t border-divider bg-surface-subtle/35 p-3.5"
        >
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex min-w-0 flex-wrap items-center gap-2">
              <span className="font-mono text-caption font-semibold text-muted tabular-nums">
                {selectedNode.identifier || selectedNode.id}
              </span>
              <span className="font-medium text-ink wrap-anywhere">{selectedNode.title}</span>
              <Badge tone={resolveNodeStatus(statuses, selectedNode).tone}>
                {resolveNodeStatus(statuses, selectedNode).label}
              </Badge>
            </div>
            <div className="flex flex-wrap items-center gap-3 text-caption">
              <NavigationLink href={paths.issue(slug, selectedNode.identifier || selectedNode.id)}>
                {t("dagOpenSubIssue")}
              </NavigationLink>
              {selectedNode.latestRun && (
                <NavigationLink href={paths.run(slug, selectedNode.latestRun.id)}>
                  {t("dagOpenLatestRun")}
                </NavigationLink>
              )}
            </div>
          </div>

          <div className="grid gap-3 border-t border-divider/70 pt-2.5 sm:grid-cols-3">
            {/* Upstream dependencies */}
            <div className="grid content-start gap-1.5">
              <p className="text-dense font-medium text-muted">{t("dagDetailUpstream")}</p>
              {upstreamEdges.length > 0 ? (
                <div className="flex flex-wrap gap-1.5">
                  {upstreamEdges.map((edge, idx) => {
                    const blocker = nodeById.get(edge.fromId);
                    return (
                      <button
                        key={`${edge.fromId}-${idx}`}
                        type="button"
                        onClick={() => setSelectedId(edge.fromId)}
                        className="inline-flex cursor-pointer items-center gap-1 rounded-control border border-divider bg-surface px-2 py-0.5 text-dense text-ink transition-colors hover:border-border-strong"
                      >
                        <span className="font-mono">{blocker?.identifier || edge.fromId}</span>
                        <Badge tone={EDGE_STATE_TONES[edge.state]}>
                          {t(EDGE_STATE_LABELS[edge.state])}
                        </Badge>
                      </button>
                    );
                  })}
                </div>
              ) : (
                <span className="text-caption text-muted">{t("dagDetailNoDeps")}</span>
              )}
            </div>

            {/* Downstream dependencies */}
            <div className="grid content-start gap-1.5">
              <p className="text-dense font-medium text-muted">{t("dagDetailDownstream")}</p>
              {downstreamEdges.length > 0 ? (
                <div className="flex flex-wrap gap-1.5">
                  {downstreamEdges.map((edge, idx) => {
                    const dependent = nodeById.get(edge.toId);
                    return (
                      <button
                        key={`${edge.toId}-${idx}`}
                        type="button"
                        onClick={() => setSelectedId(edge.toId)}
                        className="inline-flex cursor-pointer items-center gap-1 rounded-control border border-divider bg-surface px-2 py-0.5 text-dense text-ink transition-colors hover:border-border-strong"
                      >
                        <span className="font-mono">{dependent?.identifier || edge.toId}</span>
                        <Badge tone={EDGE_STATE_TONES[edge.state]}>
                          {t(EDGE_STATE_LABELS[edge.state])}
                        </Badge>
                      </button>
                    );
                  })}
                </div>
              ) : (
                <span className="text-caption text-muted">{t("dagDetailNoDeps")}</span>
              )}
            </div>

            {/* Latest run summary */}
            <div className="grid content-start gap-1.5">
              <p className="text-dense font-medium text-muted">{t("dagDetailLatestRun")}</p>
              {selectedNode.latestRun ? (
                <div className="flex flex-wrap items-center gap-1.5 text-caption">
                  <Badge tone={RUN_STATUS_TONES[selectedNode.latestRun.status]}>
                    {t(RUN_STATUS_LABELS[selectedNode.latestRun.status])}
                  </Badge>
                  {selectedNode.latestRun.effectiveModel && (
                    <span className="font-mono text-dense text-muted">
                      {t("dagDetailModel", { model: selectedNode.latestRun.effectiveModel })}
                    </span>
                  )}
                  {selectedNode.latestRun.routeIndex > 0 && (
                    <Badge tone="warning">
                      {t("dagFailoverBadge", { index: selectedNode.latestRun.routeIndex })}
                    </Badge>
                  )}
                  {selectedNode.latestRun.verificationTotal > 0 && (
                    <Badge
                      tone={selectedNode.latestRun.verificationPassed >= selectedNode.latestRun.verificationTotal
                        ? "success"
                        : "warning"}
                    >
                      {t("dagVerificationBadge", {
                        passed: selectedNode.latestRun.verificationPassed,
                        total: selectedNode.latestRun.verificationTotal,
                      })}
                    </Badge>
                  )}
                  {(selectedNode.latestRun.diffFiles > 0
                    || selectedNode.latestRun.diffAdditions > 0
                    || selectedNode.latestRun.diffDeletions > 0) && (
                    <span className="inline-flex items-center gap-1 font-mono text-dense tabular-nums">
                      <span className="text-muted">
                        {t("dagDetailDiffFiles", { count: selectedNode.latestRun.diffFiles })}
                      </span>
                      <span className="text-success-ink">{`+${selectedNode.latestRun.diffAdditions}`}</span>
                      <span className="text-danger-ink">{`-${selectedNode.latestRun.diffDeletions}`}</span>
                    </span>
                  )}
                </div>
              ) : (
                <span className="text-caption text-muted">{t("dagDetailNoRun")}</span>
              )}
            </div>
          </div>
        </div>
      ) : (
        <div className="border-t border-divider bg-surface-subtle/25 px-3.5 py-2 text-caption text-muted">
          {t("dagSelectHint")}
        </div>
      )}
    </div>
  );
}
