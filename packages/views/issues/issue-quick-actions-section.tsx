import { projectQueryOptions, quickActionsQueryOptions, resolveIssueWorkflow, workflowsQueryOptions,
  type Agent, type IssueDetail, type IssueType, type Squad, type Status,
} from "@baton/core";
import { Button, Callout, Icon, Menu } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";
import { errorMessage } from "../shared/error-message";
import { SidebarSection } from "./issue-section";
import { quickActionMenuItems, rankQuickActions, useQuickActionRunner } from "./use-quick-action-runner";

type QuickActionProps = {
  issue: IssueDetail;
  issueTypes?: readonly IssueType[];
  statuses: readonly Status[];
  agents?: readonly Agent[];
  squads?: readonly Squad[];
};

/** The workflow only matters when a quick action could move the issue out of the backlog. */
function useBacklogWorkflow(issue: IssueDetail, issueTypes?: readonly IssueType[]) {
  const api = useApi();
  const { id } = useWorkspace();
  const backlog = issue.statusKey === "backlog";
  const { data: project } = useQuery({ ...projectQueryOptions(api, id, issue.projectId ?? ""), enabled: backlog && !!issue.projectId });
  const { data: workflows } = useQuery({ ...workflowsQueryOptions(api, id), enabled: backlog });
  return resolveIssueWorkflow({ ...issue, project }, workflows?.workflows, issueTypes);
}

export function IssueQuickActionsSection({ issue, issueTypes, statuses, agents, squads }: QuickActionProps) {
  const api = useApi();
  const { id } = useWorkspace();
  const query = useQuery(quickActionsQueryOptions(api, id));
  const runner = useQuickActionRunner(statuses, agents, squads);
  const workflow = useBacklogWorkflow(issue, issueTypes);
  const [feedback, setFeedback] = useState<string>();
  const [failure, setFailure] = useState<unknown>();

  const actions = query.data?.quickActions ?? [];
  if (!actions.length) return null;

  const topActions = rankQuickActions(actions).slice(0, 5);

  return (
    <SidebarSection title={t("issueQuickActionsHeading")} count={topActions.length}>
      {runner.dialog}
      <div className="flex flex-wrap gap-1.5">
        {topActions.map(action => (
          <Button
            key={action.id}
            variant="secondary"
            size="sm"
            title={action.description || action.prompt}
            loading={runner.pendingId === action.id}
            disabled={runner.pendingId !== undefined}
            onClick={() => {
              setFeedback(undefined);
              setFailure(undefined);
              runner.run(issue, workflow, action, { onDone: setFeedback, onError: setFailure });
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
      {failure !== undefined && (
        <Callout tone="warning" role="alert">{errorMessage(failure)}</Callout>
      )}
    </SidebarSection>
  );
}

/** Quick actions in the issue page header while the properties sidebar is closed. */
export function IssueQuickActionsMenu({ issue, issueTypes, statuses, agents, squads, onDone, onError }: QuickActionProps & {
  onDone: (message: string) => void;
  onError: (cause: unknown) => void;
}) {
  const api = useApi();
  const { id } = useWorkspace();
  const query = useQuery(quickActionsQueryOptions(api, id));
  const runner = useQuickActionRunner(statuses, agents, squads);
  const workflow = useBacklogWorkflow(issue, issueTypes);
  const actions = query.data?.quickActions ?? [];
  if (!actions.length) return null;
  const busy = runner.pendingId !== undefined;
  return <>
    {runner.dialog}
    <Menu
      label={t("issueQuickActionsHeading")}
      align="end"
      loading={busy}
      items={quickActionMenuItems(actions, action => runner.run(issue, workflow, action, { onDone, onError }), busy)}
    />
  </>;
}
