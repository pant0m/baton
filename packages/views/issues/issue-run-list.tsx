import { issueRunsInfiniteQueryOptions, paths, type Agent, type Run } from "@baton/core";
import { Badge, Button, ExpandSidebarIcon } from "@baton/ui";
import { useInfiniteQuery } from "@tanstack/react-query";
import { lazy, Suspense, useState, type ReactNode } from "react";
import { formatRelativeTime, t } from "../i18n";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { useWorkspace } from "../platform/workspace-guard";
import { formatRunCost, isActiveRun, RunDuration, RunStatusBadge, RunStopButton, runFailureMessage, runTriggerLabel } from "../runs/run-display";
import { LoadFeedback } from "../shared/load-feedback";
import { stripMarkdownPreview } from "../shared/markdown-preview";
import { RememberedIssueSection, SidebarSection } from "./issue-section";

const IssueUsageSection = lazy(() => import("./issue-usage").then(module => ({ default: module.IssueUsageSection })));
const IssueRunsDialog = lazy(() => import("./issue-runs-dialog").then(module => ({ default: module.IssueRunsDialog })));
const RunLogModal = lazy(() => import("../runs/run-log-modal").then(module => ({ default: module.RunLogModal })));

const RECENT_PAST_LIMIT = 3;

export default function IssueRunList({
  issueId,
  issueIdentifier,
  hasSubIssues = false,
  agents,
  children,
}: {
  issueId: string;
  issueIdentifier?: string;
  hasSubIssues?: boolean;
  agents?: readonly Agent[];
  children?: ReactNode;
}) {
  const api = useApi();
  const { id, slug } = useWorkspace();
  const [showAllPast, setShowAllPast] = useState(false);
  const [includeDescendants, setIncludeDescendants] = useState(false);
  const [dialogOpen, setDialogOpen] = useState(false);
  const [inspectedRun, setInspectedRun] = useState<Run | null>(null);
  const effectiveDescendants = hasSubIssues && includeDescendants;
  const history = useInfiniteQuery(
    issueRunsInfiniteQueryOptions(
      api,
      id,
      issueId,
      effectiveDescendants ? { includeDescendants: true } : undefined,
    ),
  );
  const runs = history.data?.pages.flatMap(page => page.runs) ?? [];
  const firstAssignment = history.hasNextPage ? undefined : runs.filter(run => run.triggerKind === "assign").at(-1)?.id;
  const activeRuns = runs.filter(run => isActiveRun(run.status));
  const pastRuns = runs.filter(run => !isActiveRun(run.status));
  const visiblePastRuns = showAllPast ? pastRuns : pastRuns.slice(0, RECENT_PAST_LIMIT);
  const visibleRuns = [...activeRuns, ...visiblePastRuns];

  return (
    <SidebarSection
      title={t("runLogs")}
      count={runs.length}
      actions={(runs.length > 0 || hasSubIssues) ? (
        <div className="flex items-center gap-1">
          <Button
            variant="ghost"
            size="sm"
            className="min-h-6 px-1.5 text-dense"
            onClick={() => setDialogOpen(true)}
          >
            {t("issueRunsDialogOpen")}
          </Button>
          {runs[0] && (
            <NavigationLink href={paths.run(slug, runs[0].id)} aria-label={t("issueRunOpenLatest")} title={t("issueRunOpenLatest")}>
              <ExpandSidebarIcon />
            </NavigationLink>
          )}
        </div>
      ) : undefined}
    >
      {children}
      {hasSubIssues && (
        <label className="flex w-fit cursor-pointer items-center gap-1.5 px-1 text-caption text-muted hover:text-ink">
          <input
            type="checkbox"
            checked={includeDescendants}
            onChange={event => setIncludeDescendants(event.target.checked)}
            className="size-3.5 accent-action"
          />
          <span>{t("issueRunsIncludeDescendants")}</span>
        </label>
      )}
      <LoadFeedback queries={[history]} />
      {visibleRuns.length > 0 && (
        <ol className="grid divide-y divide-divider">
          {visibleRuns.map(run => {
            const trigger = stripMarkdownPreview(run.triggerCommentExcerpt ?? "") ||
              (run.id === firstAssignment ? t("issueFirstRun") : runTriggerLabel(run.triggerKind));
            const active = isActiveRun(run.status);
            return (
              <li key={run.id} className="grid min-w-0 gap-1 py-1.5 first:pt-0">
                <NavigationLink
                  href={paths.run(slug, run.id)}
                  variant="title"
                  className="grid w-full min-w-0 gap-1 rounded-control px-1 py-0.5 hover:bg-surface-subtle"
                >
                  <span className="flex min-w-0 items-center gap-1.5">
                    {effectiveDescendants && run.issueIdentifier && (
                      <span
                        title={run.issueTitle}
                        className="shrink-0 rounded-control bg-surface-subtle px-1.5 py-0.5 font-mono text-dense leading-none tabular-nums text-muted ring-1 ring-inset ring-divider"
                      >
                        {run.issueIdentifier}
                      </span>
                    )}
                    <span className="truncate text-caption font-medium" title={trigger}>{trigger}</span>
                  </span>
                  <span className="flex min-w-0 flex-wrap items-center gap-x-1.5 gap-y-1 text-caption text-muted">
                    {run.status === "claimed" ? <Badge tone="info">{t("issueRunStarting")}</Badge> : <RunStatusBadge status={run.status} />}
                    {(run.status === "failed" || run.status === "cancelled") && run.failureMessage && <span>{runFailureMessage(run.failureMessage)}</span>}
                    {run.status === "completed" && run.finishedAt && <span>· {formatRelativeTime(run.finishedAt)}</span>}
                    <span className="ms-auto tabular-nums">
                      {active ? <RunDuration {...run} live startedAt={run.startedAt ?? run.claimedAt ?? run.createdAt} />
                        : (run.startedAt || run.costUsd != null) && formatRunCost(run.costUsd ?? null)}
                    </span>
                  </span>
                </NavigationLink>
                {active && (
                  <div className="flex flex-wrap items-center gap-1.5 px-1">
                    <Button
                      variant="ghost"
                      size="sm"
                      className="min-h-6 px-1.5 text-dense"
                      onClick={() => setInspectedRun(run)}
                    >
                      {t("runFullLog")}
                    </Button>
                    <RunStopButton run={run} size="sm" />
                  </div>
                )}
              </li>
            );
          })}
        </ol>
      )}
      {history.isSuccess && runs.length === 0 && <p className="text-caption text-muted">{t("issueRunListEmpty")}</p>}
      <div className="flex flex-wrap items-center gap-2">
        {pastRuns.length > RECENT_PAST_LIMIT && (
          <Button
            variant="ghost"
            size="sm"
            className="justify-self-start text-caption"
            onClick={() => setShowAllPast(prev => !prev)}
          >
            {showAllPast
              ? t("issueRunListShowRecent", { count: RECENT_PAST_LIMIT })
              : t("issueRunListShowAll", { count: pastRuns.length })}
          </Button>
        )}
        {history.hasNextPage && (showAllPast || pastRuns.length <= RECENT_PAST_LIMIT) && (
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
      </div>
      <RememberedIssueSection name="usage" label={t("issueRunUsage")}>
        <IssueUsageSection issueId={issueId} agents={agents} includeDescendants={effectiveDescendants} />
      </RememberedIssueSection>
      {dialogOpen && (
        <Suspense fallback={null}>
          <IssueRunsDialog
            issueId={issueId}
            issueIdentifier={issueIdentifier ?? issueId}
            hasSubIssues={hasSubIssues}
            initialIncludeDescendants={effectiveDescendants}
            agents={agents}
            onClose={() => setDialogOpen(false)}
          />
        </Suspense>
      )}
      {inspectedRun && (
        <Suspense fallback={null}>
          <RunLogModal runId={inspectedRun.id} initialRun={inspectedRun} onClose={() => setInspectedRun(null)} />
        </Suspense>
      )}
    </SidebarSection>
  );
}
