"use client";

import { paths, runEventsQueryOptions, runQueryOptions, runUsageQueryOptions, type RunUsageEntry } from "@baton/core";
import {
  Avatar, Badge, Button, buttonClassName, Callout, CopyButton, DataTable, TableBody, TableCell, TableHead, TableHeaderCell, TableRow, useCopy,
} from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { agentName, useWorkspaceAgents } from "../shared/actor-options";
import { errorMessage } from "../shared/error-message";
import { formatCount, getLanguage, t, useLanguage } from "../i18n";
import { useWorkspace } from "../platform/workspace-guard";
import { useApi } from "../platform/api-context";
import { NavigationLink, useNavigation } from "../platform/navigation";
import { RuntimeCLIBadge, RuntimeStatus, RuntimeTimestamp, useRuntimes } from "../shared/runtime-display";
import { LoadFeedback } from "../shared/load-feedback";
import { formatRunCost, isHttpUrl, RunDuration, runFailureKind, runFailureMessage, RunPrLink, RunRetryButton, RunStatusBadge, RunStopButton, runTriggerLabel, RunWaitReasonText } from "./run-display";
import { RunContextReceipt, RunVerificationResults } from "./run-context-receipt";
import { RunEvidenceBadge } from "../shared/run-evidence";
import { RunEventStream } from "./run-event-stream";
import { RunInputs } from "./run-inputs";
import { RunExecutionSwimlane } from "./run-log-modal";
import { RunPurgeTranscriptButton, RunTranscriptPurgedNotice } from "./run-transcript-purge";
import { findById } from "../shared/actor-directory";

const usageColumns = [
  ["runUsageInput", "inputTokens"], ["runUsageOutput", "outputTokens"], ["runUsageCacheRead", "cacheReadTokens"],
  ["runUsageCacheWrite", "cacheWriteTokens"], ["runUsageTotal", "totalTokens"],
] as const;
function UsageTable({ usage }: { usage: readonly RunUsageEntry[] }) {
  if (!usage.length) return <p className="text-muted">{t("runUsageEmpty")}</p>;
  return <DataTable density="compact">
    <TableHead>
      <TableHeaderCell>{t("runUsageModel")}</TableHeaderCell>
      {usageColumns.map(([label]) => <TableHeaderCell key={label} align="end">{t(label)}</TableHeaderCell>)}
      <TableHeaderCell align="end">{t("runUsageCost")}</TableHeaderCell>
    </TableHead>
    <TableBody>
      {usage.map(row => <TableRow key={JSON.stringify([row.provider, row.model])}>
        <TableHeaderCell scope="row" className="wrap-anywhere">
          <span className="block">{row.model}</span>
          <span className="block font-normal text-muted">{row.provider}</span>
        </TableHeaderCell>
        {usageColumns.map(([, field]) => <TableCell key={field} numeric>{formatCount(row[field])}</TableCell>)}
        <TableCell numeric>{formatRunCost(row.costUsd)}</TableCell>
      </TableRow>)}
    </TableBody>
  </DataTable>;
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
      <dd className="text-heading font-semibold">{usage.length ? formatCount(tokens) : t("runUnknown")}</dd>
    </div>
    <div className="grid gap-1">
      <dt className="text-caption text-muted">{t("runUsageReportedCost")}</dt>
      <dd className="text-heading font-semibold">{reportedCosts > 0 && reportedCosts < usage.length
        ? t("runUsagePartialCost", { cost: reportedCost })
        : reportedCost}</dd>
    </div>
  </>;
}

function triggerHtmlDownload(filename: string, html: string) {
  const blob = new Blob([html], { type: "text/html;charset=utf-8" });
  const objectUrl = URL.createObjectURL(blob);
  const link = document.createElement("a");
  link.href = objectUrl;
  link.download = filename;
  link.style.display = "none";
  document.body.append(link);
  link.click();
  link.remove();
  setTimeout(() => URL.revokeObjectURL(objectUrl), 0);
}

