"use client";

import { paths, runEventsQueryOptions, runQueryOptions, runUsageQueryOptions, type RunUsageEntry } from "@baton/core";
import { Avatar, Button, Callout, CheckIcon, CopyIcon } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { agentName, useWorkspaceAgents } from "../agents/actor-options";
import { format, t, tCollab } from "../i18n";
import { useWorkspace } from "../layout/workspace-guard";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { RuntimeCLIBadge, RuntimeStatus, RuntimeTimestamp, useRuntimes } from "../runtimes/runtime-display";
import { LoadFeedback } from "../settings/settings-controls";
import { formatRunCost, formatUsageCount, RunDuration, runFailureKind, runFailureMessage, RunStatusBadge, RunStopButton, runTriggerLabel, RunWaitReasonText } from "./run-display";
import { RunContextReceipt } from "./run-context-receipt";
import { RunEventStream } from "./run-event-stream";
import { RunInputs } from "./run-inputs";

const usageColumns = [
  ["runUsageInput", "inputTokens"], ["runUsageOutput", "outputTokens"], ["runUsageCacheRead", "cacheReadTokens"],
  ["runUsageCacheWrite", "cacheWriteTokens"], ["runUsageTotal", "totalTokens"],
] as const;
function UsageTable({ usage }: { usage: readonly RunUsageEntry[] }) {
  if (!usage.length) return <p className="text-muted">{t("runUsageEmpty")}</p>;
  return <div className="overflow-x-auto rounded-panel border border-divider bg-surface shadow-(--shadow-card)">
    <table className="w-full text-caption">
      <thead className="bg-surface-subtle/60 text-muted">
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
          {usageColumns.map(([, field]) => <td key={field} className="px-3 py-2 text-right tabular-nums">{formatUsageCount(row[field])}</td>)}
          <td className="px-3 py-2 text-right tabular-nums">{formatRunCost(row.costUsd)}</td>
        </tr>)}
      </tbody>
    </table>
  </div>;
}

