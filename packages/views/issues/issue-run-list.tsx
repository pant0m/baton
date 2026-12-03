import { issueRunsInfiniteQueryOptions, issueUsageQueryOptions, paths } from "@baton/core";
import { Badge, Button, ExpandSidebarIcon } from "@baton/ui";
import { useInfiniteQuery, useQuery } from "@tanstack/react-query";
import { useId } from "react";
import { formatRelativeTime, t } from "../i18n";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { useWorkspace } from "../platform/workspace-guard";
import { formatReportedCost, formatRunCost, isActiveRun, RunDuration, RunStatusBadge, runTriggerLabel } from "../runs/run-display";
import { LoadFeedback } from "../shared/load-feedback";
import { stripMarkdownPreview } from "../shared/markdown-preview";

export default function IssueRunList({ issueId }: { issueId: string }) {
  const api = useApi();
  const { id, slug } = useWorkspace();
  const heading = useId();
  const history = useInfiniteQuery(issueRunsInfiniteQueryOptions(api, id, issueId));
  const usage = useQuery(issueUsageQueryOptions(api, id, issueId));
  const runs = history.data?.pages.flatMap(page => page.runs) ?? [];
  const totals = usage.data?.totals;
  const firstAssignment = history.hasNextPage ? undefined : runs.filter(run => run.triggerKind === "assign").at(-1)?.id;
  return <section aria-labelledby={heading} className="grid gap-2 border-t border-divider pt-3">
    <div className="flex flex-wrap items-center justify-between gap-x-2 gap-y-1">
      <h3 id={heading} className="text-control font-semibold text-muted">{t("runLogs")}</h3>
      <div className="flex items-center gap-2">
        {totals && totals.runCount > 0 && <span className="text-caption text-muted tabular-nums">
          {formatReportedCost(totals.costUsd, totals.costMissingRuns > 0)}
        </span>}
        {runs[0] && <NavigationLink href={paths.run(slug, runs[0].id)} aria-label={t("issueRunOpenLatest")} title={t("issueRunOpenLatest")}>
          <ExpandSidebarIcon />
        </NavigationLink>}
      </div>
    </div>
    <LoadFeedback queries={[history]} />
    {runs.length > 0 && <ol className="grid divide-y divide-divider">
      {runs.map(run => {
        const trigger = stripMarkdownPreview(run.triggerCommentExcerpt ?? "") ||
          (run.id === firstAssignment ? t("issueFirstRun") : runTriggerLabel(run.triggerKind));
        return <li key={run.id} className="min-w-0">
          <NavigationLink href={paths.run(slug, run.id)} variant="title"
            className="grid w-full min-w-0 gap-1 rounded-control px-1 py-1.5 hover:bg-surface-subtle">
            <span className="truncate text-caption font-medium" title={trigger}>{trigger}</span>
            <span className="flex min-w-0 flex-wrap items-center gap-x-1.5 gap-y-1 text-caption text-muted">
              {run.status === "claimed" ? <Badge tone="info">{t("issueRunStarting")}</Badge> : <RunStatusBadge status={run.status} />}
              {run.status === "completed" && run.finishedAt && <span>· {formatRelativeTime(run.finishedAt)}</span>}
              <span className="ms-auto tabular-nums">
                {isActiveRun(run.status) ? <RunDuration {...run} live startedAt={run.startedAt ?? run.claimedAt ?? run.createdAt} />
                  : formatRunCost(run.costUsd ?? null)}
              </span>
            </span>
          </NavigationLink>
        </li>;
      })}
    </ol>}
    {history.isSuccess && runs.length === 0 && <p className="text-caption text-muted">{t("issueRunListEmpty")}</p>}
    {history.hasNextPage && <Button variant="ghost" size="sm" className="justify-self-start" disabled={history.isFetching}
      loading={history.isFetchingNextPage} onClick={() => { void history.fetchNextPage(); }}>{t("issueRunListMore")}</Button>}
  </section>;
}