function RunExportActions({ runId, workspaceId }: { runId: string; workspaceId: string }) {
  const api = useApi();
  const { status: copyStatus, copy } = useCopy(2000);
  const [downloadingHtml, setDownloadingHtml] = useState(false);
  const [copyingMermaid, setCopyingMermaid] = useState(false);
  const [exportError, setExportError] = useState<string>();

  async function handleExportHtml() {
    if (downloadingHtml) return;
    setExportError(undefined);
    setDownloadingHtml(true);
    try {
      const html = await api.exportRun(runId, "html", { workspaceId, language: getLanguage() });
      triggerHtmlDownload(`baton-run-${runId}.html`, html);
    } catch (cause) {
      setExportError(errorMessage(cause));
    } finally {
      setDownloadingHtml(false);
    }
  }

  async function handleCopyMermaid() {
    if (copyingMermaid) return;
    setExportError(undefined);
    setCopyingMermaid(true);
    try {
      const mermaid = await api.exportRun(runId, "mermaid", { workspaceId });
      await copy(mermaid);
    } catch (cause) {
      setExportError(errorMessage(cause));
    } finally {
      setCopyingMermaid(false);
    }
  }

  const mermaidLabel = copyStatus === "copied"
    ? t("runMermaidCopied")
    : copyStatus === "failed"
      ? t("copyError")
      : t("runCopyMermaid");

  return (
    <div className="grid justify-items-end gap-2">
      <div className="flex flex-wrap items-center gap-2">
        <Button
          variant="secondary"
          size="sm"
          loading={downloadingHtml}
          onClick={() => { void handleExportHtml(); }}
        >
          {t("runExportHtml")}
        </Button>
        <Button
          variant="secondary"
          size="sm"
          loading={copyingMermaid}
          onClick={() => { void handleCopyMermaid(); }}
        >
          {mermaidLabel}
        </Button>
      </div>
      {exportError && <Callout tone="warning" role="alert">{exportError}</Callout>}
    </div>
  );
}

