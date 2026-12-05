"use client";

import { assembleRunLog, chatRunEventsQueryOptions, runEventsQueryOptions, type Run } from "@baton/core";
import { Button, StatusDot } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { lazy, Suspense, useId, useMemo, useState, type ReactNode } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useIsGuest, useWorkspace } from "../platform/workspace-guard";
import { isActiveRun } from "./run-timing";
import { describeVisibleStep, formatActionLine, isVisibleStep, StepKindChip } from "./run-live-step";

const RunLiveSteps = lazy(() => import("./run-live-steps"));

export function RunLiveActivity({ run, chatId, onOpenFullLog, thread }: {
  run: Pick<Run, "id" | "status">;
  chatId?: string;
  onOpenFullLog: () => void;
  thread?: { agent: ReactNode; actions: ReactNode };
}) {
  const api = useApi();
  const { id: workspaceId } = useWorkspace();
  // A guest sees that the run is active, not its steps.
  const guest = useIsGuest();
  const panelId = useId();
  const [expanded, setExpanded] = useState(false);
  const isRunning = run.status === "running";
  const eventsQuery = useQuery({
    ...(chatId ? chatRunEventsQueryOptions(api, workspaceId, chatId, run.id) : runEventsQueryOptions(api, workspaceId, run.id)),
    enabled: isRunning && !guest,
    refetchInterval: isRunning ? (chatId ? 2_000 : 4_000) : false,
  });

  const visibleSteps = useMemo(() => assembleRunLog(eventsQuery.data?.events ?? []).filter(isVisibleStep), [eventsQuery.data?.events]);
  if (!isActiveRun(run.status)) return null;

  const newestFirst = [...visibleSteps].reverse();
  const activeTool = newestFirst.find(step => step.kind === "tool" && !step.end);
  const latest = activeTool ?? (thread && newestFirst.find(step => step.kind === "tool")) ?? newestFirst[0];
  const info = latest && describeVisibleStep(latest);
  const latestLine = info && formatActionLine(info.title, info.subtitle);
  const fallback = run.status === "queued" ? "runLiveQueued"
    : run.status === "claimed" ? thread ? "issueRunPreparing" : "runLiveClaimed"
    : thread ? "issueRunAwaitingAgent" : "runLiveAwaitingOutput";
  const completedCount = visibleSteps.filter(step => step.kind !== "tool" || Boolean(step.end)).length;

  return <div className="grid min-w-0 gap-2 rounded-control border border-divider/80 bg-canvas/70 px-2.5 py-2">
    <div className="flex min-w-0 flex-wrap items-center justify-between gap-x-3 gap-y-1">
      {thread?.agent}
      <div className="flex min-w-0 flex-1 items-center gap-2 text-caption">
        {thread && run.status !== "queued" ?
          <span aria-hidden="true" className="size-3 shrink-0 animate-spin rounded-spinner border-2 border-info-ink border-r-transparent motion-reduce:animate-none" />
          : <StatusDot tone={run.status === "queued" ? "offline" : "busy"} pulse={run.status !== "queued"} />}
        {latest && info ? <>
          {!activeTool && <StepKindChip step={latest} category={info.category} />}
          <p className="min-w-0 truncate text-ink" title={latestLine}>
            {activeTool && <span className="text-muted">{t("runLiveExecutingPrefix")}</span>}
            <span className={latest.kind === "tool" ? "font-mono" : undefined}>{latestLine}</span>
          </p>
        </> : <p className="truncate text-muted">{t(fallback)}</p>}
      </div>
      <div className="flex flex-wrap items-center gap-2">
        {thread?.actions}
        {visibleSteps.length > 0 && <>
          {!thread && <span className="rounded-full bg-surface-subtle px-2 py-0.5 text-dense text-muted tabular-nums">
            {completedCount > 0 ? t("runLiveCompletedSteps", { count: completedCount }) : t("runLiveStepCount", { count: visibleSteps.length })}
          </span>}
          <Button variant="ghost" size="sm" aria-expanded={expanded} aria-controls={panelId}
            onClick={() => setExpanded(value => !value)}>{t(expanded ? "runLiveCollapse" : "runLiveExpand")}</Button>
        </>}
      </div>
    </div>
    {expanded && visibleSteps.length > 0 && <Suspense fallback={null}>
      <RunLiveSteps panelId={panelId} steps={visibleSteps} onOpenFullLog={onOpenFullLog} />
    </Suspense>}
  </div>;
}
