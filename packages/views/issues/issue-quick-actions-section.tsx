import { projectQueryOptions, quickActionsQueryOptions, resolveIssueWorkflow, useRunQuickActionMutation, workflowsQueryOptions,
  type Agent, type IssueDetail, type IssueType, type Squad, type Status,
} from "@baton/core";
import { Button, Callout, Icon } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";
import { errorMessage } from "../shared/error-message";
import { statusKeyLabel, statusLabel } from "../shared/status-label";
import { SidebarSection } from "./issue-section";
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
    <SidebarSection title={t("issueQuickActionsHeading")} count={topActions.length}>
      {start.dialog}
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
            {action.visibility === "private" && (
              <Icon className="size-3 shrink-0 text-muted">
                <rect x="5" y="11" width="14" height="10" rx="2" />
                <path d="M8 11V7a4 4 0 0 1 8 0v4" />
              </Icon>
            )}
            <span>{action.name}</span>
          </Button>
        ))}
      </div>
      {feedback && (
        <p role="status" className="text-caption text-success-ink">{feedback}</p>
      )}
      {runAction.isError && (
        <Callout tone="warning" role="alert">{errorMessage(runAction.error)}</Callout>
      )}
    </SidebarSection>
  );
}
