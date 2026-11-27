"use client";

import type { Agent, RunList } from "@baton/core";
import { Badge, Button } from "@baton/ui";
import { useId, type ReactNode } from "react";
import { agentName } from "../agents/actor-options";
import { format, t } from "../i18n";
import { IssueTime } from "../issues/issue-display";
import { isActiveRun, runFailureKind, runFailureMessage, RunLogsLink, RunStatusBadge, RunStopButton, runTriggerLabel } from "./run-display";

export function RunListSection({ slug, runs, agents, feedback, loadMore, fetching, loadingMore }: {
  slug: string;
  runs?: RunList;
  agents?: readonly Agent[];
  feedback?: ReactNode;
  loadMore: () => void;
  fetching: boolean;
  loadingMore: boolean;
}) {
  const heading = useId();
  const ordered = [...(runs?.runs ?? [])].sort((a, b) =>
    Number(isActiveRun(b.status)) - Number(isActiveRun(a.status)) || Date.parse(b.createdAt) - Date.parse(a.createdAt));
  return <section aria-labelledby={heading} className="grid min-w-0 gap-3 border-t border-divider pt-5">
    <h2 id={heading} className="text-heading font-semibold">{t("runHistory")}</h2>
    {feedback}
    {runs && (ordered.length > 0 ? <ul className="divide-y divide-divider rounded-panel border border-divider bg-surface px-4">
      {ordered.map(run => <li key={run.id} className="grid gap-2 py-3">
        <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
          <RunStatusBadge status={run.status} />
          <span className="font-medium wrap-anywhere">{agentName(run.agentId, agents)}</span>
          <Badge>{format(t("runAttempt"), { number: run.attempt })}</Badge>
          <span className="text-caption text-muted">{runTriggerLabel(run.triggerKind)}</span>
          <span className="text-caption text-muted"><IssueTime value={run.createdAt} /></span>
        </div>
        {(run.failureMessage || run.failureKind) &&
          <p className="text-caption text-warning-ink whitespace-pre-wrap wrap-anywhere">{runFailureMessage(run.failureMessage) || runFailureKind(run.failureKind)}</p>}
        <div className="flex flex-wrap items-center gap-2">
          <RunLogsLink slug={slug} id={run.id} />
          {isActiveRun(run.status) && <RunStopButton run={run} />}
        </div>
      </li>)}
    </ul> : <p className="text-muted">{t("runHistoryEmpty")}</p>)}
    {runs?.nextCursor && <Button variant="ghost" className="justify-self-start" disabled={fetching} loading={loadingMore}
      onClick={loadMore}>{t("issueLoadMore")}</Button>}
  </section>;
}
