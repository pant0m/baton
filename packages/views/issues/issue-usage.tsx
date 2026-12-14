import { issueUsageQueryOptions, type Agent, type IssueUsage } from "@baton/core";
import { useQuery } from "@tanstack/react-query";
import { useId } from "react";
import { agentName } from "../shared/actor-options";
import { formatCount, t } from "../i18n";
import { useWorkspace } from "../platform/workspace-guard";
import { useApi } from "../platform/api-context";
import { formatReportedCost } from "../runs/run-display";
import { LoadFeedback } from "../shared/load-feedback";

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
        <dd className="text-right">{formatCount(totals[field])}</dd>
      </div>)}
      <div className="flex flex-wrap justify-between gap-x-2">
        <dt className="text-muted">{t("runUsageReportedCost")}</dt>
        <dd className="text-right">{formatReportedCost(totals.costUsd, totals.costMissingRuns > 0)}</dd>
      </div>
    </dl>
    {totals.costUsd !== null && totals.costMissingRuns > 0 && <p className="text-caption tabular-nums text-muted">
      {t("issueUsageMissingCost", { count: formatCount(totals.costMissingRuns) })}
    </p>}
  </>;
}

export function IssueUsageSection({
  issueId,
  agents,
  includeDescendants = false,
}: {
  issueId: string;
  agents?: readonly Agent[];
  includeDescendants?: boolean;
}) {
  const api = useApi();
  const { id } = useWorkspace();
  const heading = useId();
  const usage = useQuery(
    issueUsageQueryOptions(api, id, issueId, includeDescendants ? { includeDescendants: true } : undefined),
  );
  const data = usage.data;
  return <section aria-labelledby={heading} className="grid gap-2 px-1.5 pb-1">
    <h3 id={heading} className="sr-only">{t("issueUsageHeading")}</h3>
    <LoadFeedback queries={[usage]} />
    {data && (data.totals.runCount === 0 ? <p className="text-caption text-muted">{t("issueUsageEmpty")}</p> : <>
      <p className="text-caption tabular-nums text-muted">{t("issueUsageRunCounts", {
        runs: formatCount(data.totals.runCount), retries: formatCount(data.totals.retryCount),
        agents: formatCount(data.byAgent.length),
      })}</p>
      <UsageMetrics totals={data.totals} />
      <details className="text-caption">
        <summary className="w-fit cursor-pointer rounded-control text-action">{t("usageByAgent")}</summary>
        <ul className="mt-2 grid gap-3">
          {data.byAgent.map(row => <li key={row.agentId} className="grid gap-1.5 border-t border-divider pt-2">
            <p className="font-medium wrap-anywhere">{agentName(row.agentId, agents)}</p>
            <p className="tabular-nums text-muted">{t("issueUsageAgentRuns", {
              runs: formatCount(row.runCount), retries: formatCount(row.retryCount),
            })}</p>
            <UsageMetrics totals={row} />
          </li>)}
        </ul>
      </details>
    </>)}
  </section>;
}
