import { activeIssueRunsQueryOptions, useStartDeferredIssueMutation, type Agent, type IssueDetail } from "@baton/core";
import { Badge, Button, Callout, StatusDot } from "@baton/ui";
import { useQueries } from "@tanstack/react-query";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";
import { agentName } from "../shared/actor-options";
import { errorMessage } from "../shared/error-message";

export default function IssueRunHeader({ issue, agents }: { issue: IssueDetail; agents?: readonly Agent[] }) {
  const api = useApi();
  const { id } = useWorkspace();
  const active = useQueries({ queries: (["claimed", "running"] as const).map(status => activeIssueRunsQueryOptions(api, id, issue.id, status)) });
  const agentIds = new Set(active.flatMap(query => (query.data ?? []).map(run => run.agentId)));
  const start = useStartDeferredIssueMutation(api, id);
  return <>
    {agentIds.size > 0 && <div className="flex flex-wrap gap-1.5" aria-live="polite">
      {[...agentIds].map(agentId => <Badge key={agentId} tone="info">
        <StatusDot tone="busy" pulse />
        {t("issueAgentWorking", { name: agentName(agentId, agents) })}
      </Badge>)}
    </div>}
    {issue.startDeferred && <div className="grid gap-1">
      <Button size="sm" variant="secondary" loading={start.isPending} onClick={() => start.mutate(issue.id)}>
        {t("issueStartDeferred")}
      </Button>
      {start.isError && <Callout tone="warning" role="alert">{errorMessage(start.error)}</Callout>}
    </div>}
  </>;
}
