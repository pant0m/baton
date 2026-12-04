import { projectQueryOptions, quickActionsQueryOptions, resolveIssueWorkflow, useRunQuickActionMutation, workflowsQueryOptions,
  type Agent, type IssueDetail, type IssueType, type Squad, type Status,
} from "@baton/core";
import { Button, Callout } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useId, useState } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";
import { errorMessage } from "../shared/error-message";
import { statusKeyLabel, statusLabel } from "../shared/status-label";
import { useIssueStartConfirmation } from "./issue-start-confirm";

export function IssueQuickActionsSection({ issue, issueTypes, statuses, agents, squads }: {
  issue: IssueDetail;
  issueTypes?: readonly IssueType[];
  statuses: readonly Status[];
  agents?: readonly Agent[];
  squads?: readonly Squad[];
}) {
  const api = useApi();
  const { id } = useWorkspace();
  const heading = useId();
  const query = useQuery(quickActionsQueryOptions(api, id));
  const runAction = useRunQuickActionMutation(api, id);
  const start = useIssueStartConfirmation(statuses, agents, squads);
  const backlog = issue.statusKey === "backlog";
  const { data: project } = useQuery({ ...projectQueryOptions(api, id, issue.projectId ?? ""), enabled: backlog && !!issue.projectId });
  const { data: workflows } = useQuery({ ...workflowsQueryOptions(api, id), enabled: backlog });
  const workflow = resolveIssueWorkflow({ ...issue, project }, workflows?.workflows, issueTypes);
  const [feedback, setFeedback] = useState<string>();

  const actions = query.data?.quickActions ?? [];
  if (!actions.length) return null;

  const topActions = [...actions]
    .sort((a, b) => b.useCount - a.useCount)
    .slice(0, 5);

  const statusName = (key: string) => {
    const found = statuses.find(item => item.key === key);
    return found ? statusLabel(found) : statusKeyLabel(key);
  };

  async function trigger(action: (typeof topActions)[number]) {
    if (runAction.isPending) return;
    setFeedback(undefined);
    runAction.reset();
    try {
      const result = await runAction.mutateAsync({ id: action.id, issueId: issue.id });
      setFeedback(
        result.movedStatusKey
          ? t("issueQuickActionsMoved", { name: action.name, status: statusName(result.movedStatusKey) })
          : t("issueQuickActionsRan", { name: action.name }),
      );
    } catch {
      // Error surfaced via runAction.error below.
    }
  }

  return (
    <section aria-labelledby={heading} className="grid gap-2 border-t border-divider pt-3">
      {start.dialog}
      <h3 id={heading} className="text-control font-medium text-ink">{t("issueQuickActionsHeading")}</h3>
      <div className="flex flex-wrap gap-1.5">
        {topActions.map(action => (
          <Button
            key={action.id}
            variant="secondary"
            size="sm"
            title={action.description || action.prompt}
            loading={runAction.isPending && runAction.variables?.id === action.id}
            disabled={runAction.isPending}
            onClick={() => {
              const apply = () => { void trigger(action); };
              if (!start.confirmBacklogExit([{ issue, workflow }], action.targetStatusKey, apply, { allowDefer: false })) apply();
            }}
          >
            {action.name}
          </Button>
        ))}
      </div>
      {feedback && (
        <p role="status" className="text-caption text-success-ink">{feedback}</p>
      )}
      {runAction.isError && (
        <Callout tone="warning" role="alert">{errorMessage(runAction.error)}</Callout>
      )}
    </section>
  );
}
