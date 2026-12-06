import {
  issueRunsInfiniteQueryOptions,
  issueUsageQueryOptions,
  paths,
  type Agent,
  type Run,
} from "@baton/core";
import { Badge, BarChart, Button, Dialog, DialogBody, type BarChartItem } from "@baton/ui";
import { useInfiniteQuery, useQuery } from "@tanstack/react-query";
import { lazy, Suspense, useMemo, useState } from "react";
import { formatCount, formatRelativeTime, t } from "../i18n";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { useWorkspace } from "../platform/workspace-guard";
import { formatReportedCost, formatRunCost, isActiveRun, RunDuration, RunStatusBadge, runFailureMessage, runTriggerLabel } from "../runs/run-display";
import { agentName } from "../shared/actor-options";
import { LoadFeedback } from "../shared/load-feedback";
import { stripMarkdownPreview } from "../shared/markdown-preview";

const RunLogModal = lazy(() => import("../runs/run-log-modal").then(module => ({ default: module.RunLogModal })));

function buildCumulativeChart(
  runs: readonly Run[],
  fallbackIdentifier: string,
): { mode: "cost" | "tokens"; items: BarChartItem[] } {
  const chronological = [...runs].reverse();
  const hasCost = chronological.some(run => (run.costUsd ?? 0) > 0);
  if (hasCost) {
    let runningCost = 0;
    const items: BarChartItem[] = chronological.map((run, index) => {
      const stepCost = run.costUsd ?? 0;
      runningCost += stepCost;
      const ident = run.issueIdentifier ?? fallbackIdentifier;
      return {
        key: run.id,
        label: t("issueRunsChartRunLabel", { index: index + 1, identifier: ident }),
        shortLabel: `#${index + 1}`,
        value: runningCost,
        formattedValue: formatRunCost(runningCost),
        tooltipLines: [
          ...(run.startedAt || run.costUsd != null ? [t("issueRunsChartRunCost", { value: formatRunCost(run.costUsd ?? null) })] : []),
          t("issueRunsChartCumulativeCost", { value: formatRunCost(runningCost) }),
        ],
      };
    });
    return { mode: "cost", items };
  }

  let runningTokens = 0;
  const items: BarChartItem[] = chronological.map((run, index) => {
    const stepTokens = run.totalTokens ?? 0;
    runningTokens += stepTokens;
    const ident = run.issueIdentifier ?? fallbackIdentifier;
    return {
      key: run.id,
      label: t("issueRunsChartRunLabel", { index: index + 1, identifier: ident }),
      shortLabel: `#${index + 1}`,
      value: runningTokens,
      formattedValue: formatCount(runningTokens),
      tooltipLines: [
        t("issueRunsChartRunTokens", { value: formatCount(stepTokens) }),
        t("issueRunsChartCumulativeTokens", { value: formatCount(runningTokens) }),
      ],
    };
  });
  return { mode: "tokens", items };
}

