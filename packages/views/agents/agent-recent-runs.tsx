import { issueQueryOptions, paths, runsQueryOptions, type Run } from "@baton/core";
import { Badge, Button } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useId, useState } from "react";
import { t } from "../i18n";
import { IssueTime } from "../issues/issue-display";
import { useWorkspace } from "../platform/workspace-guard";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import {
  RunDuration,
  runFailureKind,
  runFailureMessage,
  RunLogsLink,
  RunPrLink,
  RunStatusBadge,
  runTriggerLabel,
} from "../runs/run-display";
import { RunLogModal } from "../runs/run-log-modal";
import { LoadFeedback } from "../shared/load-feedback";

export function AgentRecentRuns({ agentId }: { agentId: string }) {
  const api = useApi();
  const { id, slug } = useWorkspace();
  const heading = useId();
  const [inspectedRun, setInspectedRun] = useState<Run | null>(null);
  const recent = useQuery(runsQueryOptions(api, id, { agentId, limit: 10 }));
  const running = useQuery(runsQueryOptions(api, id, { agentId, status: "running", limit: 1 }));
  const claimed = useQuery(runsQueryOptions(api, id, { agentId, status: "claimed", limit: 1 }));
  const active = Boolean(running.data?.runs.length || claimed.data?.runs.length);
  const runs = recent.data?.runs;

  return <section aria-labelledby={heading} className="grid gap-3">
    <div className="flex flex-wrap items-center gap-2">
      <h2 id={heading} className="text-heading font-semibold">{t("agentRecentRuns")}</h2>
      <span aria-live="polite">{active && <Badge>{t("agentRunningNow")}</Badge>}</span>
    </div>
    <LoadFeedback queries={[recent, running, claimed]} />
    {runs && (runs.length ? (
      <ul className="divide-y divide-divider rounded-panel border border-divider bg-surface px-4 shadow-(--shadow-card)">
        {runs.map(run => {
          const failure = run.status === "failed" || run.status === "cancelled"
            ? (runFailureMessage(run.failureMessage) || runFailureKind(run.failureKind))
            : "";
          return <li key={run.id} className="grid gap-x-4 gap-y-2 py-3 sm:flex sm:items-center sm:justify-between">
            <div className="grid min-w-0 flex-1 gap-1">
              <div className="flex min-w-0 flex-wrap items-center gap-x-2.5 gap-y-1">
                <RunStatusBadge status={run.status} />
                {run.issueId
                  ? <AgentRunIssue issueId={run.issueId} />
                  : <span className="text-caption text-muted">{t("agentRunIssueUnavailable")}</span>}
                {failure && (
                  <Badge tone="danger" className="max-w-full truncate sm:max-w-xs">
                    <span className="truncate" title={failure}>{failure}</span>
                  </Badge>
                )}
              </div>
              <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-caption text-muted tabular-nums">
                <span>{runTriggerLabel(run.triggerKind)}</span>
                <IssueTime value={run.createdAt} />
                {run.startedAt && (
                  <span className="inline-flex items-center gap-1 rounded-full bg-surface-subtle px-2 py-0.5 text-dense text-ink">
                    <span className="text-muted">{t("runDuration")}</span>
                    <RunDuration key={run.id} {...run} />
                  </span>
                )}
                <RunPrLink url={run.prUrl} />
              </div>
            </div>
            <div className="flex flex-wrap items-center gap-2 sm:shrink-0">
              <Button
                variant="ghost"
                size="sm"
                className="min-h-7 gap-1 px-2 py-0.5 text-caption"
                onClick={() => setInspectedRun(run)}
              >
                <span aria-hidden="true" className="font-mono text-dense">&gt;_</span>
                <span>{t("runFullLog")}</span>
              </Button>
              <RunLogsLink slug={slug} id={run.id} />
            </div>
          </li>;
        })}
      </ul>
    ) : <p className="text-muted">{t("agentRecentRunsEmpty")}</p>)}
    {inspectedRun && (
      <RunLogModal
        runId={inspectedRun.id}
        initialRun={inspectedRun}
        onClose={() => setInspectedRun(null)}
      />
    )}
  </section>;
}

function AgentRunIssue({ issueId }: { issueId: string }) {
  const api = useApi();
  const { id, slug } = useWorkspace();
  const issue = useQuery(issueQueryOptions(api, id, issueId));

  if (!issue.data) {
    return <span className="text-caption text-muted">{t(issue.isPending ? "loading" : "agentRunIssueUnavailable")}</span>;
  }
  return (
    <span className="inline-flex min-w-0 items-baseline gap-1.5">
      <NavigationLink
        variant="title"
        className="shrink-0 font-mono text-caption tabular-nums"
        href={paths.issue(slug, issue.data.identifier)}
      >
        {issue.data.identifier}
      </NavigationLink>
      {issue.data.title && (
        <span className="truncate text-control font-medium text-ink" title={issue.data.title}>
          {issue.data.title}
        </span>
      )}
    </span>
  );
}