export function RunDetailPage({ slug, id }: { slug: string; id: string }) {
  useLanguage();
  const api = useApi();
  const { id: workspaceId } = useWorkspace();
  const { push } = useNavigation();
  const detail = useQuery(runQueryOptions(api, workspaceId, id));
  const events = useQuery(runEventsQueryOptions(api, workspaceId, id));
  const usage = useQuery(runUsageQueryOptions(api, workspaceId, id));
  const agents = useWorkspaceAgents();
  const runtimes = useRuntimes();
  const run = detail.data;
  const failureKind = run ? runFailureKind(run.failureKind) : "";
  const runtime = findById(runtimes.data?.runtimes, run?.runtimeId);
  const agent = findById(agents.data?.agents, run?.agentId);
  const timestamps = run ? [
    ["createdAt", run.createdAt], ["runClaimedAt", run.claimedAt], ["runStartedAt", run.startedAt],
    ["runFinishedAt", run.finishedAt], ["runHeartbeatAt", run.lastHeartbeatAt],
  ] as const : [];
  return <div className="mx-auto grid max-w-7xl min-w-0 gap-5">
    <div className="grid min-w-0 gap-4 lg:h-[calc(100dvh-5rem)] lg:min-h-min lg:grid-rows-[auto_minmax(18rem,1fr)]">
      <header className="grid min-w-0 gap-3.5 rounded-panel border border-divider bg-surface p-4 shadow-(--shadow-card) md:p-5">
        {run?.issueId ? (
          <NavigationLink variant="title" className="justify-self-start text-caption text-muted! hover:text-ink!" href={paths.issue(slug, run.issueId)}>{t("runBackToIssue")}</NavigationLink>
        ) : run?.chatId ? (
          <NavigationLink variant="title" className="justify-self-start text-caption text-muted! hover:text-ink!" href={paths.chat(slug, run.chatId)}>{t("runBackToChat")}</NavigationLink>
        ) : null}
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div className="flex min-w-0 flex-wrap items-center gap-3">
            <h1 className="text-title font-semibold tracking-tight">{t("runDetail")}</h1>
            {run && (
              <>
                <RunStatusBadge status={run.status} />
                <RunEvidenceBadge evidence={run.evidence} />
                {(run.routeIndex > 0 || run.routeReason) && (
                  <>
                    <Badge tone="warning">
                      {run.routeReason
                        ? t("runFailoverBadge", { hop: run.routeIndex, reason: run.routeReason })
                        : t("runFailoverBadgeNoReason", { hop: run.routeIndex })}
                    </Badge>
                    {run.effectiveModel && (
                      <Badge tone="neutral">{t("runFailoverEffectiveModel", { model: run.effectiveModel })}</Badge>
                    )}
                    {run.routedFromRunId && (
                      <NavigationLink
                        variant="inline"
                        className="text-caption"
                        href={paths.runCompare(slug, run.routedFromRunId, run.id)}
                      >
                        {t("runCompareFailoverSource")}
                      </NavigationLink>
                    )}
                  </>
                )}
                <RunWaitReasonText {...run} />
              </>
            )}
          </div>
          {run && (
            <div className="flex flex-wrap items-start gap-2">
              <NavigationLink
                variant="title"
                className={buttonClassName({ variant: "secondary", size: "sm" })}
                href={run.retryOfRunId ? paths.runCompare(slug, run.retryOfRunId, run.id) : paths.runCompare(slug, run.id)}
              >
                {t("runCompareAction")}
              </NavigationLink>
              <RunExportActions key={`export:${run.id}`} runId={run.id} workspaceId={workspaceId} />
              <RunRetryButton key={`retry:${run.id}`} run={run} onRetried={retried => push(paths.run(slug, retried.id))} />
              <RunStopButton key={run.id} run={run} />
              <RunPurgeTranscriptButton key={`purge:${run.id}`} runId={run.id} status={run.status} purgedAt={run.transcriptPurgedAt} />
            </div>
          )}
        </div>
        <LoadFeedback queries={[detail, ...[agents, runtimes].filter(query => query.isError)]} back={{ href: paths.issues(slug), label: t("issueBackToList") }} />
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
                {agent && <Avatar size="xs" kind="agent" name={agent.name} avatar={agent.avatar} seed={agent.id} isChiefOfStaff={agent.isChiefOfStaff} />}
                <NavigationLink variant="title" href={paths.agent(slug, run.agentId)}>
                  {agentName(run.agentId, agents.data?.agents)}
                </NavigationLink>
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
                <span className="tabular-nums">{t("runAttempt", { number: run.attempt })}</span>
                {run.retryOfRunId && <NavigationLink variant="title" href={paths.run(slug, run.retryOfRunId)}>{t("runRetryOf")}</NavigationLink>}
              </dd>
            </div>
            {run.branchName && (
              <div className="grid gap-1">
                <dt className="text-muted">{t("runBranch")}</dt>
                <dd className="flex flex-wrap items-center gap-2">
                  <code className="rounded-control border border-divider bg-canvas px-1.5 py-0.5 font-mono text-caption wrap-anywhere">{run.branchName}</code>
                  <CopyButton variant="secondary" size="sm" className="gap-1" value={run.branchName} resetMs={1500}
                    copyLabel={t("runCopyBranch")} copiedLabel={t("copied")} failedLabel={t("copyError")} />
                  <RunPrLink url={run.prUrl} />
                </dd>
              </div>
            )}
            {!run.branchName && isHttpUrl(run.prUrl) && (
              <div className="grid gap-1">
                <dt className="text-muted">{t("runPullRequest")}</dt>
                <dd className="flex flex-wrap items-center gap-2">
                  <RunPrLink url={run.prUrl} />
                </dd>
              </div>
            )}
            {run.leftoverRef && (
              <div className="grid gap-1">
                <dt className="text-muted">{t("runLeftoverRef")}</dt>
                <dd className="grid gap-1">
                  <div className="flex flex-wrap items-center gap-2">
                    <code className="rounded-control border border-divider bg-canvas px-1.5 py-0.5 font-mono text-caption wrap-anywhere">{run.leftoverRef}</code>
                    <CopyButton variant="secondary" size="sm" className="gap-1" value={run.leftoverRef} resetMs={1500}
                      copyLabel={t("runCopyLeftoverRef")} copiedLabel={t("copied")} failedLabel={t("copyError")} />
                  </div>
                  <p className="text-caption text-muted">{t("runLeftoverRefHint")}</p>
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
          {(failureKind || run.failureMessage) && <Callout tone="warning" role="alert">
            {failureKind && <p className="font-medium wrap-anywhere">{failureKind}</p>}
            {run.failureMessage && <p className="whitespace-pre-wrap wrap-anywhere">{runFailureMessage(run.failureMessage)}</p>}
          </Callout>}
        </>}
      </header>
      {run && <section className="flex min-h-0 min-w-0 flex-col gap-2">
        <h2 className="text-heading font-semibold">{t("runLogs")}</h2>
        <RunTranscriptPurgedNotice purgedAt={run.transcriptPurgedAt} />
        <LoadFeedback queries={[events]} />
        {events.data && events.data.events.length > 0 && (
          <RunExecutionSwimlane
            events={events.data.events}
            startedAt={run.startedAt}
            finishedAt={run.finishedAt}
            createdAt={run.createdAt}
            status={run.status}
          />
        )}
        {events.data && <RunEventStream key={run.id} events={events.data.events} />}
      </section>}
    </div>
    {run?.scope === "issue" ? (
      <>
        <RunContextReceipt run={run} />
        <RunInputs key={run.id} runId={run.id} slug={slug} />
      </>
    ) : run && run.verificationResults.length > 0 ? (
      <RunVerificationResults results={run.verificationResults} />
    ) : null}
  </div>;
}