export function IssueRunsDialog({
  issueId,
  issueIdentifier,
  hasSubIssues,
  initialIncludeDescendants,
  agents,
  onClose,
}: {
  issueId: string;
  issueIdentifier: string;
  hasSubIssues: boolean;
  initialIncludeDescendants: boolean;
  agents?: readonly Agent[];
  onClose: () => void;
}) {
  const api = useApi();
  const { id: wsId, slug } = useWorkspace();
  const [includeDescendants, setIncludeDescendants] = useState(initialIncludeDescendants);
  const [inspectedRun, setInspectedRun] = useState<Run | null>(null);

  const history = useInfiniteQuery(
    issueRunsInfiniteQueryOptions(
      api,
      wsId,
      issueId,
      includeDescendants ? { includeDescendants: true, limit: 25 } : { limit: 25 },
    ),
  );
  const usage = useQuery(
    issueUsageQueryOptions(api, wsId, issueId, includeDescendants ? { includeDescendants: true } : undefined),
  );

  const runs = useMemo(() => history.data?.pages.flatMap(page => page.runs) ?? [], [history.data]);
  const chart = useMemo(() => buildCumulativeChart(runs, issueIdentifier), [runs, issueIdentifier]);
  const totals = usage.data?.totals;
  const byAgent = usage.data?.byAgent ?? [];

  return (
    <>
      <Dialog
        title={t("issueRunsDialogTitle", { identifier: issueIdentifier })}
        size="xl"
        closeLabel={t("close")}
        onClose={onClose}
        headerActions={hasSubIssues ? (
          <label className="flex cursor-pointer items-center gap-1.5 rounded-control px-2 py-1 text-caption text-muted hover:bg-surface-subtle hover:text-ink">
            <input
              type="checkbox"
              checked={includeDescendants}
              onChange={event => setIncludeDescendants(event.target.checked)}
              className="size-3.5 accent-action"
            />
            <span>{t("issueRunsIncludeDescendants")}</span>
          </label>
        ) : undefined}
      >
        <DialogBody>
          <div className="grid gap-5">
            <LoadFeedback queries={[usage, history]} />
            {totals && (
              <div className="grid gap-3 sm:grid-cols-3">
                <div className="grid gap-0.5 rounded-control border border-divider bg-surface-subtle/40 px-3 py-2.5">
                  <span className="text-dense text-muted">{t("runUsageReportedCost")}</span>
                  <span className="text-heading font-semibold tabular-nums">
                    {formatReportedCost(totals.costUsd, totals.costMissingRuns > 0)}
                  </span>
                </div>
                <div className="grid gap-0.5 rounded-control border border-divider bg-surface-subtle/40 px-3 py-2.5">
                  <span className="text-dense text-muted">{t("runUsageTotal")}</span>
                  <span className="text-heading font-semibold tabular-nums">{formatCount(totals.totalTokens)}</span>
                  <span className="text-dense text-muted tabular-nums">
                    {t("runUsageInput")} {formatCount(totals.inputTokens)} · {t("runUsageOutput")} {formatCount(totals.outputTokens)}
                  </span>
                </div>
                <div className="grid gap-0.5 rounded-control border border-divider bg-surface-subtle/40 px-3 py-2.5">
                  <span className="text-dense text-muted">{t("runLogs")}</span>
                  <span className="text-heading font-semibold tabular-nums">{formatCount(totals.runCount)}</span>
                  <span className="text-dense text-muted tabular-nums">
                    {t("issueUsageRunCounts", {
                      runs: formatCount(totals.runCount),
                      retries: formatCount(totals.retryCount),
                      agents: formatCount(byAgent.length),
                    })}
                  </span>
                </div>
              </div>
            )}

            {byAgent.length > 0 && (
              <ul className="flex flex-wrap gap-2">
                {byAgent.map(row => (
                  <li
                    key={row.agentId}
                    className="inline-flex items-center gap-2 rounded-full border border-divider bg-surface px-2.5 py-1 text-caption tabular-nums"
                  >
                    <span className="font-medium text-ink">{agentName(row.agentId, agents)}</span>
                    <span className="text-muted">
                      {formatCount(row.totalTokens)} · {formatReportedCost(row.costUsd, row.costMissingRuns > 0)}
                    </span>
                  </li>
                ))}
              </ul>
            )}

            {runs.length > 0 && (
              <section className="grid gap-2">
                <h3 className="text-caption font-semibold text-muted">
                  {t(chart.mode === "cost" ? "issueRunsChartTitle" : "issueRunsChartTokensTitle")}
                </h3>
                <BarChart
                  items={chart.items}
                  height={136}
                  ariaLabel={t(chart.mode === "cost" ? "issueRunsChartTitle" : "issueRunsChartTokensTitle")}
                  emptyLabel={t("issueRunsChartEmpty")}
                  formatTick={value => (chart.mode === "cost" ? formatRunCost(value) : formatCount(Math.round(value)))}
                />
              </section>
            )}

            <section className="grid gap-2">
              {history.isSuccess && runs.length === 0 ? (
                <p className="text-caption text-muted">{t("issueRunListEmpty")}</p>
              ) : (
                <ol className="grid divide-y divide-divider rounded-control border border-divider">
                  {runs.map(run => {
                    const trigger = stripMarkdownPreview(run.triggerCommentExcerpt ?? "") || runTriggerLabel(run.triggerKind);
                    const active = isActiveRun(run.status);
                    return (
                      <li key={run.id} className="flex flex-wrap items-center justify-between gap-2 px-3 py-2 text-caption">
                        <div className="grid min-w-0 flex-1 gap-1">
                          <div className="flex min-w-0 flex-wrap items-center gap-1.5">
                            {run.status === "claimed" ? <Badge tone="info">{t("issueRunStarting")}</Badge> : <RunStatusBadge status={run.status} />}
                            {includeDescendants && run.issueIdentifier && (
                              <NavigationLink
                                variant="title"
                                href={paths.issue(slug, run.issueIdentifier)}
                                onClick={onClose}
                                title={run.issueTitle}
                                className="rounded-control bg-surface-subtle px-1.5 py-0.5 font-mono text-dense tabular-nums text-muted! hover:text-ink!"
                              >
                                {run.issueIdentifier}
                              </NavigationLink>
                            )}
                            <span className="font-medium text-ink">{agentName(run.agentId, agents)}</span>
                            <span className="truncate text-muted" title={trigger}>{trigger}</span>
                          </div>
                          <div className="flex flex-wrap items-center gap-x-2 gap-y-0.5 text-dense text-muted tabular-nums">
                            {(run.status === "failed" || run.status === "cancelled") && run.failureMessage && <span>{runFailureMessage(run.failureMessage)}</span>}
                            <span>{formatRelativeTime(run.finishedAt ?? run.startedAt ?? run.createdAt)}</span>
                            {active ? (
                              <RunDuration {...run} live startedAt={run.startedAt ?? run.claimedAt ?? run.createdAt} />
                            ) : (
                              <>
                                {run.totalTokens != null && (
                                  <span>· {t("issueRunsDialogTokensSummary", { total: formatCount(run.totalTokens) })}</span>
                                )}
                                {(run.startedAt || run.costUsd != null) && <span>· {formatRunCost(run.costUsd ?? null)}</span>}
                              </>
                            )}
                          </div>
                        </div>
                        <div className="flex shrink-0 items-center gap-1.5">
                          <Button variant="ghost" size="sm" onClick={() => setInspectedRun(run)}>
                            {t("runFullLog")}
                          </Button>
                          <NavigationLink href={paths.run(slug, run.id)} onClick={onClose} className="text-caption">
                            {t("issueRunsDialogOpenRun")}
                          </NavigationLink>
                        </div>
                      </li>
                    );
                  })}
                </ol>
              )}
              {history.hasNextPage && (
                <Button
                  variant="ghost"
                  size="sm"
                  className="justify-self-start"
                  disabled={history.isFetching}
                  loading={history.isFetchingNextPage}
                  onClick={() => { void history.fetchNextPage(); }}
                >
                  {t("issueRunListMore")}
                </Button>
              )}
            </section>
          </div>
        </DialogBody>
      </Dialog>
      {inspectedRun && (
        <Suspense fallback={null}>
          <RunLogModal runId={inspectedRun.id} initialRun={inspectedRun} onClose={() => setInspectedRun(null)} />
        </Suspense>
      )}
    </>
  );
}
