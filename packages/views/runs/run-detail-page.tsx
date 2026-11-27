"use client";

import { paths, runEventsQueryOptions, runQueryOptions, runUsageQueryOptions, type RunUsageEntry } from "@baton/core";
import { Callout } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { agentName, useWorkspaceAgents } from "../agents/actor-options";
import { format, t } from "../i18n";
import { useWorkspace } from "../layout/workspace-guard";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { RuntimeStatus, RuntimeTimestamp, useRuntimes } from "../runtimes/runtime-display";
import { LoadFeedback } from "../settings/settings-controls";
import { formatRunCost, formatRunDuration, runFailureKind, runFailureMessage, RunStatusBadge, RunStopButton, runTriggerLabel } from "./run-display";
import { RunEventStream } from "./run-event-stream";
import { RunInputs } from "./run-inputs";

const usageColumns = [
  ["runUsageInput", "inputTokens"], ["runUsageOutput", "outputTokens"], ["runUsageCacheRead", "cacheReadTokens"],
  ["runUsageCacheWrite", "cacheWriteTokens"], ["runUsageTotal", "totalTokens"],
] as const;
const tokenCount = new Intl.NumberFormat("zh-CN");

function UsageSummary({ usage }: { usage: readonly RunUsageEntry[] }) {
  if (!usage.length) return <p className="text-muted">{t("runUsageEmpty")}</p>;
  return <div className="overflow-x-auto rounded-panel border border-divider">
    <table className="w-full text-caption">
      <thead className="bg-info-surface text-muted">
        <tr>
          <th scope="col" className="px-3 py-2 text-left">{t("runUsageModel")}</th>
          {usageColumns.map(([label]) => <th scope="col" key={label} className="whitespace-nowrap px-3 py-2 text-right">{t(label)}</th>)}
          <th scope="col" className="px-3 py-2 text-right">{t("runUsageCost")}</th>
        </tr>
      </thead>
      <tbody className="divide-y divide-divider">
        {usage.map(row => <tr key={JSON.stringify([row.provider, row.model])}>
          <th scope="row" className="px-3 py-2 text-left font-medium wrap-anywhere">
            <span className="block">{row.model}</span>
            <span className="block font-normal text-muted">{row.provider}</span>
          </th>
          {usageColumns.map(([, field]) => <td key={field} className="px-3 py-2 text-right tabular-nums">{tokenCount.format(row[field])}</td>)}
          <td className="px-3 py-2 text-right tabular-nums">{formatRunCost(row.costUsd)}</td>
        </tr>)}
      </tbody>
    </table>
  </div>;
}

export function RunDetailPage({ slug, id }: { slug: string; id: string }) {
  const api = useApi();
  const { id: workspaceId } = useWorkspace();
  const detail = useQuery(runQueryOptions(api, workspaceId, id));
  const events = useQuery(runEventsQueryOptions(api, workspaceId, id));
  const usage = useQuery(runUsageQueryOptions(api, workspaceId, id));
  const agents = useWorkspaceAgents();
  const runtimes = useRuntimes();
  const run = detail.data;
  const runtime = runtimes.data?.runtimes.find(item => item.id === run?.runtimeId);
  const timestamps = run ? [
    ["runCreatedAt", run.createdAt], ["runClaimedAt", run.claimedAt], ["runStartedAt", run.startedAt],
    ["runFinishedAt", run.finishedAt], ["runHeartbeatAt", run.lastHeartbeatAt],
  ] as const : [];
  const duration = run?.startedAt && run.finishedAt ? Date.parse(run.finishedAt) - Date.parse(run.startedAt) : undefined;
  return <div className="mx-auto grid max-w-5xl min-w-0 gap-6">
    <header className="grid min-w-0 gap-3">
      {run?.issueId && <NavigationLink className="justify-self-start" href={paths.issue(slug, run.issueId)}>{t("runBackToIssue")}</NavigationLink>}
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="flex flex-wrap items-center gap-3">
          <h1 className="text-title font-semibold tracking-tight">{t("runDetail")}</h1>
          {run && <RunStatusBadge status={run.status} />}
        </div>
        {run && <RunStopButton key={run.id} run={run} />}
      </div>
      <LoadFeedback queries={[detail, ...[agents, runtimes].filter(query => query.isError)]} />
      {run && <>
        <dl className="grid gap-3 rounded-panel border border-divider bg-surface p-4 text-caption sm:grid-cols-2 lg:grid-cols-3">
          <div>
            <dt className="text-muted">{t("runAgent")}</dt>
            <dd className="wrap-anywhere">{agentName(run.agentId, agents.data?.agents)}</dd>
          </div>
          <div>
            <dt className="text-muted">{t("runRuntime")}</dt>
            <dd className="flex flex-wrap items-center gap-2 wrap-anywhere">
              {runtime ? <>
                <span>{runtime.machineName}</span>
                <span className="text-muted">{runtime.cliKind} {runtime.cliVersion}</span>
                <RuntimeStatus online={runtime.online} />
              </> : run.runtimeId ?? t("runRuntimeUnassigned")}
            </dd>
          </div>
          <div>
            <dt className="text-muted">{t("runTrigger")}</dt>
            <dd className="flex flex-wrap gap-2">
              <span>{runTriggerLabel(run.triggerKind)}</span>
              <span>{format(t("runAttempt"), { number: run.attempt })}</span>
              {run.retryOfRunId && <NavigationLink href={paths.run(slug, run.retryOfRunId)}>{t("runRetryOf")}</NavigationLink>}
            </dd>
          </div>
          {timestamps.map(([label, value]) => value && <div key={label}>
            <dt className="text-muted">{t(label)}</dt>
            <dd><RuntimeTimestamp value={value} /></dd>
          </div>)}
          {duration !== undefined && duration >= 0 && <div>
            <dt className="text-muted">{t("runDuration")}</dt>
            <dd>{formatRunDuration(duration)}</dd>
          </div>}
        </dl>
        {(run.failureKind || run.failureMessage) && <Callout tone="warning" role="alert">
          {run.failureKind && <p className="font-medium wrap-anywhere">{runFailureKind(run.failureKind)}</p>}
          {run.failureMessage && <p className="whitespace-pre-wrap wrap-anywhere">{runFailureMessage(run.failureMessage)}</p>}
        </Callout>}
      </>}
    </header>
    {run?.scope === "issue" && <RunInputs key={run.id} runId={run.id} slug={slug} />}
    {run && <>
      <section className="grid min-w-0 gap-3 border-t border-divider pt-5">
        <h2 className="text-heading font-semibold">{t("runLogs")}</h2>
        <LoadFeedback queries={[events]} />
        {events.data && <RunEventStream events={events.data.events} />}
      </section>
      <section className="grid min-w-0 gap-3 border-t border-divider pt-5">
        <h2 className="text-heading font-semibold">{t("runUsage")}</h2>
        <LoadFeedback queries={[usage]} />
        {usage.data && <UsageSummary usage={usage.data.usage} />}
      </section>
    </>}
  </div>;
}
