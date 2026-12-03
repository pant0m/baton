"use client";

import {
  paths, projectActivitiesQueryOptions, statusesQueryOptions,
  type Agent, type Member, type ProjectActivity,
} from "@baton/core";
import { Badge } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { formatRelativeTime, t } from "../i18n";
import { actorLabel } from "../issues/issue-display";
import { issuePriorityLabel } from "../issues/issue-priority";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { useWorkspace } from "../platform/workspace-guard";
import { useWorkspaceAgents } from "../shared/actor-options";
import { LoadFeedback } from "../shared/load-feedback";
import { statusLabel } from "../shared/status-label";

function describeActivity(
  actor: string,
  item: ProjectActivity,
  statusName: (key: string) => string,
  members?: readonly Member[],
  membersTruncated?: boolean,
  agents?: readonly Agent[],
): string {
  const personLabel = (p: { type: "member" | "agent" | "squad" | "unknown"; id: string } | null) =>
    p ? actorLabel(p, members, membersTruncated, agents) : t("issueUnassigned");
  switch (item.action) {
    case "created":
      return t("issueActivityCreated", { actor });
    case "status_changed":
      return t("issueActivityStatus", {
        actor,
        from: statusName(item.details.from),
        to: statusName(item.details.to),
        handoff: "",
      });
    case "priority_changed":
      return t("issueActivityPriority", {
        actor,
        from: issuePriorityLabel(item.details.from),
        to: issuePriorityLabel(item.details.to),
      });
    case "assignee_changed":
      return t("issueActivityAssignee", {
        actor,
        from: personLabel(item.details.from),
        to: personLabel(item.details.to),
      });
    case "title_changed":
      return t("issueActivityTitle", { actor, from: item.details.from, to: item.details.to });
    case "description_changed":
      return t("issueActivityDescription", { actor });
    default:
      return t("issueActivityUnknown", { actor });
  }
}

export function ProjectActivityTab({
  projectId,
  members,
  membersTruncated,
}: {
  projectId: string;
  members?: readonly Member[];
  membersTruncated?: boolean;
}) {
  const api = useApi();
  const workspace = useWorkspace();
  const activitiesQuery = useQuery(projectActivitiesQueryOptions(api, workspace.id, projectId));
  const statusesQuery = useQuery(statusesQueryOptions(api, workspace.id));
  const agents = useWorkspaceAgents().data?.agents;

  const statuses = statusesQuery.data?.statuses ?? [];
  const statusName = (key: string) => statusLabel(statuses.find(s => s.key === key) ?? key);
  const items = activitiesQuery.data?.activities ?? [];

  return (
    <div data-project-activity-tab="" className="grid min-w-0 gap-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h2 className="text-heading font-semibold text-ink">{t("projectTabActivity")}</h2>
        {activitiesQuery.data?.truncated && (
          <span className="text-caption text-muted">{t("projectActivityTruncated")}</span>
        )}
      </div>
      <LoadFeedback queries={[activitiesQuery]} />
      {activitiesQuery.isSuccess && items.length === 0 ? (
        <p className="rounded-panel border border-dashed border-divider px-4 py-8 text-center text-control text-muted">
          {t("projectActivityEmpty")}
        </p>
      ) : items.length > 0 ? (
        <ul className="divide-y divide-divider/80 rounded-panel border border-divider bg-surface shadow-(--shadow-card)">
          {items.map(item => {
            const actorName = actorLabel(item.actor, members, membersTruncated, agents);
            return (
              <li key={item.id} className="flex flex-wrap items-baseline justify-between gap-2 px-4 py-3 text-control">
                <div className="flex min-w-0 flex-wrap items-baseline gap-1.5">
                  <span className="text-ink">
                    {describeActivity(actorName, item, statusName, members, membersTruncated, agents)}
                  </span>
                  {item.issueIdentifier && (
                    <NavigationLink
                      variant="inline"
                      href={paths.issue(workspace.slug, item.issueIdentifier)}
                      className="inline-flex items-center gap-1"
                    >
                      <Badge tone="neutral">{item.issueIdentifier}</Badge>
                      <span className="truncate">{item.issueTitle}</span>
                    </NavigationLink>
                  )}
                </div>
                <time dateTime={item.createdAt} className="shrink-0 text-caption tabular-nums text-muted">
                  {formatRelativeTime(item.createdAt)}
                </time>
              </li>
            );
          })}
        </ul>
      ) : null}
    </div>
  );
}
