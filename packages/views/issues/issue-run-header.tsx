import { activeIssueRunsQueryOptions, paths, useStartDeferredIssueMutation, type Agent, type IssueDetail, type Run } from "@baton/core";
import { Avatar, Button, Callout, popoverEnterClassName, StatusDot } from "@baton/ui";
import { useQueries } from "@tanstack/react-query";
import { lazy, Suspense, useEffect, useId, useRef, useState } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { useIsGuest, useWorkspace } from "../platform/workspace-guard";
import { RunDuration, RunStatusBadge, RunStopButton, RunWaitReasonText, runTriggerLabel } from "../runs/run-display";
import { findById } from "../shared/actor-directory";
import { agentName } from "../shared/actor-options";
import { errorMessage } from "../shared/error-message";

const RunLogModal = lazy(() => import("../runs/run-log-modal").then(module => ({ default: module.RunLogModal })));

const ACTIVE_STATUSES = ["running", "claimed", "queued"] as const;
const STATUS_ORDER: Record<string, number> = { running: 0, claimed: 1, queued: 2 };

export default function IssueRunHeader({ issue, agents }: { issue: IssueDetail; agents?: readonly Agent[] }) {
  const api = useApi();
  const { id, slug } = useWorkspace();
  // A guest sees that agents work on the issue, not their logs, and cannot start or stop them.
  const guest = useIsGuest();
  const popoverId = useId();
  const containerRef = useRef<HTMLDivElement>(null);
  const [open, setOpen] = useState(false);
  const [inspectedRun, setInspectedRun] = useState<Run | null>(null);

  const queries = useQueries({
    queries: ACTIVE_STATUSES.map(status => activeIssueRunsQueryOptions(api, id, issue.id, status)),
  });

  const byId = new Map<string, Run>();
  for (const query of queries) {
    for (const run of query.data ?? []) {
      const prev = byId.get(run.id);
      if (!prev || Date.parse(run.updatedAt) >= Date.parse(prev.updatedAt)) {
        byId.set(run.id, run);
      }
    }
  }
  const runs = [...byId.values()].sort((a, b) => {
    const order = (STATUS_ORDER[a.status] ?? 9) - (STATUS_ORDER[b.status] ?? 9);
    if (order !== 0) return order;
    return Date.parse(b.createdAt) - Date.parse(a.createdAt);
  });

  const workingRuns = runs.filter(run => run.status === "running" || run.status === "claimed");
  const isWorking = workingRuns.length > 0;
  const primaryRuns = isWorking ? workingRuns : runs;
  const uniqueAgentIds = [...new Set(primaryRuns.map(run => run.agentId))];

  const start = useStartDeferredIssueMutation(api, id);

  useEffect(() => {
    if (!open) return;
    function onPointerDown(event: PointerEvent) {
      if (event.target instanceof Node && !containerRef.current?.contains(event.target)) {
        setOpen(false);
      }
    }
    function onKeyDown(event: KeyboardEvent) {
      if (event.key === "Escape") setOpen(false);
    }
    document.addEventListener("pointerdown", onPointerDown);
    document.addEventListener("keydown", onKeyDown);
    return () => {
      document.removeEventListener("pointerdown", onPointerDown);
      document.removeEventListener("keydown", onKeyDown);
    };
  }, [open]);

  if (open && runs.length === 0) {
    setOpen(false);
  }

  let chipLabel = "";
  if (runs.length > 0) {
    const firstName = agentName(uniqueAgentIds[0] ?? runs[0]!.agentId, agents);
    if (isWorking) {
      chipLabel = uniqueAgentIds.length === 1
        ? t("issueAgentWorking", { name: firstName })
        : t("issueAgentsWorking", { count: uniqueAgentIds.length });
    } else {
      chipLabel = uniqueAgentIds.length === 1
        ? t("issueAgentQueued", { name: firstName })
        : t("issueAgentsQueued", { count: uniqueAgentIds.length });
    }
  }

  return (
    <>
      {runs.length > 0 && (
        <div ref={containerRef} className="relative inline-flex" aria-live="polite">
          <button
            type="button"
            aria-expanded={open}
            aria-controls={open ? popoverId : undefined}
            onClick={() => setOpen(prev => !prev)}
            className={`inline-flex min-h-7 cursor-pointer items-center gap-1.5 rounded-full border px-2.5 py-0.5 text-caption font-medium transition-colors focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action ${
              isWorking
                ? "border-info-ink/25 bg-info-surface text-info-ink hover:bg-info-surface/80"
                : "border-divider bg-surface-subtle text-muted hover:text-ink"
            }`}
          >
            <StatusDot tone={isWorking ? "busy" : "offline"} pulse={isWorking} />
            <span className="flex -space-x-1">
              {uniqueAgentIds.slice(0, 3).map(agentId => {
                const record = findById(agents, agentId);
                return (
                  <Avatar
                    key={agentId}
                    size="xs"
                    kind="agent"
                    name={agentName(agentId, agents)}
                    avatar={record?.avatar}
                    seed={agentId}
                    isChiefOfStaff={record?.isChiefOfStaff}
                  />
                );
              })}
            </span>
            <span className="max-w-44 truncate">{chipLabel}</span>
          </button>

          {open && (
            <div
              id={popoverId}
              role="region"
              aria-label={t("issueActiveRunsTitle")}
              className={`absolute end-0 top-full z-40 mt-1.5 grid w-80 max-w-[calc(100vw-1.5rem)] gap-2 rounded-panel border border-divider bg-surface p-3 shadow-(--shadow-popover) ${popoverEnterClassName({ origin: "origin-top-right" })}`}
            >
              <div className="flex items-center justify-between gap-2 border-b border-divider pb-2">
                <span className="text-caption font-semibold text-ink">{t("issueActiveRunsTitle")}</span>
                <span className="text-dense tabular-nums text-muted">{runs.length}</span>
              </div>
              <ul className="grid max-h-72 gap-2 overflow-y-auto">
                {runs.map(run => {
                  const record = findById(agents, run.agentId);
                  const name = agentName(run.agentId, agents);
                  return (
                    <li
                      key={run.id}
                      className="grid gap-1.5 rounded-control border border-divider/80 bg-surface-subtle/40 p-2.5 text-caption"
                    >
                      <div className="flex items-center justify-between gap-2">
                        <span className="inline-flex min-w-0 items-center gap-1.5 font-medium text-ink">
                          <Avatar
                            size="xs"
                            kind="agent"
                            name={name}
                            avatar={record?.avatar}
                            seed={run.agentId}
                            isChiefOfStaff={record?.isChiefOfStaff}
                          />
                          <span className="truncate">{name}</span>
                        </span>
                        <RunStatusBadge status={run.status} />
                      </div>
                      <div className="flex flex-wrap items-center gap-x-2 gap-y-0.5 text-dense text-muted">
                        <span>{runTriggerLabel(run.triggerKind)}</span>
                        <span aria-hidden="true">·</span>
                        <span className="tabular-nums">
                          <RunDuration {...run} live startedAt={run.startedAt ?? run.claimedAt ?? run.createdAt} />
                        </span>
                      </div>
                      <RunWaitReasonText {...run} />
                      {!guest && <div className="flex flex-wrap items-center gap-1.5 pt-0.5">
                        <Button
                          variant="secondary"
                          size="sm"
                          className="min-h-7 px-2 text-dense"
                          onClick={() => {
                            setOpen(false);
                            setInspectedRun(run);
                          }}
                        >
                          {t("runFullLog")}
                        </Button>
                        <NavigationLink href={paths.run(slug, run.id)} className="text-dense">
                          {t("runViewLogs")}
                        </NavigationLink>
                        <div className="ms-auto">
                          <RunStopButton run={run} size="sm" />
                        </div>
                      </div>}
                    </li>
                  );
                })}
              </ul>
            </div>
          )}
        </div>
      )}

      {issue.startDeferred && !guest && (
        <div className="grid gap-1">
          <Button size="sm" variant="secondary" loading={start.isPending} onClick={() => start.mutate(issue.id)}>
            {t("issueStartDeferred")}
          </Button>
          {start.isError && <Callout tone="warning" role="alert">{errorMessage(start.error)}</Callout>}
        </div>
      )}

      {inspectedRun && (
        <Suspense fallback={null}>
          <RunLogModal runId={inspectedRun.id} initialRun={inspectedRun} onClose={() => setInspectedRun(null)} />
        </Suspense>
      )}
    </>
  );
}
