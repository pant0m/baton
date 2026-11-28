import { issueUsageQueryOptions, type Agent, type IssueUsage } from "@baton/core";
import { useQuery } from "@tanstack/react-query";
import { useId } from "react";
import { agentName } from "../agents/actor-options";
import { format, t } from "../i18n";
import { useWorkspace } from "../layout/workspace-guard";
import { useApi } from "../platform/api-context";
import { formatReportedCost, formatUsageCount } from "../runs/run-display";
import { LoadFeedback } from "../settings/settings-controls";

const tokenFields = [
  ["runUsageInput", "inputTokens"],
  ["runUsageOutput", "outputTokens"],
  ["runUsageCacheRead", "cacheReadTokens"],
  ["runUsageCacheWrite", "cacheWriteTokens"],
  ["runUsageTotal", "totalTokens"],
] as const;

function UsageMetrics({ totals }: { totals: IssueUsage["totals"] }) {
  return <>
    <dl className="grid gap-1.5 text-caption tabular-nums">
      {tokenFields.map(([label, field]) => <div key={field} className="flex flex-wrap justify-between gap-x-2">
        <dt className="text-muted">{t(label)}</dt>
        <dd className="text-right">{formatUsageCount(totals[field])}</dd>
      </div>)}
      <div className="flex flex-wrap justify-between gap-x-2">
        <dt className="text-muted">{t("runUsageReportedCost")}</dt>
        <dd className="text-right">{formatReportedCost(totals.costUsd, totals.costMissingRuns > 0)}</dd>
      </div>
    </dl>
    {totals.costUsd !== null && totals.costMissingRuns > 0 && <p className="text-caption text-muted">
      {format(t("issueUsageMissingCost"), { count: formatUsageCount(totals.costMissingRuns) })}
    </p>}
  </>;
}

export function IssueUsageSection({ issueId, agents }: { issueId: string; agents?: readonly Agent[] }) {
  const api = useApi();
  const { id } = useWorkspace();
  const heading = useId();
  const usage = useQuery(issueUsageQueryOptions(api, id, issueId));
  const data = usage.data;
  return <section aria-labelledby={heading} className="grid gap-2 border-t border-divider pt-3">
    <h3 id={heading} className="text-[13px] font-semibold text-muted">{t("issueUsageHeading")}</h3>
    <LoadFeedback queries={[usage]} />
    {data && (data.totals.runCount === 0 ? <p className="text-caption text-muted">{t("issueUsageEmpty")}</p> : <>
      <p className="text-caption text-muted">{format(t("issueUsageRunCounts"), {
        runs: formatUsageCount(data.totals.runCount), retries: formatUsageCount(data.totals.retryCount),
        agents: formatUsageCount(data.byAgent.length),
      })}</p>
      <UsageMetrics totals={data.totals} />
      <details className="text-caption">
        <summary className="w-fit cursor-pointer rounded-control text-action">{t("usageByAgent")}</summary>
        <ul className="mt-2 grid gap-3">
          {data.byAgent.map(row => <li key={row.agentId} className="grid gap-1.5 border-t border-divider pt-2">
            <p className="font-medium wrap-anywhere">{agentName(row.agentId, agents)}</p>
            <p className="text-muted">{format(t("issueUsageAgentRuns"), {
              runs: formatUsageCount(row.runCount), retries: formatUsageCount(row.retryCount),
            })}</p>
            <UsageMetrics totals={row} />
          </li>)}
        </ul>
      </details>
    </>)}
  </section>;
}
