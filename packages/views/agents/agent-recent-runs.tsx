import { issueQueryOptions, paths, runsQueryOptions } from "@baton/core";
import { Badge } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useId } from "react";
import { t } from "../i18n";
import { IssueTime } from "../issues/issue-display";
import { useWorkspace } from "../platform/workspace-guard";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { RunLogsLink, RunPrLink, RunStatusBadge, runTriggerLabel } from "../runs/run-display";
import { LoadFeedback } from "../shared/load-feedback";

export function AgentRecentRuns({ agentId }: { agentId: string }) {
  const api = useApi();
  const { id, slug } = useWorkspace();
  const heading = useId();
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
        {runs.map(run => <li key={run.id} className="flex flex-wrap items-center justify-between gap-x-4 gap-y-1.5 py-2.5">
          <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
            <RunStatusBadge status={run.status} />
            {run.issueId ? <AgentRunIssue issueId={run.issueId} /> : <span className="text-caption text-muted">{t("agentRunIssueUnavailable")}</span>}
            <span className="text-caption text-muted">{runTriggerLabel(run.triggerKind)}</span>
            <span className="text-caption text-muted"><IssueTime value={run.createdAt} /></span>
            <RunPrLink url={run.prUrl} />
          </div>
          <RunLogsLink slug={slug} id={run.id} />
        </li>)}
      </ul>
    ) : <p className="text-muted">{t("agentRecentRunsEmpty")}</p>)}
  </section>;
}

function AgentRunIssue({ issueId }: { issueId: string }) {
  const api = useApi();
  const { id, slug } = useWorkspace();
  const issue = useQuery(issueQueryOptions(api, id, issueId));

  return issue.data
    ? <NavigationLink variant="title" className="tabular-nums" href={paths.issue(slug, issue.data.identifier)}>{issue.data.identifier}</NavigationLink>
    : <span className="text-caption text-muted">{t(issue.isPending ? "loading" : "agentRunIssueUnavailable")}</span>;
}