function UsageTotals({ usage }: { usage: readonly RunUsageEntry[] }) {
  let tokens = 0;
  let cost = 0;
  let reportedCosts = 0;
  for (const row of usage) {
    tokens += row.totalTokens;
    if (row.costUsd !== null) {
      cost += row.costUsd;
      reportedCosts++;
    }
  }
  const reportedCost = formatRunCost(reportedCosts ? cost : null);
  return <>
    <div className="grid gap-1">
      <dt className="text-caption text-muted">{t("runUsageTotal")}</dt>
      <dd className="text-heading font-semibold">{usage.length ? formatUsageCount(tokens) : t("runUnknown")}</dd>
    </div>
    <div className="grid gap-1">
      <dt className="text-caption text-muted">{t("runUsageReportedCost")}</dt>
      <dd className="text-heading font-semibold">{reportedCosts > 0 && reportedCosts < usage.length
        ? format(t("runUsagePartialCost"), { cost: reportedCost })
        : reportedCost}</dd>
    </div>
  </>;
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
  const agent = agents.data?.agents.find(item => item.id === run?.agentId);
  const [copiedField, setCopiedField] = useState<"branch" | "leftover">();
  function copyText(field: "branch" | "leftover", value: string) {
    void navigator.clipboard?.writeText(value);
    setCopiedField(field);
    setTimeout(() => setCopiedField(current => current === field ? undefined : current), 1500);
  }
  const timestamps = run ? [
    ["runCreatedAt", run.createdAt], ["runClaimedAt", run.claimedAt], ["runStartedAt", run.startedAt],
    ["runFinishedAt", run.finishedAt], ["runHeartbeatAt", run.lastHeartbeatAt],
  ] as const : [];
  return <div className="mx-auto grid max-w-7xl min-w-0 gap-5">
    <div className="grid min-w-0 gap-4 lg:h-[calc(100dvh-5rem)] lg:min-h-min lg:grid-rows-[auto_minmax(18rem,1fr)]">
      <header className="grid min-w-0 gap-3.5 rounded-panel border border-divider bg-surface p-4 shadow-(--shadow-card) md:p-5">
        {run?.issueId && <NavigationLink variant="title" className="justify-self-start text-caption text-muted! hover:text-ink!" href={paths.issue(slug, run.issueId)}>{t("runBackToIssue")}</NavigationLink>}
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div className="flex min-w-0 flex-wrap items-center gap-3">
            <h1 className="text-title font-semibold tracking-tight">{t("runDetail")}</h1>
            {run && <><RunStatusBadge status={run.status} /><RunWaitReasonText {...run} /></>}
          </div>
          {run && <RunStopButton key={run.id} run={run} />}
        </div>
        <LoadFeedback queries={[detail, ...[agents, runtimes].filter(query => query.isError)]} />
        {run && <>
          <dl className="grid grid-cols-1 gap-3 border-y border-divider py-3.5 tabular-nums sm:grid-cols-3">
            <div className="grid gap-1">
              <dt className="text-caption text-muted">{t("runTotalDuration")}</dt>
              <dd className="text-heading font-semibold tracking-tight text-ink"><RunDuration key={run.id} {...run} /></dd>
            </div>
            <UsageTotals usage={usage.data?.usage ?? []} />
          </dl>
          <dl className="flex flex-wrap gap-x-8 gap-y-3 text-caption">
            {run.issueId && <div className="grid gap-1"><dt className="text-muted">{t("runDeliveryLabel")}</dt>
              <dd>{t(run.firstDeliveryAt ? "runDeliveryRecorded" : run.deliveryTrackingEnabled ? "runDeliveryPending" : "runDeliveryUnknown")}</dd></div>}
            <div className="grid gap-1">
              <dt className="text-muted">{t("runAgent")}</dt>
              <dd className="flex min-w-0 items-center gap-1.5 wrap-anywhere">
                {agent && <Avatar size="xs" kind="agent" name={agent.name} />}
                <span>{agentName(run.agentId, agents.data?.agents)}</span>
              </dd>
            </div>
            <div className="grid gap-1">
              <dt className="text-muted">{t("runRuntime")}</dt>
              <dd className="flex flex-wrap items-center gap-2 wrap-anywhere">
                {runtime ? <>
                  <span>{runtime.machineName}</span>
                  <RuntimeCLIBadge cliKind={runtime.cliKind} version={runtime.cliVersion} />
                  <RuntimeStatus online={runtime.online} />
                </> : run.runtimeId ?? t("runRuntimeUnassigned")}
              </dd>
            </div>
            <div className="grid gap-1">
              <dt className="text-muted">{t("runTrigger")}</dt>
              <dd className="flex flex-wrap gap-2">
                <span>{runTriggerLabel(run.triggerKind)}</span>
                <span>{format(t("runAttempt"), { number: run.attempt })}</span>
                {run.retryOfRunId && <NavigationLink variant="title" href={paths.run(slug, run.retryOfRunId)}>{t("runRetryOf")}</NavigationLink>}
              </dd>
            </div>
            {run.branchName && (
              <div className="grid gap-1">
                <dt className="text-muted">{tCollab("runBranch")}</dt>
                <dd className="flex flex-wrap items-center gap-2">
                  <code className="rounded-control border border-divider bg-canvas px-1.5 py-0.5 font-mono text-caption wrap-anywhere">{run.branchName}</code>
                  <Button variant="secondary" size="sm" className="gap-1"
                    onClick={() => copyText("branch", run.branchName)}>
                    {copiedField === "branch" ? <CheckIcon /> : <CopyIcon />}
                    {tCollab(copiedField === "branch" ? "runCopied" : "runCopyBranch")}
                  </Button>
                </dd>
              </div>
            )}
            {run.leftoverRef && (
              <div className="grid gap-1">
                <dt className="text-muted">{tCollab("runLeftoverRef")}</dt>
                <dd className="grid gap-1">
                  <div className="flex flex-wrap items-center gap-2">
                    <code className="rounded-control border border-divider bg-canvas px-1.5 py-0.5 font-mono text-caption wrap-anywhere">{run.leftoverRef}</code>
                    <Button variant="secondary" size="sm" className="gap-1"
                      onClick={() => copyText("leftover", run.leftoverRef)}>
                      {copiedField === "leftover" ? <CheckIcon /> : <CopyIcon />}
                      {tCollab(copiedField === "leftover" ? "runCopied" : "runCopyLeftoverRef")}
                    </Button>
                  </div>
                  <p className="text-caption text-muted">{tCollab("runLeftoverRefHint")}</p>
                </dd>
              </div>
            )}
          </dl>
          <div className="flex flex-wrap items-start gap-x-6 gap-y-2 border-t border-divider pt-3">
            <details className="min-w-0 text-caption">
              <summary className="cursor-pointer text-muted hover:text-ink">{t("runTimestamps")}</summary>
              <dl className="mt-2 flex flex-wrap gap-x-6 gap-y-2">
                {timestamps.map(([label, value]) => value && <div key={label}>
                  <dt className="text-muted">{t(label)}</dt>
                  <dd><RuntimeTimestamp value={value} /></dd>
                </div>)}
              </dl>
            </details>
            <details className="min-w-0 max-w-full text-caption">
              <summary className="cursor-pointer text-muted hover:text-ink">{t("runUsageByModel")}</summary>
              <div className="mt-2 grid gap-2">
                <LoadFeedback queries={[usage]} />
                {usage.data && <UsageTable usage={usage.data.usage} />}
              </div>
            </details>
          </div>
          {(run.failureKind || run.failureMessage) && <Callout tone="warning" role="alert">
            {run.failureKind && <p className="font-medium wrap-anywhere">{runFailureKind(run.failureKind)}</p>}
            {run.failureMessage && <p className="whitespace-pre-wrap wrap-anywhere">{runFailureMessage(run.failureMessage)}</p>}
          </Callout>}
        </>}
      </header>
      {run && <section className="flex min-h-0 min-w-0 flex-col gap-2">
        <h2 className="text-heading font-semibold">{t("runLogs")}</h2>
        <LoadFeedback queries={[events]} />
        {events.data && <RunEventStream key={run.id} events={events.data.events} />}
      </section>}
    </div>
    {run?.scope === "issue" && <>
      <RunContextReceipt run={run} />
      <RunInputs key={run.id} runId={run.id} slug={slug} />
    </>}
  </div>;
}
